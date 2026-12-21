package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

var update = flag.Bool("update", false, "rewrite golden files")

// fixtureModel builds a deterministic model with 3 meters and n inverters.
func fixtureModel(w, h, inverters int) *Model {
	m := NewModel(newFake(), "192.0.2.10", t0)
	m.width, m.height = w, h
	m.Update(metersMsg{cfg: []lib.MeterConfig{
		{EID: 1, MeasurementType: measProduction}, {EID: 2, MeasurementType: measNetConsumption},
	}})
	for i := 0; i < 40; i++ {
		solar := 3000 + 2500*float64(i%20)/19
		m.Update(ev(1, solar))
		m.Update(ev(2, 800-solar*0.6))
	}
	m.now = t0.Add(2 * time.Second)
	var inv []lib.InverterReading
	for i := 0; i < inverters; i++ {
		inv = append(inv, lib.InverterReading{
			SerialNumber:    fmt.Sprintf("1220000%05d", i+1),
			LastReportWatts: 120 + (i*37)%130, MaxReportWatts: 295,
		})
	}
	m.Update(invertersMsg{inv: inv})
	m.invAt = t0.Add(-30 * time.Second)
	return m
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden file (run go test -update): %v", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from golden file (run go test -update to accept):\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestGoldenViews(t *testing.T) {
	tests := []struct {
		name          string
		w, h, inv     int
		theme         Theme
		tweak         func(*Model)
		wantNoOverrun bool
	}{
		{"80x24_ascii", 80, 24, 16, PlainTheme, nil, true},
		{"80x24_unicode", 80, 24, 16, Theme{Unicode: true}, nil, true},
		{"120x40_ascii", 120, 40, 24, PlainTheme, nil, true},
		{"80x24_many_inverters", 80, 24, 60, PlainTheme, nil, true},
		{"80x24_reconnecting", 80, 24, 4, PlainTheme, func(m *Model) {
			m.Update(streamErrMsg{&lib.ReconnectError{Delay: 8 * time.Second, Err: fmt.Errorf("connection refused")}})
		}, true},
		{"80x24_help", 80, 24, 4, PlainTheme, func(m *Model) { m.showHelp = true }, true},
		{"80x24_inverters_hidden", 80, 24, 16, PlainTheme, func(m *Model) { m.showInverters = false }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := fixtureModel(tt.w, tt.h, tt.inv)
			defer m.Close()
			if tt.tweak != nil {
				tt.tweak(m)
			}
			out := m.Render(tt.theme)
			golden(t, tt.name, out+"\n")
			lines := strings.Split(out, "\n")
			if len(lines) > tt.h {
				t.Errorf("%d lines overflow a %d-row terminal", len(lines), tt.h)
			}
			for i, l := range lines {
				if n := len([]rune(l)); n > tt.w {
					t.Errorf("line %d is %d columns wide, terminal is %d: %q", i+1, n, tt.w, l)
				}
			}
			if !strings.Contains(lines[len(lines)-1], "q quit") {
				t.Errorf("footer must be the last row, got %q", lines[len(lines)-1])
			}
		})
	}
}

func TestRenderStatesBeforeData(t *testing.T) {
	m := NewModel(newFake(), "h", t0)
	defer m.Close()
	out := m.Render(PlainTheme)
	if !strings.Contains(out, "connecting") || !strings.Contains(out, "waiting for the first meter event") || !strings.Contains(out, "loading...") {
		t.Errorf("initial view:\n%s", out)
	}
	m.Update(streamErrMsg{lib.ErrStreamUnauthorized})
	out = m.Render(PlainTheme)
	if !strings.Contains(out, "UNAUTHORIZED") || !strings.Contains(out, "higher-privileged") {
		t.Errorf("unauthorized view:\n%s", out)
	}
}

func TestRenderTinyTerminalDoesNotPanic(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {10, 3}, {20, 5}, {0, 0}} {
		m := fixtureModel(size[0], size[1], 5)
		if out := m.Render(PlainTheme); out == "" {
			t.Errorf("%v: empty render", size)
		}
		_ = m.Render(Theme{Color: true, Unicode: true})
		m.Close()
	}
}

func TestColorThemeEmitsEscapesPlainDoesNot(t *testing.T) {
	m := fixtureModel(80, 24, 4)
	defer m.Close()
	if strings.Contains(m.Render(PlainTheme), "\x1b[") {
		t.Error("plain theme must not emit escape codes")
	}
	// lipgloss detects no TTY under test, so assert on the helper's contract instead.
	if got := (Theme{}).paint(colSolar, "x"); got != "x" {
		t.Errorf("paint without color = %q", got)
	}
	if got := (Theme{}).bold("x"); got != "x" {
		t.Errorf("bold without color = %q", got)
	}
}

