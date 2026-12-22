package lib

import (
	"errors"
	"fmt"
	"time"
)

// SummarySchemaVersion identifies the JSON structure of the SREC and tax reports.
const SummarySchemaVersion = 1

// SRECReport is the monthly production figure SREC programs ask for.
type SRECReport struct {
	SchemaVersion   int     `json:"schema_version"`
	SystemID        string  `json:"system_id,omitempty"`
	Month           string  `json:"month"`
	DaysCounted     int     `json:"days_counted"`
	ReadingStartKWh float64 `json:"reading_start_kwh"`
	ReadingEndKWh   float64 `json:"reading_end_kwh"`
	MonthKWh        float64 `json:"month_kwh"`
	CO2AvoidedKg    float64 `json:"co2_avoided_kg,omitempty"`
	Note            string  `json:"note"`
}

// TaxMonth is one month of the annual summary.
type TaxMonth struct {
	Month string  `json:"month"`
	KWh   float64 `json:"kwh"`
}

// TaxReport is an annual production summary.
type TaxReport struct {
	SchemaVersion int        `json:"schema_version"`
	SystemID      string     `json:"system_id,omitempty"`
	Year          int        `json:"year"`
	DaysCounted   int        `json:"days_counted"`
	Months        []TaxMonth `json:"months"`
	TotalKWh      float64    `json:"total_kwh"`
	ValueUSD      float64    `json:"value_usd,omitempty"`
	RatePerKWh    float64    `json:"rate_per_kwh,omitempty"`
	CO2AvoidedKg  float64    `json:"co2_avoided_kg,omitempty"`
	Note          string     `json:"note"`
}

const derivedNote = "Derived from the cloud's daily production totals, not read from the meter register. For a program that needs the revenue-grade meter display, use that reading."

// prodByDate indexes a production series by YYYY-MM-DD.
func prodByDate(prod *EnergyLifetime) (map[string]int, error) {
	if prod == nil || len(prod.Production) == 0 {
		return nil, errors.New("no production data for this system")
	}
	start, err := time.Parse("2006-01-02", prod.StartDate)
	if err != nil {
		return nil, fmt.Errorf("production series has an invalid start date %q", prod.StartDate)
	}
	m := make(map[string]int, len(prod.Production))
	for i, wh := range prod.Production {
		m[start.AddDate(0, 0, i).Format("2006-01-02")] = wh
	}
	return m, nil
}

// ComputeSREC derives the month's meter readings from the full production
// history (which must start at the system's first day): the reading at a date
// is the sum of every day up to and including it. Only complete days (before
// now) are counted.
func ComputeSREC(prod *EnergyLifetime, systemID, month string, now time.Time, co2Factor float64) (*SRECReport, error) {
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return nil, fmt.Errorf("invalid month %q, expected YYYY-MM", month)
	}
	byDate, err := prodByDate(prod)
	if err != nil {
		return nil, err
	}
	lastDay := first.AddDate(0, 1, -1)
	if y := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1); lastDay.After(y) {
		lastDay = y
	}
	if lastDay.Before(first) {
		return nil, fmt.Errorf("%s has no complete days yet", month)
	}
	startDate, _ := time.Parse("2006-01-02", prod.StartDate)
	var before, inMonth, days int
	for d := startDate; !d.After(lastDay); d = d.AddDate(0, 0, 1) {
		wh := byDate[d.Format("2006-01-02")]
		if d.Before(first) {
			before += wh
		} else {
			inMonth += wh
			days++
		}
	}
	r := &SRECReport{
		SchemaVersion: SummarySchemaVersion, SystemID: systemID, Month: month, DaysCounted: days,
		ReadingStartKWh: float64(before) / 1000, ReadingEndKWh: float64(before+inMonth) / 1000,
		MonthKWh: float64(inMonth) / 1000, Note: derivedNote,
	}
	r.CO2AvoidedKg = r.MonthKWh * co2Factor
	return r, nil
}

// ComputeTax sums a calendar year of production by month. Only complete days
// (before now) are counted.
func ComputeTax(prod *EnergyLifetime, systemID string, year int, now time.Time, rate, co2Factor float64) (*TaxReport, error) {
	if year < 2000 || year > 2100 {
		return nil, fmt.Errorf("invalid year %d", year)
	}
	byDate, err := prodByDate(prod)
	if err != nil {
		return nil, err
	}
	yesterday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	r := &TaxReport{SchemaVersion: SummarySchemaVersion, SystemID: systemID, Year: year, RatePerKWh: rate, Note: derivedNote}
	totalWh := 0
	for m := time.January; m <= time.December; m++ {
		monthStart := time.Date(year, m, 1, 0, 0, 0, 0, time.UTC)
		wh := 0
		for d := monthStart; d.Month() == m; d = d.AddDate(0, 0, 1) {
			if d.After(yesterday) {
				break
			}
			if v, ok := byDate[d.Format("2006-01-02")]; ok {
				wh += v
				r.DaysCounted++
			}
		}
		totalWh += wh
		r.Months = append(r.Months, TaxMonth{Month: monthStart.Format("2006-01"), KWh: float64(wh) / 1000})
	}
	if r.DaysCounted == 0 {
		return nil, fmt.Errorf("no production recorded for %d", year)
	}
	r.TotalKWh = float64(totalWh) / 1000
	if rate > 0 {
		r.ValueUSD = r.TotalKWh * rate
	}
	r.CO2AvoidedKg = r.TotalKWh * co2Factor
	return r, nil
}

// FormatSREC renders the SREC report as text.
func FormatSREC(r *SRECReport) string {
	s := fmt.Sprintf("SREC production report for %s\n\n  Meter reading at start:  %12.3f kWh\n  Meter reading at end:    %12.3f kWh\n  Production in month:     %12.3f kWh  (%d day(s))\n",
		r.Month, r.ReadingStartKWh, r.ReadingEndKWh, r.MonthKWh, r.DaysCounted)
	if r.CO2AvoidedKg > 0 {
		s += fmt.Sprintf("  CO2 avoided (estimate):  %12.0f kg\n", r.CO2AvoidedKg)
	}
	return s + "\n" + r.Note + "\n"
}

// FormatTax renders the annual summary as text.
func FormatTax(r *TaxReport) string {
	s := fmt.Sprintf("Annual production summary for %d\n\n%-9s %12s\n", r.Year, "MONTH", "kWh")
	for _, m := range r.Months {
		s += fmt.Sprintf("%-9s %12.1f\n", m.Month, m.KWh)
	}
	s += fmt.Sprintf("\nTotal: %.1f kWh over %d day(s) with data\n", r.TotalKWh, r.DaysCounted)
	if r.ValueUSD > 0 {
		s += fmt.Sprintf("Value at %.2f per kWh: %.2f\n", r.RatePerKWh, r.ValueUSD)
	}
	if r.CO2AvoidedKg > 0 {
		s += fmt.Sprintf("CO2 avoided (estimate): %.0f kg\n", r.CO2AvoidedKg)
	}
	return s + "\n" + r.Note + "\nThis is a production summary, not tax advice; ask your tax professional which figures apply to credits such as the ITC.\n"
}
