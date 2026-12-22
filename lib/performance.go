package lib

import (
	"fmt"
	"strings"
)

// Performance flags.
const (
	FlagLow         = "low"          // ratio below the threshold on a day with enough expected output
	FlagLowForecast = "low-forecast" // too little expected output for the ratio to mean much
)

// PerformanceRow compares one day's production with the expected output.
// ExpectedWh and Ratio are nil when the provider had no value for that day.
type PerformanceRow struct {
	Date       string   `json:"date"`
	ActualWh   int      `json:"actual_wh"`
	ExpectedWh *float64 `json:"expected_wh,omitempty"`
	Ratio      *float64 `json:"ratio,omitempty"`
	Flag       string   `json:"flag,omitempty"`
}

// PerformanceSummary aggregates rows that have a ratio.
type PerformanceSummary struct {
	Days         int     `json:"days_scored"`
	AverageRatio float64 `json:"average_ratio"`
	LowDays      int     `json:"low_days"`
	// WeightedRatio is total actual over total expected, which weights sunny
	// days more than a plain average of daily ratios does.
	WeightedRatio float64 `json:"weighted_ratio"`
}

// BuildPerformance pairs production rows with expected output. A day whose
// expected output is under minExpectedWh is flagged low-forecast and never
// counted as low, because ratios on dim days are dominated by noise. A zero
// expected value yields no ratio rather than a division by zero.
func BuildPerformance(rows []DailyRow, expected map[string]float64, threshold, minExpectedWh float64) []PerformanceRow {
	out := make([]PerformanceRow, 0, len(rows))
	for _, r := range rows {
		pr := PerformanceRow{Date: r.Date, ActualWh: r.ProductionWh}
		if exp, ok := expected[r.Date]; ok {
			e := exp
			pr.ExpectedWh = &e
			if exp > 0 {
				ratio := float64(r.ProductionWh) / exp
				pr.Ratio = &ratio
			}
			switch {
			case exp < minExpectedWh:
				pr.Flag = FlagLowForecast
			case pr.Ratio != nil && *pr.Ratio < threshold:
				pr.Flag = FlagLow
			}
		}
		out = append(out, pr)
	}
	return out
}

// SummarizePerformance aggregates the scored (non low-forecast) days.
func SummarizePerformance(rows []PerformanceRow) PerformanceSummary {
	var s PerformanceSummary
	var sumRatio, actual, expected float64
	for _, r := range rows {
		if r.Ratio == nil || r.Flag == FlagLowForecast {
			continue
		}
		s.Days++
		sumRatio += *r.Ratio
		actual += float64(r.ActualWh)
		expected += *r.ExpectedWh
		if r.Flag == FlagLow {
			s.LowDays++
		}
	}
	if s.Days > 0 {
		s.AverageRatio = sumRatio / float64(s.Days)
		s.WeightedRatio = actual / expected
	}
	return s
}

// FormatPerformance renders the rows as text. With no expected values at all
// it prints the actual column only and says why.
func FormatPerformance(rows []PerformanceRow, s PerformanceSummary, provider string, threshold float64, providerErr error) string {
	var b strings.Builder
	b.WriteString("Production vs expected output\n\n")
	any := false
	for _, r := range rows {
		if r.ExpectedWh != nil {
			any = true
		}
	}
	if any {
		fmt.Fprintf(&b, "%-11s %10s %10s %7s  %s\n", "DATE", "ACTUAL kWh", "EXPECTED", "RATIO", "NOTE")
	} else {
		fmt.Fprintf(&b, "%-11s %10s\n", "DATE", "ACTUAL kWh")
	}
	for _, r := range rows {
		if !any {
			fmt.Fprintf(&b, "%-11s %10.1f\n", r.Date, float64(r.ActualWh)/1000)
			continue
		}
		exp, ratio := "-", "-"
		if r.ExpectedWh != nil {
			exp = fmt.Sprintf("%.1f", *r.ExpectedWh/1000)
		}
		if r.Ratio != nil {
			ratio = fmt.Sprintf("%.0f%%", *r.Ratio*100)
		}
		fmt.Fprintf(&b, "%-11s %10.1f %10s %7s  %s\n", r.Date, float64(r.ActualWh)/1000, exp, ratio, r.Flag)
	}
	switch {
	case providerErr != nil:
		fmt.Fprintf(&b, "\nExpected output unavailable (%s): %v\nShowing actual production only.\n", provider, providerErr)
	case !any:
		fmt.Fprintf(&b, "\n%s had no expected values for these days.\n", provider)
	default:
		fmt.Fprintf(&b, "\nProvider: %s. Scored %d day(s): average ratio %.0f%%, weighted %.0f%%, %d below %.0f%%.\n",
			provider, s.Days, s.AverageRatio*100, s.WeightedRatio*100, s.LowDays, threshold*100)
		b.WriteString("low-forecast days (very little expected output) are not scored. Expected output is a model estimate; a steady ratio well under 100% is normal, a falling one is the signal.\n")
	}
	return b.String()
}
