package lib

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"
)

// DefaultCO2KgPerKWh is an approximate US grid average emission factor. It is
// an estimate: real values vary by region and year, so users should set their
// own (see --co2-factor).
const DefaultCO2KgPerKWh = 0.386

// Report formats accepted by RenderReport.
const (
	FormatCSV  = "csv"
	FormatMD   = "md"
	FormatHTML = "html"
)

// ReportDoc is the input for the csv, md and html renderers.
type ReportDoc struct {
	Title      string
	Rows       []DailyRow
	RatePerKWh float64
	CO2Factor  float64 // kg CO2 per kWh; 0 omits the CO2 estimate
}

// ReportTotals sums a document's rows.
type ReportTotals struct {
	Days           int
	ProductionKWh  float64
	ConsumptionKWh float64
	NetKWh         float64
	ValueUSD       float64
	CO2AvoidedKg   float64
}

// Totals sums production and consumption and derives value and CO2 avoided
// (production times the emission factor, an estimate of grid emissions displaced).
func (d ReportDoc) Totals() ReportTotals {
	t := ReportTotals{Days: len(d.Rows)}
	for _, r := range d.Rows {
		t.ProductionKWh += r.ProductionKWh
		t.ConsumptionKWh += r.ConsumptionKWh
	}
	t.NetKWh = t.ProductionKWh - t.ConsumptionKWh
	if d.RatePerKWh > 0 {
		t.ValueUSD = t.ProductionKWh * d.RatePerKWh
	}
	t.CO2AvoidedKg = t.ProductionKWh * d.CO2Factor
	return t
}

// ValidFormat reports whether f is a supported report format.
func ValidFormat(f string) bool { return f == FormatCSV || f == FormatMD || f == FormatHTML }

// RenderReport renders the document as csv, md or html.
func RenderReport(format string, d ReportDoc) (string, error) {
	switch format {
	case FormatCSV:
		return renderCSV(d)
	case FormatMD:
		return renderMarkdown(d), nil
	case FormatHTML:
		return renderHTML(d)
	}
	return "", fmt.Errorf("unknown format %q (want csv, md or html)", format)
}

func f2(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func renderCSV(d ReportDoc) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{"date", "production_kwh", "consumption_kwh", "net_kwh"}
	if d.RatePerKWh > 0 {
		header = append(header, "value_usd")
	}
	if err := w.Write(header); err != nil {
		return "", err
	}
	for _, r := range d.Rows {
		rec := []string{r.Date, f2(r.ProductionKWh), f2(r.ConsumptionKWh), f2(r.NetKWh)}
		if d.RatePerKWh > 0 {
			rec = append(rec, f2(r.ProductionKWh*d.RatePerKWh))
		}
		if err := w.Write(rec); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

func renderMarkdown(d ReportDoc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n| Date | Production kWh | Consumption kWh | Net kWh |", d.Title)
	cols := 4
	if d.RatePerKWh > 0 {
		b.WriteString(" Value $ |")
		cols++
	}
	b.WriteString("\n|" + strings.Repeat("---|", cols) + "\n")
	for _, r := range d.Rows {
		fmt.Fprintf(&b, "| %s | %s | %s | %s |", r.Date, f2(r.ProductionKWh), f2(r.ConsumptionKWh), f2(r.NetKWh))
		if d.RatePerKWh > 0 {
			fmt.Fprintf(&b, " %s |", f2(r.ProductionKWh*d.RatePerKWh))
		}
		b.WriteString("\n")
	}
	t := d.Totals()
	fmt.Fprintf(&b, "\n**Total:** %s kWh produced over %d day(s), %s kWh consumed, net %s kWh.\n", f2(t.ProductionKWh), t.Days, f2(t.ConsumptionKWh), f2(t.NetKWh))
	if d.RatePerKWh > 0 {
		fmt.Fprintf(&b, "\n**Value at %s per kWh:** %s\n", f2(d.RatePerKWh), f2(t.ValueUSD))
	}
	if d.CO2Factor > 0 {
		fmt.Fprintf(&b, "\n**CO2 avoided (estimate):** %.0f kg, using %.3f kg CO2 per kWh. Grid emissions vary by region and year; treat this as an estimate.\n", t.CO2AvoidedKg, d.CO2Factor)
	}
	return b.String()
}

const (
	chartW, chartH = 640, 180
	chartPad       = 24
)

// barChart draws production (and consumption when present) per day as inline
// SVG. All values are numbers or dates we format ourselves, so the markup is
// safe to mark as trusted HTML.
func barChart(rows []DailyRow) template.HTML {
	if len(rows) == 0 {
		return ""
	}
	maxV := 0.0
	for _, r := range rows {
		maxV = math.Max(maxV, math.Max(r.ProductionKWh, r.ConsumptionKWh))
	}
	if maxV == 0 {
		maxV = 1
	}
	slot := float64(chartW-2*chartPad) / float64(len(rows))
	barW := math.Max(1, slot*0.6)
	plotH := float64(chartH - 2*chartPad)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-label="Daily production in kWh">`, chartW, chartH, chartW, chartH)
	for i, r := range rows {
		x := float64(chartPad) + float64(i)*slot + (slot-barW)/2
		h := r.ProductionKWh / maxV * plotH
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="#e8a317"><title>%s: %s kWh</title></rect>`,
			x, float64(chartH-chartPad)-h, barW, h, template.HTMLEscapeString(r.Date), f2(r.ProductionKWh))
		if r.ConsumptionKWh > 0 {
			ch := r.ConsumptionKWh / maxV * plotH
			fmt.Fprintf(&b, `<line x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f" stroke="#2f6fb3" stroke-width="2"/>`,
				x, x+barW, float64(chartH-chartPad)-ch, float64(chartH-chartPad)-ch)
		}
	}
	fmt.Fprintf(&b, `<line x1="%d" x2="%d" y1="%d" y2="%d" stroke="#888"/>`, chartPad, chartW-chartPad, chartH-chartPad, chartH-chartPad)
	fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="10" fill="#555">%s</text>`, chartPad, chartH-8, template.HTMLEscapeString(rows[0].Date))
	fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="10" fill="#555" text-anchor="end">%s</text>`, chartW-chartPad, chartH-8, template.HTMLEscapeString(rows[len(rows)-1].Date))
	fmt.Fprintf(&b, `<text x="%d" y="12" font-size="10" fill="#555">max %s kWh (bars: production, ticks: consumption)</text>`, chartPad, f2(maxV))
	b.WriteString(`</svg>`)
	return template.HTML(b.String()) //nolint:gosec // built only from numbers and escaped dates
}

