package lib

import (
	"encoding/csv"
	"errors"
	"fmt"
	"html"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Position is a panel's place in a layout grid (zero-based row and column).
type Position struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// Layout maps inverter serial numbers to grid positions. The Enphase API does
// not expose where a panel is on the roof, so users supply this themselves.
type Layout map[string]Position

// ParseLayout reads a CSV with columns serial,row,col (a header row is
// optional). It rejects malformed rows, negative or non-numeric positions,
// duplicate serials, two panels in one cell, and, when known is non-empty,
// serials that are not in the fleet. Problems are collected so one run
// reports all of them.
func ParseLayout(r io.Reader, known []string) (Layout, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	records, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("reading layout: %w", err)
	}
	knownSet := map[string]bool{}
	for _, k := range known {
		knownSet[k] = true
	}
	layout := Layout{}
	cells := map[Position]string{}
	var problems []string
	for i, rec := range records {
		line := i + 1
		if len(rec) == 1 && strings.TrimSpace(rec[0]) == "" {
			continue
		}
		if i == 0 && strings.EqualFold(strings.TrimSpace(rec[0]), "serial") {
			continue
		}
		serial, pos, err := parseLayoutRecord(rec)
		if err != nil {
			problems = append(problems, fmt.Sprintf("line %d: %v", line, err))
			continue
		}
		if len(knownSet) > 0 && !knownSet[serial] {
			problems = append(problems, fmt.Sprintf("line %d: unknown serial %q (not in the inverter data)", line, serial))
			continue
		}
		if _, dup := layout[serial]; dup {
			problems = append(problems, fmt.Sprintf("line %d: serial %q is listed twice", line, serial))
			continue
		}
		if other, taken := cells[pos]; taken {
			problems = append(problems, fmt.Sprintf("line %d: row %d col %d is already used by %q", line, pos.Row, pos.Col, other))
			continue
		}
		layout[serial] = pos
		cells[pos] = serial
	}
	if len(problems) > 0 {
		return nil, errors.New("invalid layout:\n  " + strings.Join(problems, "\n  "))
	}
	if len(layout) == 0 {
		return nil, errors.New("invalid layout: no panels listed")
	}
	return layout, nil
}

func parseLayoutRecord(rec []string) (string, Position, error) {
	if len(rec) != 3 {
		return "", Position{}, fmt.Errorf("want serial,row,col but got %d fields", len(rec))
	}
	serial := strings.TrimSpace(rec[0])
	if serial == "" {
		return "", Position{}, errors.New("empty serial")
	}
	row, err1 := strconv.Atoi(strings.TrimSpace(rec[1]))
	col, err2 := strconv.Atoi(strings.TrimSpace(rec[2]))
	if err1 != nil || err2 != nil {
		return "", Position{}, fmt.Errorf("row and col must be whole numbers (got %q, %q)", rec[1], rec[2])
	}
	if row < 0 || col < 0 {
		return "", Position{}, fmt.Errorf("row and col must not be negative (got %d, %d)", row, col)
	}
	return serial, Position{row, col}, nil
}

// dims returns the grid size (rows, columns).
func (l Layout) dims() (int, int) {
	rows, cols := 0, 0
	for _, p := range l {
		rows, cols = max(rows, p.Row+1), max(cols, p.Col+1)
	}
	return rows, cols
}

// Unplaced returns the serials in stats that the layout does not mention.
func (l Layout) Unplaced(stats []PanelStat) []string {
	var out []string
	for _, s := range stats {
		if _, ok := l[s.Serial]; !ok {
			out = append(out, s.Serial)
		}
	}
	return out
}

// ratioGlyph picks a shade for a median ratio; the thresholds follow the
// default report bands (healthy, slightly low, low, very low).
func ratioGlyph(r float64) string {
	switch {
	case r >= 0.95:
		return "██"
	case r >= 0.8:
		return "▓▓"
	case r >= 0.5:
		return "▒▒"
	default:
		return "░░"
	}
}

// RenderHeatmapText draws the layout as a grid of Unicode shades, one cell
// per panel, using each panel's median ratio to the fleet. Positions with no
// panel are blank; panels with no usable data show "??".
func RenderHeatmapText(l Layout, stats []PanelStat) string {
	rows, cols := l.dims()
	byPos := map[Position]string{}
	for s, p := range l {
		byPos[p] = s
	}
	ratio := map[string]PanelStat{}
	for _, s := range stats {
		ratio[s.Serial] = s
	}
	var b strings.Builder
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			serial, ok := byPos[Position{r, c}]
			switch st, have := ratio[serial]; {
			case !ok:
				b.WriteString("   ")
			case !have || st.Samples == 0:
				b.WriteString("?? ")
			default:
				b.WriteString(ratioGlyph(st.MedianRatio) + " ")
			}
		}
		b.WriteString("\n")
	}
	b.WriteString("\n██ ≥95%   ▓▓ 80-95%   ▒▒ 50-80%   ░░ <50% of fleet median   ?? no data\n")
	return b.String()
}

