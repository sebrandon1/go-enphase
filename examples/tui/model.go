// Command tui is a live terminal dashboard for a local Envoy: power flow,
// sparklines and per-inverter bars, driven by the Envoy SSE meter stream.
package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/sebrandon1/go-enphase/lib"
)

// Tunables.
const (
	sampleCap        = 120              // sparkline history per meter
	staleAfter       = 10 * time.Second // warn when the stream goes quiet
	inverterInterval = 45 * time.Second // inverter refresh cadence
	streamBuffer     = 64
	fetchTimeout     = 15 * time.Second
)

// Source is what the dashboard needs from the Envoy; *lib.Client implements it.
type Source interface {
	StreamMeter(ctx context.Context, handler func(*lib.StreamMeterEvent, error))
	GetInverterReadingsCtx(ctx context.Context) ([]lib.InverterReading, error)
	GetMeterConfigCtx(ctx context.Context) ([]lib.MeterConfig, error)
}

// ConnState is the stream connection state.
type ConnState int

// Connection states.
const (
	Connecting ConnState = iota
	Live
	Reconnecting
	Unauthorized
)

// Meter measurement types reported by the Envoy.
const (
	measProduction       = "production"
	measNetConsumption   = "net-consumption"
	measTotalConsumption = "total-consumption"
)

// MeterState is the latest event and recent power history of one meter.
type MeterState struct {
	EID     int
	Kind    string // measurement type, or "" when unknown
	Latest  lib.StreamMeterEvent
	Samples []float64
}

// Model is the bubbletea model. Update is a pure function of the model and a message.
type Model struct {
	Host string

	width, height int
	now           time.Time

	conn      ConnState
	lastErr   string
	retryAt   time.Time
	lastEvent time.Time

	meters  map[int]*MeterState
	kinds   map[int]string // EID -> measurement type from /ivp/meters
	inv     []lib.InverterReading
	invAt   time.Time
	invBusy bool
	invErr  string

	showInverters bool
	showHelp      bool

	src    Source
	cancel context.CancelFunc
	ch     chan tea.Msg
	ctx    context.Context
}

// NewModel returns a Model that streams from src. Call Close when done.
func NewModel(src Source, host string, now time.Time) *Model {
	ctx, cancel := context.WithCancel(context.Background())
	return &Model{
		Host: host, now: now, width: 80, height: 24, showInverters: true,
		meters: map[int]*MeterState{}, kinds: map[int]string{},
		src: src, ctx: ctx, cancel: cancel, ch: make(chan tea.Msg, streamBuffer),
	}
}

// Close stops the stream goroutine.
func (m *Model) Close() { m.cancel() }

// Messages.
type (
	eventMsg     struct{ ev lib.StreamMeterEvent }
	streamErrMsg struct{ err error }
	invertersMsg struct {
		inv []lib.InverterReading
		err error
	}
	metersMsg struct {
		cfg []lib.MeterConfig
		err error
	}
	tickMsg time.Time
)

// Init starts the stream and the first fetches.
func (m *Model) Init() tea.Cmd {
	go m.src.StreamMeter(m.ctx, func(ev *lib.StreamMeterEvent, err error) {
		var msg tea.Msg
		switch {
		case ev != nil:
			msg = eventMsg{*ev}
		case err != nil:
			msg = streamErrMsg{err}
		default:
			return
		}
		select { // never block the stream on a slow UI; drop instead
		case m.ch <- msg:
		case <-m.ctx.Done():
		default:
		}
	})
	m.invBusy = true
	return tea.Batch(m.waitStream(), m.fetchInverters(), m.fetchMeters(), tick())
}

func (m *Model) waitStream() tea.Cmd {
	return func() tea.Msg {
		select {
		case msg := <-m.ch:
			return msg
		case <-m.ctx.Done():
			return nil
		}
	}
}

func (m *Model) fetchInverters() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, fetchTimeout)
		defer cancel()
		inv, err := m.src.GetInverterReadingsCtx(ctx)
		return invertersMsg{inv, err}
	}
}

func (m *Model) fetchMeters() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, fetchTimeout)
		defer cancel()
		cfg, err := m.src.GetMeterConfigCtx(ctx)
		return metersMsg{cfg, err}
	}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Update applies a message. It only reads and writes the model, so tests can
