package lib

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

var utc = time.UTC

// fleetSpec describes a synthetic fleet: per-serial multipliers and behavior.
type fleetSpec struct {
	n     int
	days  int
	cloud func(day int, hour float64) float64 // fleet-wide multiplier (default 1)
	panel func(serial string, day int, hour float64) (mult float64, report bool)
}

// buildFleet produces a poll every 15 minutes from 05:00 to 21:00 for each day.
// Healthy panels follow a sine day curve peaking at 250 W.
func buildFleet(spec fleetSpec) []InverterSample {
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, utc)
	var out []InverterSample
	for d := 0; d < spec.days; d++ {
		for q := 0; q < 64; q++ { // 05:00 .. 21:00
			hour := 5 + float64(q)*0.25
			ts := start.AddDate(0, 0, d).Add(time.Duration(hour * float64(time.Hour)))
			curve := math.Sin((hour - 6) / 14 * math.Pi)
			if curve <= 0 {
				continue
			}
			cloud := 1.0
			if spec.cloud != nil {
				cloud = spec.cloud(d, hour)
			}
			for i := 0; i < spec.n; i++ {
				serial := fmt.Sprintf("SN%03d", i+1)
				mult, report := 1.0, true
				if spec.panel != nil {
					mult, report = spec.panel(serial, d, hour)
				}
				if !report {
					continue
				}
				out = append(out, InverterSample{TS: ts, Serial: serial, Watts: int(250 * curve * cloud * mult)})
			}
		}
	}
	return out
}

func cfgUTC() HealthConfig {
	c := DefaultHealthConfig()
	c.Location = utc
	return c
}

func findingFor(findings []PanelFinding, serial string) *PanelFinding {
	for i := range findings {
		if findings[i].Serial == serial {
			return &findings[i]
		}
	}
	return nil
}

func TestHealthyFleetHasNoFindings(t *testing.T) {
	stats, findings := AnalyzePanels(buildFleet(fleetSpec{n: 10, days: 7}), cfgUTC())
	if len(findings) != 0 {
		t.Errorf("findings = %+v", findings)
	}
	if len(stats) != 10 || stats[0].Serial != "SN001" || stats[0].MedianRatio < 0.99 || stats[0].MedianRatio > 1.01 {
		t.Errorf("stats[0] = %+v", stats[0])
	}
	if stats[0].DaysObserved != 7 {
		t.Errorf("days = %d", stats[0].DaysObserved)
	}
}

func TestFleetWideCloudDipFlagsNothing(t *testing.T) {
	cloud := func(day int, hour float64) float64 {
		if day == 3 {
			return 0.15 // an overcast day
		}
		if hour >= 11 && hour < 13 {
			return 0.3 // a passing cloud bank every day
		}
		return 1
	}
	_, findings := AnalyzePanels(buildFleet(fleetSpec{n: 10, days: 7, cloud: cloud}), cfgUTC())
	if len(findings) != 0 {
		t.Errorf("a fleet-wide dip must not flag anyone: %+v", findings)
	}
}

func TestLowLightPeriodsAreIgnored(t *testing.T) {
	// One panel is far lower, but only while the fleet median is under 20 W (never judged).
	spec := fleetSpec{n: 6, days: 5, panel: func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN001" && (h < 6.3 || h > 19.7) {
			return 0.0, true
		}
		return 1, true
	}}
	_, findings := AnalyzePanels(buildFleet(spec), cfgUTC())
	if len(findings) != 0 {
		t.Errorf("dawn and dusk must not produce findings: %+v", findings)
	}
}

func TestDeadPanelStoppedReporting(t *testing.T) {
	spec := fleetSpec{n: 8, days: 3, panel: func(serial string, d int, h float64) (float64, bool) {
		return 1, serial != "SN004" || d < 1 // gone from day 1 on
	}}
	_, findings := AnalyzePanels(buildFleet(spec), cfgUTC())
	f := findingFor(findings, "SN004")
	if f == nil || f.Kind != FindingDead || !strings.Contains(f.Detail, "no report for") {
		t.Fatalf("findings = %+v", findings)
	}
	if len(findings) != 1 {
		t.Errorf("only the dead panel should be flagged: %+v", findings)
	}
}

func TestPanelReportingZeroIsDeadWithinADay(t *testing.T) {
	spec := fleetSpec{n: 8, days: 2, panel: func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN002" && d == 1 {
			return 0, true
		}
		return 1, true
	}}
	_, findings := AnalyzePanels(buildFleet(spec), cfgUTC())
	f := findingFor(findings, "SN002")
	if f == nil || f.Kind != FindingDead || !strings.Contains(f.Detail, "0 W") {
		t.Errorf("findings = %+v", findings)
	}
}