const (
	svgCell = 56
	svgGap  = 4
	svgPad  = 16
)

// ratioColor maps a ratio to a red-to-green hex color (clamped to 0..1.1).
func ratioColor(r float64) string {
	t := r
	switch {
	case t < 0:
		t = 0
	case t > 1:
		t = 1
	}
	// 0 -> red (214,69,65), 1 -> green (82,170,94), passing through amber.
	var rr, gg, bb int
	if t < 0.5 {
		f := t / 0.5
		rr, gg, bb = lerp(214, 240, f), lerp(69, 180, f), lerp(65, 60, f)
	} else {
		f := (t - 0.5) / 0.5
		rr, gg, bb = lerp(240, 82, f), lerp(180, 170, f), lerp(60, 94, f)
	}
	return fmt.Sprintf("#%02x%02x%02x", rr, gg, bb)
}

func lerp(a, b int, f float64) int { return a + int(float64(b-a)*f+0.5) }

// RenderHeatmapSVG draws the layout as an SVG, built by string concatenation
// (no dependencies). Serials are escaped; output is deterministic.
func RenderHeatmapSVG(l Layout, stats []PanelStat) string {
	rows, cols := l.dims()
	ratio := map[string]PanelStat{}
	for _, s := range stats {
		ratio[s.Serial] = s
	}
	w := svgPad*2 + cols*(svgCell+svgGap) - svgGap
	h := svgPad*2 + rows*(svgCell+svgGap) - svgGap + 20
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="sans-serif" font-size="11">`+"\n", w, h, w, h)
	b.WriteString(`<title>Panel output relative to the fleet median</title>` + "\n")
	serials := make([]string, 0, len(l))
	for s := range l {
		serials = append(serials, s)
	}
	sort.Slice(serials, func(i, j int) bool {
		a, c := l[serials[i]], l[serials[j]]
		if a.Row != c.Row {
			return a.Row < c.Row
		}
		return a.Col < c.Col
	})
	for _, serial := range serials {
		p := l[serial]
		x := svgPad + p.Col*(svgCell+svgGap)
		y := svgPad + p.Row*(svgCell+svgGap)
		st, have := ratio[serial]
		fill, label, tip := "#9aa0a6", "??", "no data"
		if have && st.Samples > 0 {
			fill = ratioColor(st.MedianRatio)
			label = fmt.Sprintf("%.0f%%", st.MedianRatio*100)
			tip = fmt.Sprintf("median %.0f%% of fleet, p10 %.0f%%", st.MedianRatio*100, st.P10Ratio*100)
		}
		esc := html.EscapeString(serial)
		fmt.Fprintf(&b, `<g><title>%s: %s</title><rect x="%d" y="%d" width="%d" height="%d" rx="4" fill="%s"/>`, esc, tip, x, y, svgCell, svgCell, fill)
		fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="middle" fill="#111">%s</text>`, x+svgCell/2, y+svgCell/2-2, label)
		short := serial
		if len(short) > 6 {
			short = short[len(short)-6:]
		}
		fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="middle" fill="#111" font-size="9">%s</text></g>`+"\n", x+svgCell/2, y+svgCell/2+12, html.EscapeString(short))
	}
	fmt.Fprintf(&b, `<text x="%d" y="%d" fill="#555" font-size="10">Median output vs fleet median (red low, green healthy)</text>`+"\n", svgPad, h-6)
	b.WriteString("</svg>\n")
	return b.String()
}

// FormatPanelHealth renders the stats table and findings as text.
func FormatPanelHealth(stats []PanelStat, findings []PanelFinding, cfg HealthConfig) string {
	cfg = cfg.withDefaults()
	var b strings.Builder
	fmt.Fprintf(&b, "Panel health (last %d days, threshold %.0f%% of fleet median)\n\n", cfg.WindowDays, cfg.Threshold*100)
	if len(stats) == 0 {
		b.WriteString("No inverter samples. Run `go-enphase sync --inverters` regularly (for example from cron) to build history.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "%-14s %8s %8s %8s %12s  %s\n", "SERIAL", "MEDIAN", "P10", "SAMPLES", "DAYS LOW", "LAST REPORT")
	for _, s := range stats {
		fmt.Fprintf(&b, "%-14s %7.0f%% %7.0f%% %8d %5d of %-3d  %s\n", s.Serial, s.MedianRatio*100, s.P10Ratio*100,
			s.Samples, s.DaysBelowThreshold, s.DaysObserved, s.LastReport.In(cfg.Location).Format("2006-01-02 15:04"))
	}
	b.WriteString("\n")
	if len(findings) == 0 {
		b.WriteString("No problems found.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "%d finding(s):\n", len(findings))
	for _, f := range findings {
		fmt.Fprintf(&b, "  %-16s %-16s %s\n", f.Serial, f.Kind, f.Detail)
	}
	return b.String()
}
