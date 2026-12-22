package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

var t0 = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

type fakeSource struct {
	inv    []lib.InverterReading
	invErr error
	meters []lib.MeterConfig
	push   chan func(handler func(*lib.StreamMeterEvent, error))
}

func newFake() *fakeSource {
	return &fakeSource{push: make(chan func(func(*lib.StreamMeterEvent, error)), 8)}
}

func (f *fakeSource) StreamMeter(ctx context.Context, h func(*lib.StreamMeterEvent, error)) {
	for {
		select {
		case fn := <-f.push:
			fn(h)
		case <-ctx.Done():
			return
		}
	}
}

func (f *fakeSource) GetInverterReadingsCtx(context.Context) ([]lib.InverterReading, error) {
	return f.inv, f.invErr
}

func (f *fakeSource) GetMeterConfigCtx(context.Context) ([]lib.MeterConfig, error) {
	return f.meters, nil
}

func newTestModel() *Model {
	m := NewModel(newFake(), "192.0.2.10", t0)
	return m
}

func send(m *Model, msgs ...tea.Msg) {
	for _, msg := range msgs {
		m.Update(msg)
	}
}

func key(s string) tea.KeyMsg {
	switch s {
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func ev(eid int, w float64) eventMsg {
	return eventMsg{lib.StreamMeterEvent{EID: eid, ActPower: w}}
}

func TestEventsUpdateStateAndRingBuffer(t *testing.T) {
	m := newTestModel()
	defer m.Close()
	send(m, metersMsg{cfg: []lib.MeterConfig{{EID: 1, MeasurementType: measProduction}, {EID: 2, MeasurementType: measNetConsumption}}})
	for i := 0; i < sampleCap+30; i++ {
		send(m, ev(1, float64(i)))
	}
	send(m, ev(2, -500), ev(99, 10))

	if m.conn != Live || m.lastEvent != t0 {
		t.Errorf("conn=%v lastEvent=%v", m.conn, m.lastEvent)
	}
	solar := m.meters[1]
	if len(solar.Samples) != sampleCap || solar.Samples[len(solar.Samples)-1] != float64(sampleCap+29) || solar.Samples[0] != 30 {
		t.Errorf("ring buffer wrong: len=%d first=%v last=%v", len(solar.Samples), solar.Samples[0], solar.Samples[len(solar.Samples)-1])
	}
	if solar.Kind != measProduction || m.meters[99].Kind != "" {
		t.Errorf("kinds: %q %q", solar.Kind, m.meters[99].Kind)
	}
	var order []int
	for _, ms := range m.orderedMeters() {
		order = append(order, ms.EID)
	}
	if fmt.Sprint(order) != "[1 2 99]" { // production, net, then unknown
		t.Errorf("order = %v", order)
	}
}

func TestMeterNamesArriveAfterEvents(t *testing.T) {
	m := newTestModel()
	defer m.Close()
	send(m, ev(5, 100))
	if meterLabel(m.meters[5]) != "Meter 5" {
		t.Errorf("label before config = %q", meterLabel(m.meters[5]))
	}
	send(m, metersMsg{cfg: []lib.MeterConfig{{EID: 5, MeasurementType: measProduction}}})
	if meterLabel(m.meters[5]) != "Solar" {
		t.Errorf("label after config = %q", meterLabel(m.meters[5]))
	}
	send(m, metersMsg{err: errors.New("x")}) // a failed lookup changes nothing
	if meterLabel(m.meters[5]) != "Solar" {
		t.Error("failed meter lookup must not clear names")
	}
}

func TestConnectionStateMachine(t *testing.T) {
	m := newTestModel()
	defer m.Close()
	if m.conn != Connecting {
		t.Fatalf("initial = %v", m.conn)
	}
	send(m, streamErrMsg{&lib.ReconnectError{Delay: 4 * time.Second, Err: errors.New("refused")}})
	if m.conn != Reconnecting || !m.retryAt.Equal(t0.Add(4*time.Second)) || m.lastErr != "refused" {
		t.Errorf("reconnecting: %v %v %q", m.conn, m.retryAt, m.lastErr)
	}
	if !strings.Contains(m.header(PlainTheme), "reconnecting in 4s") {
		t.Errorf("header = %q", m.header(PlainTheme))
	}
	send(m, tickMsg(t0.Add(3*time.Second)))
	if !strings.Contains(m.header(PlainTheme), "reconnecting in 1s") {
		t.Errorf("countdown = %q", m.header(PlainTheme))
	}
	send(m, ev(1, 5))
	if m.conn != Live || m.lastErr != "" {
		t.Errorf("an event must recover the connection and clear the error: %v %q", m.conn, m.lastErr)
	}
	send(m, streamErrMsg{errors.New("failed to parse SSE event")})
	if m.conn != Live || m.lastErr == "" {
		t.Errorf("a parse error keeps the connection: %v %q", m.conn, m.lastErr)
	}
	send(m, streamErrMsg{lib.ErrStreamUnauthorized})
	if m.conn != Unauthorized || !strings.Contains(m.lastErr, "higher-privileged token") {
		t.Errorf("unauthorized: %v %q", m.conn, m.lastErr)
	}
}

func TestStaleWarning(t *testing.T) {
	m := newTestModel()
	defer m.Close()
	if m.Stale() {
		t.Error("never stale before the first event")
	}
	send(m, ev(1, 5))
	send(m, tickMsg(t0.Add(staleAfter)))
	if m.Stale() {
		t.Error("exactly at the limit is not stale yet")
	}
	send(m, tickMsg(t0.Add(staleAfter+time.Second)))
	if !m.Stale() || !strings.Contains(m.header(PlainTheme), "STALE") {
		t.Errorf("stale=%v header=%q", m.Stale(), m.header(PlainTheme))
	}
	m.conn = Reconnecting
	if m.Stale() {
		t.Error("stale applies to a live connection only")
	}
}

func TestInvertersSortedErrorsAndTickRefresh(t *testing.T) {
	m := newTestModel()
	defer m.Close()
	m.invBusy = true // as set by Init
	send(m, invertersMsg{inv: []lib.InverterReading{{SerialNumber: "B"}, {SerialNumber: "A"}}})
	if m.invBusy || m.inv[0].SerialNumber != "A" || !m.invAt.Equal(t0) {
		t.Errorf("inv=%v busy=%v at=%v", m.inv, m.invBusy, m.invAt)
	}
	send(m, invertersMsg{err: errors.New("timeout")})
	if m.invErr != "timeout" || len(m.inv) != 2 {
		t.Errorf("a failed refresh keeps the old data: err=%q n=%d", m.invErr, len(m.inv))
	}
	if !strings.Contains(m.Render(PlainTheme), "refresh failed: timeout") {
		t.Error("refresh failure should be visible")
	}

	// A tick refreshes only when due and not already in flight.
	m.invAt = t0
	_, cmd := m.Update(tickMsg(t0.Add(inverterInterval - time.Second)))
	if m.invBusy || cmd == nil {
		t.Errorf("not due yet: busy=%v", m.invBusy)
	}
	m.Update(tickMsg(t0.Add(inverterInterval)))
	if !m.invBusy {
		t.Error("a due tick must start a refresh")
	}
	m.Update(tickMsg(t0.Add(2 * inverterInterval)))
	if !m.invBusy {
		t.Error("still busy, no duplicate fetch")
	}
}

func TestKeys(t *testing.T) {
	m := newTestModel()
	send(m, key("i"))
	if m.showInverters {
		t.Error("i should hide inverters")
	}
	send(m, key("i"))
	if !m.showInverters {
		t.Error("i should toggle back")
	}
	send(m, key("?"))
	if !m.showHelp || !strings.Contains(m.Render(PlainTheme), "KEYS") {
		t.Error("? should show help")
	}
	_, cmd := m.Update(key("esc"))
	if m.showHelp || cmd != nil {
		t.Errorf("esc closes help without quitting: help=%v cmd=%v", m.showHelp, cmd)
	}

	m.invBusy = false
	_, cmd = m.Update(key("r"))
	if !m.invBusy || cmd == nil {
		t.Error("r should start a refresh")
	}
	if _, cmd = m.Update(key("r")); cmd != nil {
		t.Error("r while refreshing is a no-op")
	}

	for _, k := range []string{"q", "ctrl+c", "esc"} {
		mm := newTestModel()
		_, cmd := mm.Update(key(k))
		if cmd == nil || cmd() != tea.Quit() {
			t.Errorf("%s should quit", k)
		}
		if mm.ctx.Err() == nil {
			t.Errorf("%s must cancel the stream context", k)
		}
	}
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.width != 100 || m.height != 30 {
		t.Errorf("size = %dx%d", m.width, m.height)
	}
}

func TestDeriveFlow(t *testing.T) {
	m := newTestModel()
	defer m.Close()
	send(m, metersMsg{cfg: []lib.MeterConfig{{EID: 1, MeasurementType: measProduction}, {EID: 2, MeasurementType: measNetConsumption}}},
		ev(1, 3000), ev(2, -500))
	f := m.deriveFlow()
	if f.solar != 3000 || f.grid != -500 || !f.haveHome || f.home != 2500 {
		t.Errorf("derived home = solar + grid: %+v", f)
	}
	send(m, metersMsg{cfg: []lib.MeterConfig{{EID: 3, MeasurementType: measTotalConsumption}}}, ev(3, 2400))
	if f := m.deriveFlow(); f.home != 2400 {
		t.Errorf("a real consumption meter wins over derivation: %+v", f)
	}
}

func TestStreamEndToEndThroughSource(t *testing.T) {
	src := newFake()
	m := NewModel(src, "h", t0)
	defer m.Close()
	m.Init()
	src.push <- func(h func(*lib.StreamMeterEvent, error)) {
		h(&lib.StreamMeterEvent{EID: 7, ActPower: 42}, nil)
		h(nil, errors.New("bad frame"))
		h(nil, nil) // neither: ignored
	}
	first := m.waitStream()()
	second := m.waitStream()()
	if e, ok := first.(eventMsg); !ok || e.ev.EID != 7 {
		t.Errorf("first = %#v", first)
	}
	if e, ok := second.(streamErrMsg); !ok || e.err.Error() != "bad frame" {
		t.Errorf("second = %#v", second)
	}
}

func TestSlowConsumerDropsInsteadOfBlocking(t *testing.T) {
	src := newFake()
	m := NewModel(src, "h", t0)
	defer m.Close()
	m.Init()
	done := make(chan struct{})
	src.push <- func(h func(*lib.StreamMeterEvent, error)) {
		for i := 0; i < streamBuffer*3; i++ { // nobody is reading m.ch
			h(&lib.StreamMeterEvent{EID: 1}, nil)
		}
		close(done)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream handler blocked on a full UI channel")
	}
}

func TestWaitStreamReturnsNilOnClose(t *testing.T) {
	m := newTestModel()
	m.Close()
	if msg := m.waitStream()(); msg != nil {
		t.Errorf("msg = %v", msg)
	}
}

func TestAgainstMockEnvoy(t *testing.T) {
	srv := mockenvoy.NewServer(mockenvoy.WithStreamInterval(10 * time.Millisecond))
	defer srv.Close()
	client := &lib.Client{EnvoyIP: srv.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: srv.HTTPClient()}
	m := NewModel(client, srv.Host(), t0)
	defer m.Close()
	m.Init()

	msgs := map[string]tea.Msg{"inverters": m.fetchInverters()(), "meters": m.fetchMeters()()}
	deadline := time.After(5 * time.Second)
	got := make(chan tea.Msg, 1)
	go func() { got <- m.waitStream()() }()
	select {
	case msg := <-got:
		msgs["event"] = msg
	case <-deadline:
		t.Fatal("no stream event from the mock Envoy")
	}
	for _, msg := range msgs {
		send(m, msg)
	}
	if len(m.inv) == 0 || len(m.meters) == 0 || m.conn != Live {
		t.Fatalf("inv=%d meters=%d conn=%v", len(m.inv), len(m.meters), m.conn)
	}
	out := m.Render(PlainTheme)
	for _, want := range []string{"LIVE", "Solar", "INVERTERS"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