func TestSparkline(t *testing.T) {
	if got := sparkline([]float64{0, 1, 2, 3, 4, 5, 6, 7}, 8, true); got != "▁▂▃▄▅▆▇█" {
		t.Errorf("ramp = %q", got)
	}
	if got := sparkline([]float64{0, 7}, 8, false); got != " #" {
		t.Errorf("ascii = %q", got)
	}
	if got := sparkline([]float64{5, 5, 5}, 8, true); got != "▅▅▅" {
		t.Errorf("flat non-zero should sit mid-height: %q", got)
	}
	if got := sparkline([]float64{0, 0}, 8, true); got != "▁▁" {
		t.Errorf("flat zero = %q", got)
	}
	if got := sparkline([]float64{-5, 0, 5}, 8, true); got != "▁▅█" && got != "▁▄█" {
		t.Errorf("negative values scale from the minimum: %q", got)
	}
	if got := sparkline([]float64{1, 2, 3, 4, 5}, 3, true); len([]rune(got)) != 3 {
		t.Errorf("width limit: %q", got)
	}
	if sparkline(nil, 8, true) != "" {
		t.Error("empty input")
	}
}

func TestBarAndFormatting(t *testing.T) {
	tests := []struct{ got, want string }{
		{bar(150, 300, 10, false), "#####....."},
		{bar(400, 300, 10, false), "##########"}, // clamped
		{bar(0, 300, 10, true), "░░░░░░░░░░"},
		{bar(-5, 300, 4, false), "...."},
		{bar(5, 0, 4, false), "...."}, // no scale
		{formatPower(842), "842 W"},
		{formatPower(1000), "1.00 kW"},
		{formatPower(-1234), "-1.23 kW"},
		{ago(5 * time.Second), "5s ago"},
		{ago(-time.Second), "0s ago"},
		{ago(125 * time.Second), "2m ago"},
		{ago(3 * time.Hour), "3h ago"},
		{truncate("abcdefgh", 6), "abc..."},
		{truncate("abc", 6), "abc"},
		{truncate("abcdef", 2), "ab"},
		{truncate("abc", 0), "abc"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
}

func TestInverterCellUsesFleetMaxWhenNoRatedMax(t *testing.T) {
	cell := inverterCell(lib.InverterReading{SerialNumber: "122200012345", LastReportWatts: 100}, 200, PlainTheme)
	if !strings.HasPrefix(cell, "012345") || !strings.Contains(cell, "#####.....") || !strings.Contains(cell, " 100W") {
		t.Errorf("cell = %q", cell)
	}
	short := inverterCell(lib.InverterReading{SerialNumber: "AB"}, 0, PlainTheme)
	if !strings.HasPrefix(short, "AB    ") {
		t.Errorf("short serial = %q", short)
	}
}

func TestNoteForDirections(t *testing.T) {
	tests := []struct {
		kind  string
		power float64
		want  string
	}{
		{measProduction, 100, "generating ->"}, {measProduction, 0, "idle"},
		{measTotalConsumption, 100, "consuming"},
		{measNetConsumption, 100, "importing <-"}, {measNetConsumption, -100, "exporting ->"}, {measNetConsumption, 0, "balanced"},
		{"", 5, ""},
	}
	for _, tt := range tests {
		got, _ := noteFor(&MeterState{Kind: tt.kind, Latest: lib.StreamMeterEvent{ActPower: tt.power}}, PlainTheme)
		if got != tt.want {
			t.Errorf("%s %v: %q, want %q", tt.kind, tt.power, got, tt.want)
		}
	}
	if got, _ := noteFor(&MeterState{Kind: measNetConsumption, Latest: lib.StreamMeterEvent{ActPower: -1}}, Theme{Unicode: true}); got != "exporting →" {
		t.Errorf("unicode arrow = %q", got)
	}
}

func TestChooseTheme(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	if got := chooseTheme(true, env(nil)); got != PlainTheme {
		t.Errorf("--ascii: %+v", got)
	}
	if got := chooseTheme(false, env(map[string]string{"NO_COLOR": "1"})); got != PlainTheme {
		t.Errorf("NO_COLOR: %+v", got)
	}
	if got := chooseTheme(false, env(map[string]string{"TERM": "dumb"})); got != PlainTheme {
		t.Errorf("dumb: %+v", got)
	}
	if got := chooseTheme(false, env(map[string]string{"TERM": "xterm"})); !got.Unicode {
		t.Errorf("default should use unicode: %+v", got)
	}
}

func TestWrap(t *testing.T) {
	got := wrap("one two three four five six", 9)
	if len(got) != 3 || got[0] != "one two" || got[1] != "three" || !strings.HasSuffix(got[2], "...") {
		t.Errorf("wrap = %q", got)
	}
	if got := wrap("short", 20); len(got) != 1 || got[0] != "short" {
		t.Errorf("no wrap needed: %q", got)
	}
	if got := wrap("anything", 0); got != nil {
		t.Errorf("zero width: %q", got)
	}
	if got := wrap("supercalifragilistic", 5); len(got) != 1 || len([]rune(got[0])) != 5 {
		t.Errorf("a long word is cut to width: %q", got)
	}
}
