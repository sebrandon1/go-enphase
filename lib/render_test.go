package lib

import (
	"encoding/csv"
	"flag"
	"math"
	"os"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update-render", false, "rewrite render golden files")

func renderRows() []DailyRow {
	return []DailyRow{
		{Date: "2026-05-01", ProductionKWh: 20.5, ConsumptionKWh: 18, NetKWh: 2.5},
		{Date: "2026-05-02", ProductionKWh: 10, ConsumptionKWh: 0, NetKWh: 10},
		{Date: "2026-05-03", ProductionKWh: 0, ConsumptionKWh: 12.25, NetKWh: -12.25},
	}
}

func TestReportDocTotals(t *testing.T) {
	d := ReportDoc{Rows: renderRows(), RatePerKWh: 0.5, CO2Factor: 0.4}
	got := d.Totals()
	if got.Days != 3 || got.ProductionKWh != 30.5 || got.ConsumptionKWh != 30.25 || got.NetKWh != 0.25 || got.ValueUSD != 15.25 || math.Abs(got.CO2AvoidedKg-12.2) > 1e-9 {
		t.Errorf("totals = %+v", got)
	}
	if z := (ReportDoc{Rows: renderRows()}).Totals(); z.ValueUSD != 0 || z.CO2AvoidedKg != 0 {
		t.Errorf("no rate/factor must give zero value and CO2: %+v", z)
	}
	if (ReportDoc{}).Totals().Days != 0 {
		t.Error("empty doc")
	}
}

func TestRenderCSVEscapesAndParses(t *testing.T) {
	out, err := RenderReport(FormatCSV, ReportDoc{Rows: renderRows(), RatePerKWh: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	recs, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatalf("not valid CSV: %v\n%s", err, out)
	}
	if len(recs) != 4 || strings.Join(recs[0], ",") != "date,production_kwh,consumption_kwh,net_kwh,value_usd" || recs[1][4] != "2.05" {
		t.Errorf("records = %v", recs)
	}
	// A field with a comma, quote or newline must round-trip, not break columns.
	out, _ = RenderReport(FormatCSV, ReportDoc{Rows: []DailyRow{{Date: "a,\"b\"\nc", ProductionKWh: 1}}})
	recs, err = csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil || len(recs) != 2 || recs[1][0] != "a,\"b\"\nc" || len(recs[1]) != 4 {
		t.Errorf("escaping failed: %q %v %v", out, recs, err)
	}
}

func TestRenderUnknownFormat(t *testing.T) {
	if _, err := RenderReport("pdf", ReportDoc{}); err == nil || !strings.Contains(err.Error(), "unknown format") {
		t.Errorf("err = %v", err)
	}
	if !ValidFormat("md") || ValidFormat("pdf") || ValidFormat("") {
		t.Error("ValidFormat")
	}
}

func TestRenderGolden(t *testing.T) {
	d := ReportDoc{Title: "Production report: 2026-05", Rows: renderRows(), RatePerKWh: 0.25, CO2Factor: DefaultCO2KgPerKWh}
	for _, f := range []string{FormatMD, FormatHTML} {
		got, err := RenderReport(f, d)
		if err != nil {
			t.Fatal(err)
		}
		path := "testdata/report." + f + ".golden"
		if *updateGolden {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s differs from %s (run with -update-render to refresh):\n%s", f, path, got)
		}
	}
}

func TestRenderHTMLEscapesAndHasChart(t *testing.T) {
	d := ReportDoc{Title: `<script>alert(1)</script>`, Rows: []DailyRow{{Date: `"><img src=x>`, ProductionKWh: 5}}}
	out, err := RenderReport(FormatHTML, d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "<script>alert") || strings.Contains(out, `"><img`) {
		t.Errorf("unescaped input in HTML:\n%s", out)
	}
	if !strings.Contains(out, "<svg") || !strings.Contains(out, "<rect") {
		t.Error("expected an inline SVG chart")
	}
	if strings.Contains(out, "Value $") || strings.Contains(out, "CO2 avoided") {
		t.Error("value and CO2 should be hidden without a rate or factor")
	}
}

func TestBarChartEdgeCases(t *testing.T) {
	if barChart(nil) != "" {
		t.Error("no rows, no chart")
	}
	// All-zero data must not divide by zero or emit NaN.
	if svg := string(barChart([]DailyRow{{Date: "d"}})); strings.Contains(svg, "NaN") || strings.Contains(svg, "Inf") {
		t.Errorf("bad numbers: %s", svg)
	}
	// Consumption is drawn as a tick only when present.
	with := string(barChart([]DailyRow{{Date: "d", ProductionKWh: 1, ConsumptionKWh: 2}}))
	without := string(barChart([]DailyRow{{Date: "d", ProductionKWh: 1}}))
	if !strings.Contains(with, `stroke="#2f6fb3"`) || strings.Contains(without, `stroke="#2f6fb3"`) {
		t.Error("consumption tick")
	}
}

func TestMarkdownWithoutRate(t *testing.T) {
	out := renderMarkdown(ReportDoc{Title: "T", Rows: renderRows()})
	if strings.Contains(out, "Value") || strings.Contains(out, "CO2") || !strings.Contains(out, "|---|---|---|---|\n") {
		t.Errorf("out = %s", out)
	}
}