// drive it with synthetic messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyMsg:
		return m.handleKey(msg)
	case eventMsg:
		m.applyEvent(msg.ev)
		return m, m.waitStream()
	case streamErrMsg:
		m.applyStreamErr(msg.err)
		return m, m.waitStream()
	case invertersMsg:
		m.invBusy = false
		if msg.err != nil {
			m.invErr = msg.err.Error()
		} else {
			m.invErr = ""
			m.inv = sortedInverters(msg.inv)
			m.invAt = m.now
		}
	case metersMsg:
		if msg.err == nil {
			for _, c := range msg.cfg {
				m.kinds[c.EID] = c.MeasurementType
				if ms, ok := m.meters[c.EID]; ok {
					ms.Kind = c.MeasurementType
				}
			}
		}
	case tickMsg:
		m.now = time.Time(msg)
		cmds := []tea.Cmd{tick()}
		if !m.invBusy && m.now.Sub(m.invAt) >= inverterInterval {
			m.invBusy = true
			cmds = append(cmds, m.fetchInverters())
		}
		return m, tea.Batch(cmds...)
	}
	return m, nil
}

func (m *Model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "q", "ctrl+c", "esc":
		if m.showHelp && k.String() == "esc" {
			m.showHelp = false
			return m, nil
		}
		m.Close()
		return m, tea.Quit
	case "r":
		if m.invBusy {
			return m, nil
		}
		m.invBusy = true
		return m, tea.Batch(m.fetchInverters(), m.fetchMeters())
	case "i":
		m.showInverters = !m.showInverters
	case "?":
		m.showHelp = !m.showHelp
	}
	return m, nil
}

func (m *Model) applyEvent(ev lib.StreamMeterEvent) {
	ms, ok := m.meters[ev.EID]
	if !ok {
		ms = &MeterState{EID: ev.EID, Kind: m.kinds[ev.EID]}
		m.meters[ev.EID] = ms
	}
	ms.Latest = ev
	ms.Samples = append(ms.Samples, ev.ActPower)
	if len(ms.Samples) > sampleCap {
		ms.Samples = ms.Samples[len(ms.Samples)-sampleCap:]
	}
	m.conn, m.lastErr = Live, ""
	m.lastEvent = m.now
}

func (m *Model) applyStreamErr(err error) {
	var re *lib.ReconnectError
	switch {
	case errors.Is(err, lib.ErrStreamUnauthorized):
		m.conn = Unauthorized
		m.lastErr = "The Envoy rejected the stream (401/403). Newer firmware may require a higher-privileged token for /stream/meter."
	case errors.As(err, &re):
		m.conn = Reconnecting
		m.retryAt = m.now.Add(re.Delay)
		m.lastErr = re.Err.Error()
	default:
		m.lastErr = err.Error() // e.g. a malformed event; the connection is still up
	}
}

// Stale reports whether the stream has been silent for too long.
func (m *Model) Stale() bool {
	return m.conn == Live && !m.lastEvent.IsZero() && m.now.Sub(m.lastEvent) > staleAfter
}

// orderedMeters returns meters in a stable order: production, consumption, net, then by EID.
func (m *Model) orderedMeters() []*MeterState {
	out := make([]*MeterState, 0, len(m.meters))
	for _, ms := range m.meters {
		out = append(out, ms)
	}
	rank := map[string]int{measProduction: 0, measTotalConsumption: 1, measNetConsumption: 2}
	sort.Slice(out, func(i, j int) bool {
		ri, iok := rank[out[i].Kind]
		rj, jok := rank[out[j].Kind]
		if iok != jok {
			return iok
		}
		if ri != rj {
			return ri < rj
		}
		return out[i].EID < out[j].EID
	})
	return out
}

func sortedInverters(in []lib.InverterReading) []lib.InverterReading {
	out := append([]lib.InverterReading(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i].SerialNumber < out[j].SerialNumber })
	return out
}

func meterLabel(ms *MeterState) string {
	switch ms.Kind {
	case measProduction:
		return "Solar"
	case measTotalConsumption:
		return "Home"
	case measNetConsumption:
		return "Grid"
	}
	return fmt.Sprintf("Meter %d", ms.EID)
}
