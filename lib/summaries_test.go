package lib

import (
	"math"
	"strings"
	"testing"
	"time"
)

func nearAbs(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// series returns n days starting at start, each producing wh.
func series(start string, n, wh int) *EnergyLifetime {
	p := make([]int, n)
	for i := range p {
		p[i] = wh
	}
	return &EnergyLifetime{StartDate: start, Production: p}
}

var summaryNow = time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC)

func TestComputeSREC(t *testing.T) {
	// 1000 Wh/day from 2026-01-01.
	r, err := ComputeSREC(series("2026-01-01", 200, 1000), "42", "2026-03", summaryNow, 0.4)
	if err != nil {
		t.Fatal(err)
	}
	// Jan 31 + Feb 28 = 59 days before March; March has 31.
	if !nearAbs(r.ReadingStartKWh, 59) || !nearAbs(r.ReadingEndKWh, 90) || !nearAbs(r.MonthKWh, 31) || r.DaysCounted != 31 || !nearAbs(r.CO2AvoidedKg, 12.4) {
		t.Errorf("srec = %+v", r)
	}
	if r.SchemaVersion != SummarySchemaVersion || r.SystemID != "42" || r.Note == "" {
		t.Errorf("metadata = %+v", r)
	}
}

func TestComputeSRECPartialAndFutureMonths(t *testing.T) {
	r, err := ComputeSREC(series("2026-01-01", 200, 1000), "", "2026-06", summaryNow, 0)
	if err != nil {
		t.Fatal(err)
	}
	if r.DaysCounted != 14 { // June 1..14: today is incomplete
		t.Errorf("days = %d, want 14", r.DaysCounted)
	}
	if r.CO2AvoidedKg != 0 {
		t.Error("zero factor should give zero CO2")
	}
	if _, err := ComputeSREC(series("2026-01-01", 200, 1000), "", "2026-07", summaryNow, 0); err == nil || !strings.Contains(err.Error(), "no complete days") {
		t.Errorf("future month: %v", err)
	}
	// The first of the current month has no complete day yet.
	first := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	if _, err := ComputeSREC(series("2026-01-01", 200, 1000), "", "2026-06", first, 0); err == nil {
		t.Error("expected no complete days")
	}
}

func TestComputeSRECErrors(t *testing.T) {
	if _, err := ComputeSREC(series("2026-01-01", 5, 1), "", "March", summaryNow, 0); err == nil || !strings.Contains(err.Error(), "invalid month") {
		t.Errorf("bad month: %v", err)
	}
	if _, err := ComputeSREC(nil, "", "2026-03", summaryNow, 0); err == nil || !strings.Contains(err.Error(), "no production data") {
		t.Errorf("nil: %v", err)
	}
	if _, err := ComputeSREC(&EnergyLifetime{StartDate: "x", Production: []int{1}}, "", "2026-03", summaryNow, 0); err == nil || !strings.Contains(err.Error(), "invalid start date") {
		t.Errorf("bad start: %v", err)
	}
}

func TestComputeSRECMonthBeforeSystemStart(t *testing.T) {
	r, err := ComputeSREC(series("2026-03-10", 100, 1000), "", "2026-02", summaryNow, 0)
	if err != nil {
		t.Fatal(err)
	}
	if r.MonthKWh != 0 || r.ReadingStartKWh != 0 {
		t.Errorf("a month before the first reading has no production: %+v", r)
	}
}

func TestComputeTax(t *testing.T) {
	// 2025 full year at 2000 Wh/day, 2026 begins 2026-01-01.
	prod := series("2025-01-01", 365+166, 2000)
	r, err := ComputeTax(prod, "7", 2025, summaryNow, 0.2, 0.386)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Months) != 12 || r.DaysCounted != 365 || !nearAbs(r.TotalKWh, 730) || !nearAbs(r.ValueUSD, 146) || !nearAbs(r.CO2AvoidedKg, 730*0.386) {
		t.Errorf("tax = %+v", r)
	}
	if r.Months[0].Month != "2025-01" || !nearAbs(r.Months[0].KWh, 62) || !nearAbs(r.Months[1].KWh, 56) {
		t.Errorf("months = %+v", r.Months[:2])
	}
	// The current year counts complete days only.
	cur, err := ComputeTax(prod, "", 2026, summaryNow, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cur.DaysCounted != 165 || cur.Months[6].KWh != 0 || cur.ValueUSD != 0 { // Jan 1..Jun 14
		t.Errorf("current year days = %d, july = %v", cur.DaysCounted, cur.Months[6].KWh)
	}
}

func TestComputeTaxErrors(t *testing.T) {
	prod := series("2025-01-01", 30, 1000)
	for _, y := range []int{1999, 2101} {
		if _, err := ComputeTax(prod, "", y, summaryNow, 0, 0); err == nil || !strings.Contains(err.Error(), "invalid year") {
			t.Errorf("year %d: %v", y, err)
		}
	}
	if _, err := ComputeTax(prod, "", 2024, summaryNow, 0, 0); err == nil || !strings.Contains(err.Error(), "no production recorded") {
		t.Errorf("no data year: %v", err)
	}
	if _, err := ComputeTax(&EnergyLifetime{}, "", 2025, summaryNow, 0, 0); err == nil {
		t.Error("empty series")
	}
}

func TestFormatSRECAndTax(t *testing.T) {
	s := FormatSREC(&SRECReport{Month: "2026-03", ReadingStartKWh: 59, ReadingEndKWh: 90, MonthKWh: 31, DaysCounted: 31, CO2AvoidedKg: 12.4, Note: derivedNote})
	for _, want := range []string{"SREC production report for 2026-03", "59.000 kWh", "31.000 kWh  (31 day(s))", "CO2 avoided (estimate)", "not read from the meter register"} {
		if !strings.Contains(s, want) {
			t.Errorf("srec text missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(FormatSREC(&SRECReport{Month: "m"}), "CO2") {
		t.Error("CO2 should be hidden at zero")
	}
	tx := FormatTax(&TaxReport{Year: 2025, Months: []TaxMonth{{"2025-01", 62}}, TotalKWh: 62, DaysCounted: 31, ValueUSD: 12.4, RatePerKWh: 0.2, CO2AvoidedKg: 24, Note: derivedNote})
	for _, want := range []string{"Annual production summary for 2025", "2025-01", "Value at 0.20 per kWh: 12.40", "not tax advice"} {
		if !strings.Contains(tx, want) {
			t.Errorf("tax text missing %q:\n%s", want, tx)
		}
	}
	if strings.Contains(FormatTax(&TaxReport{Year: 2025}), "Value at") {
		t.Error("value hidden at zero")
	}
}