func TestUnderperformingPanel(t *testing.T) {
	spec := fleetSpec{n: 10, days: 7, panel: func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN007" {
			return 0.6, true
		}
		return 1, true
	}}
	stats, findings := AnalyzePanels(buildFleet(spec), cfgUTC())
	f := findingFor(findings, "SN007")
	if f == nil || f.Kind != FindingUnderperforming || !strings.Contains(f.Detail, "7 of 7 days") {
		t.Fatalf("findings = %+v", findings)
	}
	if len(findings) != 1 {
		t.Errorf("neighbors must be unaffected: %+v", findings)
	}
	for _, s := range stats {
		if s.Serial == "SN007" && (s.MedianRatio < 0.55 || s.MedianRatio > 0.65 || s.DaysBelowThreshold != 7) {
			t.Errorf("stat = %+v", s)
		}
	}
}

func TestUnderperformingNeedsEnoughDays(t *testing.T) {
	low := func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN001" && d < 2 {
			return 0.5, true
		}
		return 1, true
	}
	_, findings := AnalyzePanels(buildFleet(fleetSpec{n: 8, days: 7, panel: low}), cfgUTC())
	if len(findings) != 0 {
		t.Errorf("2 low days is below the 3-day minimum: %+v", findings)
	}
	cfg := cfgUTC()
	cfg.MinDaysBelow = 2
	_, findings = AnalyzePanels(buildFleet(fleetSpec{n: 8, days: 7, panel: low}), cfg)
	if findingFor(findings, "SN001") == nil {
		t.Errorf("a lower minimum should flag it: %+v", findings)
	}
}

func TestShadePatternWindow(t *testing.T) {
	spec := fleetSpec{n: 10, days: 7, panel: func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN005" && h >= 10 && h < 12 {
			return 0.4, true // shaded 10:00-12:00 every day
		}
		return 1, true
	}}
	_, findings := AnalyzePanels(buildFleet(spec), cfgUTC())
	f := findingFor(findings, "SN005")
	if f == nil || f.Kind != FindingShade || !strings.Contains(f.Detail, "10:00-12:00") {
		t.Errorf("findings = %+v", findings)
	}
	if len(findings) != 1 {
		t.Errorf("only the shaded panel: %+v", findings)
	}
}

func TestOneOffShadeIsNotAPattern(t *testing.T) {
	spec := fleetSpec{n: 10, days: 7, panel: func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN005" && d == 2 && h >= 10 && h < 12 {
			return 0.4, true
		}
		return 1, true
	}}
	if _, findings := AnalyzePanels(buildFleet(spec), cfgUTC()); len(findings) != 0 {
		t.Errorf("a single day is not a pattern: %+v", findings)
	}
}

func TestIntermittentDetectedWhenMedianIsHealthy(t *testing.T) {
	// Dips on every 4th poll: the median stays healthy, so only variance reveals it.
	spec := fleetSpec{n: 10, days: 5, panel: func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN003" && int(h*4)%4 == 0 {
			return 0.02, true
		}
		return 1, true
	}}
	_, findings := AnalyzePanels(buildFleet(spec), cfgUTC())
	f := findingFor(findings, "SN003")
	if f == nil || f.Kind != FindingIntermittent {
		t.Errorf("findings = %+v", findings)
	}
}

func TestAnalyzePanelsEdgeCases(t *testing.T) {
	if s, f := AnalyzePanels(nil, HealthConfig{}); s != nil || f != nil {
		t.Errorf("empty input: %v %v", s, f)
	}
	// Too few inverters for a meaningful median: nothing is judged, nothing is flagged.
	stats, findings := AnalyzePanels(buildFleet(fleetSpec{n: 2, days: 5}), cfgUTC())
	if len(findings) != 0 || len(stats) != 2 || stats[0].Samples != 0 {
		t.Errorf("two inverters: stats=%+v findings=%+v", stats, findings)
	}
	// A partially filled config falls back to defaults rather than dividing by zero.
	if _, f := AnalyzePanels(buildFleet(fleetSpec{n: 6, days: 4}), HealthConfig{Threshold: 0.8, MinDaysBelow: 3, MinFleetMedianW: 20}); len(f) != 0 {
		t.Errorf("zero config findings = %+v", f)
	}
}

func TestWindowIgnoresOldData(t *testing.T) {
	// SN001 was bad only in the first 10 days; the trailing 7-day window is clean.
	spec := fleetSpec{n: 8, days: 17, panel: func(serial string, d int, h float64) (float64, bool) {
		if serial == "SN001" && d < 10 {
			return 0.4, true
		}
		return 1, true
	}}
	if _, findings := AnalyzePanels(buildFleet(spec), cfgUTC()); len(findings) != 0 {
		t.Errorf("old problems outside the window: %+v", findings)
	}
}

func TestPercentileAndHourRanges(t *testing.T) {
	v := []float64{1, 2, 3, 4, 5}
	if median(v) != 3 || percentile(v, 0) != 1 || percentile(v, 1) != 5 || percentile(v, 0.25) != 2 || percentile(nil, 0.5) != 0 {
		t.Error("percentile wrong")
	}
	if got := median([]float64{1, 2, 3, 4}); got != 2.5 {
		t.Errorf("even median = %v", got)
	}
	if got := hourRanges([]int{10, 11, 15}); got != "10:00-12:00, 15:00-16:00" {
		t.Errorf("hourRanges = %q", got)
	}
	if got := hourRanges([]int{9}); got != "09:00-10:00" {
		t.Errorf("single hour = %q", got)
	}
}