var reportTemplate = template.Must(template.New("report").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
<style>body{font:16px/1.5 system-ui,sans-serif;margin:2rem auto;max-width:48rem;padding:0 1rem}
table{border-collapse:collapse;width:100%}th,td{padding:.25rem .5rem;border-bottom:1px solid #ddd;text-align:right}
th:first-child,td:first-child{text-align:left}.note{color:#555;font-size:.9rem}</style></head>
<body><h1>{{.Title}}</h1>
{{.Chart}}
<table><thead><tr><th>Date</th><th>Production kWh</th><th>Consumption kWh</th><th>Net kWh</th>{{if .Rate}}<th>Value $</th>{{end}}</tr></thead><tbody>
{{range .Rows}}<tr><td>{{.Date}}</td><td>{{.Prod}}</td><td>{{.Cons}}</td><td>{{.Net}}</td>{{if $.Rate}}<td>{{.Value}}</td>{{end}}</tr>
{{end}}</tbody></table>
<p><strong>Total:</strong> {{.Totals.Prod}} kWh produced over {{.Totals.Days}} day(s), {{.Totals.Cons}} kWh consumed, net {{.Totals.Net}} kWh.</p>
{{if .Rate}}<p><strong>Value at {{.Rate}} per kWh:</strong> {{.Totals.Value}}</p>{{end}}
{{if .CO2}}<p class="note"><strong>CO2 avoided (estimate):</strong> {{.Totals.CO2}} kg, using {{.CO2}} kg CO2 per kWh. Grid emissions vary by region and year.</p>{{end}}
</body></html>
`))

func renderHTML(d ReportDoc) (string, error) {
	type row struct{ Date, Prod, Cons, Net, Value string }
	rows := make([]row, len(d.Rows))
	for i, r := range d.Rows {
		rows[i] = row{r.Date, f2(r.ProductionKWh), f2(r.ConsumptionKWh), f2(r.NetKWh), f2(r.ProductionKWh * d.RatePerKWh)}
	}
	t := d.Totals()
	data := map[string]any{
		"Title": d.Title, "Chart": barChart(d.Rows), "Rows": rows,
		"Totals": map[string]any{"Days": t.Days, "Prod": f2(t.ProductionKWh), "Cons": f2(t.ConsumptionKWh), "Net": f2(t.NetKWh), "Value": f2(t.ValueUSD), "CO2": fmt.Sprintf("%.0f", t.CO2AvoidedKg)},
	}
	if d.RatePerKWh > 0 {
		data["Rate"] = f2(d.RatePerKWh)
	}
	if d.CO2Factor > 0 {
		data["CO2"] = strconv.FormatFloat(d.CO2Factor, 'f', 3, 64)
	}
	var buf bytes.Buffer
	if err := reportTemplate.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
