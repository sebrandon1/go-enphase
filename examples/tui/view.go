package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/sebrandon1/go-enphase/lib"
)

// Theme controls glyphs and color. The palette is Okabe-Ito, which stays
// distinguishable under the common forms of color blindness.
type Theme struct {
	Color   bool
	Unicode bool
}

// PlainTheme is plain ASCII with no color (NO_COLOR, dumb terminals, tests).
var PlainTheme = Theme{}

// Okabe-Ito colors.
const (
	colSolar  = "#E69F00" // orange
	colHome   = "#56B4E9" // sky blue
	colImport = "#D55E00" // vermillion
	colExport = "#009E73" // bluish green
	colWarn   = "#F0E442" // yellow
	colDim    = "#999999"
)

var (
	sparkUnicode = []rune("▁▂▃▄▅▆▇█")
	sparkASCII   = []rune(" .:-=+*#")
)

const (
	cellSerialWidth = 6
	cellBarWidth    = 10
	cellWidth       = cellSerialWidth + 1 + cellBarWidth + 1 + 5 + 2 // serial bar watts gap
	labelWidth      = 6
	valueWidth      = 9
	noteWidth       = 14
	minSparkWidth   = 8
	maxSparkWidth   = 60
	maxErrLines     = 3
)

func (t Theme) paint(hex, s string) string {
	if !t.Color {
		return s
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render(s)
}

func (t Theme) bold(s string) string {
	if !t.Color {
		return s
	}
	return lipgloss.NewStyle().Bold(true).Render(s)
}

// View renders the dashboard with the process theme.
func (m *Model) View() string { return m.Render(activeTheme) }

// activeTheme is chosen once at startup from the environment.
var activeTheme = PlainTheme

// Render draws the dashboard for the current size.
func (m *Model) Render(th Theme) string {
	var lines []string
	add := func(s ...string) { lines = append(lines, s...) }

	add(m.header(th), "")
	if m.showHelp {
		add(helpLines()...)
	} else {
		add(m.powerFlow(th)...)
		if m.showInverters {
			add("")
			add(m.inverterPane(th, m.height-len(lines)-2)...)
		}
	}
	if m.lastErr != "" {
		add("")
		for _, l := range wrap("! "+m.lastErr, m.width) {
			add(th.paint(colWarn, l))
		}
	}

	// Pin the footer to the last row without overflowing short terminals.
	footer := th.paint(colDim, "q quit  r refresh  i inverters  ? help")
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	if len(lines) > m.height-1 && m.height > 1 {
		lines = lines[:m.height-1]
	}
	lines = append(lines, footer)
	return strings.Join(lines, "\n")
}

func (m *Model) header(th Theme) string {
	title := th.bold("go-enphase live")
	var state string
	switch m.conn {
	case Live:
		dot := "*"
		if th.Unicode {
			dot = "●"
		}
		state = th.paint(colExport, dot+" LIVE")
		if m.Stale() {
			state = th.paint(colWarn, fmt.Sprintf("STALE: no events for %s", ago(m.now.Sub(m.lastEvent))))
		}
	case Reconnecting:
		state = th.paint(colWarn, fmt.Sprintf("reconnecting in %ds", max(0, int(math.Ceil(m.retryAt.Sub(m.now).Seconds())))))
	case Unauthorized:
		state = th.paint(colImport, "UNAUTHORIZED")
	default:
		state = th.paint(colDim, "connecting...")
	}
	h := fmt.Sprintf("%s  %s  %s", title, state, m.Host)
	if m.conn == Live && !m.lastEvent.IsZero() && !m.Stale() {
		h += "  last event " + ago(m.now.Sub(m.lastEvent))
	}
	return truncate(h, m.width+len(h)-lipgloss.Width(h)) // ANSI codes do not count toward width
}

// flow is the derived power flow, in watts.
type flow struct {
	solar, home, grid           float64
	haveSolar, haveHome, haveGr bool
}

func (m *Model) deriveFlow() flow {
	var f flow
	for _, ms := range m.orderedMeters() {
		switch ms.Kind {
		case measProduction:
			f.solar, f.haveSolar = ms.Latest.ActPower, true
		case measTotalConsumption:
			f.home, f.haveHome = ms.Latest.ActPower, true
		case measNetConsumption:
			f.grid, f.haveGr = ms.Latest.ActPower, true
		}
	}
	if !f.haveHome && f.haveSolar && f.haveGr { // home = solar + net grid import
		f.home, f.haveHome = f.solar+f.grid, true
	}
	return f
}

func (m *Model) powerFlow(th Theme) []string {
	out := []string{th.bold("POWER FLOW")}
	if len(m.meters) == 0 {
		return append(out, "  waiting for the first meter event...")
	}
	spark := min(max(m.width-(2+labelWidth+1+valueWidth+1+noteWidth+1), minSparkWidth), maxSparkWidth)
	f := m.deriveFlow()
	for _, ms := range m.orderedMeters() {
		note, col := noteFor(ms, th)
		out = append(out, fmt.Sprintf("  %-*s %*s %-*s %s",
			labelWidth, meterLabel(ms), valueWidth, formatPower(ms.Latest.ActPower), noteWidth, note,
			th.paint(col, sparkline(ms.Samples, spark, th.Unicode))))
	}
	if f.haveHome && !hasKind(m, measTotalConsumption) {
		out = append(out, fmt.Sprintf("  %-*s %*s %s", labelWidth, "Home", valueWidth, formatPower(f.home), th.paint(colDim, "(solar + grid)")))
	}
	return out
}

func hasKind(m *Model, kind string) bool {
	for _, ms := range m.meters {
		if ms.Kind == kind {
			return true
		}
	}
	return false
}

// noteFor describes the direction of a meter's power with an arrow.
func noteFor(ms *MeterState, th Theme) (string, string) {
	right, left := "->", "<-"
	if th.Unicode {
		right, left = "→", "←"
	}
	p := ms.Latest.ActPower
	switch ms.Kind {
	case measProduction:
		if p > 0 {
			return "generating " + right, colSolar
		}
		return "idle", colDim
	case measTotalConsumption:
		return "consuming", colHome
	case measNetConsumption:
		switch {
		case p > 0:
			return "importing " + left, colImport
		case p < 0:
			return "exporting " + right, colExport
		}
		return "balanced", colDim
	}
	return "", colDim
}

func (m *Model) inverterPane(th Theme, rows int) []string {
	total := 0
	for _, iv := range m.inv {
		total += iv.LastReportWatts
	}
	head := fmt.Sprintf("INVERTERS (%d)", len(m.inv))
	switch {
	case m.invErr != "":
		head += "  " + th.paint(colWarn, "refresh failed: "+truncate(m.invErr, 40))
	case len(m.inv) > 0:
		head += fmt.Sprintf("  %s total  updated %s", formatPower(float64(total)), ago(m.now.Sub(m.invAt)))
	}
	out := []string{th.bold(head)}
	if len(m.inv) == 0 {
		if m.invErr == "" {
			out = append(out, "  loading...")
		}
		return out
	}

	cols := max(1, (m.width-2)/cellWidth)
	rowsNeeded := (len(m.inv) + cols - 1) / cols
	if rows < 1 {
		return out
	}
	shown := len(m.inv)
	if rowsNeeded > rows {
		shown = max(0, (rows-1)*cols) // leave a line for the overflow note
	}

	fleetMax := 0
	for _, iv := range m.inv {
		fleetMax = max(fleetMax, iv.LastReportWatts)
	}
	for start := 0; start < shown; start += cols {
		var b strings.Builder
		b.WriteString("  ")
		for _, iv := range m.inv[start:min(start+cols, shown)] {
			b.WriteString(inverterCell(iv, fleetMax, th))
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	if shown < len(m.inv) {
		out = append(out, th.paint(colDim, fmt.Sprintf("  +%d more (enlarge the terminal or press i)", len(m.inv)-shown)))
	}
	return out
}

func inverterCell(iv lib.InverterReading, fleetMax int, th Theme) string {
	scale := iv.MaxReportWatts
	if scale <= 0 {
		scale = fleetMax
	}
	serial := iv.SerialNumber
	if len(serial) > cellSerialWidth {
		serial = serial[len(serial)-cellSerialWidth:]
	}
	return fmt.Sprintf("%-*s %s %4dW  ", cellSerialWidth, serial, th.paint(colSolar, bar(iv.LastReportWatts, scale, cellBarWidth, th.Unicode)), iv.LastReportWatts)
}

func helpLines() []string {
	return []string{
		"KEYS",
		"  q, Ctrl+C   quit (the terminal is restored)",
		"  r           refresh inverters and meter names now",
		"  i           show or hide the inverter pane",
		"  ?           toggle this help (Esc closes it)",
		"",
		"Power flow comes from the Envoy meter stream. Grid is positive when",
		"importing and negative when exporting. Inverters refresh every 45s.",
		"Battery data is not available on the local meter stream.",
	}
}

// bar draws value/scale as a fixed-width gauge.
func bar(value, scale, width int, unicode bool) string {
	fill, empty := "#", "."
	if unicode {
		fill, empty = "█", "░"
	}
	n := 0
	if scale > 0 && value > 0 {
		n = min(width, int(math.Round(float64(value)/float64(scale)*float64(width))))
	}
	return strings.Repeat(fill, n) + strings.Repeat(empty, width-n)
}

// sparkline renders the last width samples scaled between their min and max.
func sparkline(samples []float64, width int, unicode bool) string {
	levels := sparkASCII
	if unicode {
		levels = sparkUnicode
	}
	if len(samples) > width {
		samples = samples[len(samples)-width:]
	}
	if len(samples) == 0 {
		return ""
	}
	lo, hi := samples[0], samples[0]
	for _, s := range samples {
		lo, hi = math.Min(lo, s), math.Max(hi, s)
	}
	out := make([]rune, len(samples))
	for i, s := range samples {
		idx := 0
		if hi > lo {
			idx = int(math.Round((s - lo) / (hi - lo) * float64(len(levels)-1)))
		} else if s != 0 {
			idx = len(levels) / 2 // a flat non-zero line sits mid-height
		}
		out[i] = levels[idx]
	}
	return string(out)
}

// formatPower renders watts as W or kW.
func formatPower(w float64) string {
	if math.Abs(w) >= 1000 {
		return fmt.Sprintf("%.2f kW", w/1000)
	}
	return fmt.Sprintf("%.0f W", w)
}

func ago(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh ago", int(d.Hours()))
}

// truncate shortens s to at most n runes, ending in "..." when cut.
func truncate(s string, n int) string {
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	if n <= 3 {
		return string(r[:n])
	}
	return string(r[:n-3]) + "..."
}

// wrap breaks s on spaces into at most maxErrLines lines of width columns, ending
// the last line with "..." if text remains.
func wrap(s string, width int) []string {
	maxLines := maxErrLines
	if width < 1 {
		return nil
	}
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		switch {
		case cur == "":
			cur = word
		case len([]rune(cur))+1+len([]rune(word)) <= width:
			cur += " " + word
		default:
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	for i, l := range lines {
		lines[i] = truncate(l, width)
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[maxLines-1] = truncate(lines[maxLines-1]+"...", width)
	}
	return lines
}
