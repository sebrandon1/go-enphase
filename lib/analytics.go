package lib

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// InverterSample is one inverter's reported watts at one poll. All inverters
// read in the same poll share a timestamp.
type InverterSample struct {
	TS     time.Time `json:"ts"`
	Serial string    `json:"serial"`
	Watts  int       `json:"watts"`
}

// HealthConfig tunes AnalyzePanels. DefaultHealthConfig documents each default.
type HealthConfig struct {
	// MinFleetMedianW ignores polls where the fleet median is below this, so
	// dawn, dusk and heavy overcast cannot produce false findings.
	MinFleetMedianW float64
	// MinReporters is the fewest inverters a poll needs to have a meaningful median.
	MinReporters int
	// Threshold is the fraction of the fleet median below which a panel counts as low.
	Threshold float64
	// MinDaysBelow is how many days a panel must be low to count as underperforming.
	MinDaysBelow int
	// WindowDays is how many trailing days are considered.
	WindowDays int
	// DeadAfter is how long of daylight a panel may go without reporting.
	DeadAfter time.Duration
	// IntermittentCV is the coefficient of variation of a panel's ratio above
	// which it is flagged as erratic.
	IntermittentCV float64
	// MinSamplesForCV is the fewest ratio samples needed to judge variance.
	MinSamplesForCV int
	// ShadeMinDays is how many days the same hour must dip to count as shade.
	ShadeMinDays int
	// Location defines the local day and hour used for grouping (default time.Local).
	Location *time.Location
}

// DefaultHealthConfig returns the defaults.
//
// Rationale: 20 W median ignores twilight; 0.8 is well outside the 5-10%
// spread of healthy panels with different orientation or soiling; 3 of 7 days
// avoids flagging a single bad-weather day; 6 hours is longer than any normal
// communication gap in daylight.
func DefaultHealthConfig() HealthConfig {
	return HealthConfig{
		MinFleetMedianW: 20, MinReporters: 3, Threshold: 0.8, MinDaysBelow: 3, WindowDays: 7,
		DeadAfter: 6 * time.Hour, IntermittentCV: 0.5, MinSamplesForCV: 20, ShadeMinDays: 3,
		Location: time.Local,
	}
}

// FindingKind classifies a panel finding.
type FindingKind string

// Finding kinds.
const (
	FindingDead            FindingKind = "dead"
	FindingUnderperforming FindingKind = "underperforming"
	FindingShade           FindingKind = "shade-pattern"
	FindingIntermittent    FindingKind = "intermittent"
)

// PanelStat summarizes one inverter relative to the fleet.
type PanelStat struct {
	Serial             string    `json:"serial"`
	Samples            int       `json:"samples"`
	MedianRatio        float64   `json:"median_ratio"`
	P10Ratio           float64   `json:"p10_ratio"`
	DaysObserved       int       `json:"days_observed"`
	DaysBelowThreshold int       `json:"days_below_threshold"`
	LastReport         time.Time `json:"last_report"`
}

// PanelFinding is a problem found for one inverter.
type PanelFinding struct {
	Serial string      `json:"serial"`
	Kind   FindingKind `json:"kind"`
	Detail string      `json:"detail"`
}

// ratioSample is a sample normalized by the fleet median at the same poll.
type ratioSample struct {
	ts    time.Time
	ratio float64
}

// AnalyzePanels compares each inverter to the fleet median at the same moment,
// so fleet-wide effects (clouds, haze, dawn) cancel out and only panels that
// differ from their neighbors are flagged. It returns one PanelStat per
// inverter (sorted by serial) and the findings.
func AnalyzePanels(samples []InverterSample, cfg HealthConfig) ([]PanelStat, []PanelFinding) {
	cfg = cfg.withDefaults()
	if len(samples) == 0 {
		return nil, nil
	}
	newest := samples[0].TS
	lastSeen := map[string]time.Time{}
	for _, s := range samples {
		if s.TS.After(newest) {
			newest = s.TS
		}
		if s.TS.After(lastSeen[s.Serial]) {
			lastSeen[s.Serial] = s.TS
		}
	}
	cutoff := newest.AddDate(0, 0, -cfg.WindowDays)

	ratios, daylight := normalize(samples, cfg, cutoff)
	var stats []PanelStat
	var findings []PanelFinding
	for _, serial := range sortedKeys(lastSeen) {
		st, fs := analyzeOne(serial, ratios[serial], lastSeen[serial], daylight, cfg)
		stats = append(stats, st)
		findings = append(findings, fs...)
	}
	return stats, findings
}

// withDefaults replaces zero fields with their defaults, so a partially filled
// HealthConfig never produces degenerate rules such as DeadAfter of zero.
func (cfg HealthConfig) withDefaults() HealthConfig {
	d := DefaultHealthConfig()
	if cfg.Location == nil {
		cfg.Location = d.Location
	}
	if cfg.MinFleetMedianW <= 0 {
		cfg.MinFleetMedianW = d.MinFleetMedianW
	}
	if cfg.MinReporters <= 0 {
		cfg.MinReporters = d.MinReporters
	}
	if cfg.Threshold <= 0 {
		cfg.Threshold = d.Threshold
	}
	if cfg.MinDaysBelow <= 0 {
		cfg.MinDaysBelow = d.MinDaysBelow
	}
	if cfg.WindowDays <= 0 {
		cfg.WindowDays = d.WindowDays
	}
	if cfg.DeadAfter <= 0 {
		cfg.DeadAfter = d.DeadAfter
	}
	if cfg.IntermittentCV <= 0 {
		cfg.IntermittentCV = d.IntermittentCV
	}
	if cfg.MinSamplesForCV <= 0 {
		cfg.MinSamplesForCV = d.MinSamplesForCV
	}
	if cfg.ShadeMinDays <= 0 {
		cfg.ShadeMinDays = d.ShadeMinDays
	}
	return cfg
}

// normalize groups samples by poll and divides each by that poll's fleet
// median. Polls with too few reporters or a median below the minimum are
// skipped. It also returns the sorted timestamps of the polls that were usable.
func normalize(samples []InverterSample, cfg HealthConfig, cutoff time.Time) (map[string][]ratioSample, []time.Time) {
	byTS := map[int64][]InverterSample{}
	for _, s := range samples {
		if s.TS.Before(cutoff) {
			continue
		}
		byTS[s.TS.Unix()] = append(byTS[s.TS.Unix()], s)
	}
	out := map[string][]ratioSample{}
	var daylight []time.Time
	for ts, group := range byTS {
		if len(group) < cfg.MinReporters {
			continue
		}
		watts := make([]float64, len(group))
		for i, s := range group {
			watts[i] = float64(s.Watts)
		}
		med := median(watts)
		if med < cfg.MinFleetMedianW {
			continue
		}
		t := time.Unix(ts, 0)
		daylight = append(daylight, t)
		for _, s := range group {
			out[s.Serial] = append(out[s.Serial], ratioSample{t, float64(s.Watts) / med})
		}
	}
	sort.Slice(daylight, func(i, j int) bool { return daylight[i].Before(daylight[j]) })
	return out, daylight
}

func analyzeOne(serial string, rs []ratioSample, last time.Time, daylight []time.Time, cfg HealthConfig) (PanelStat, []PanelFinding) {
	st := PanelStat{Serial: serial, Samples: len(rs), LastReport: last}
	days := groupByDay(rs, cfg.Location)
	st.DaysObserved = len(days)
	if len(rs) > 0 {
		vals := make([]float64, len(rs))
		for i, r := range rs {
			vals[i] = r.ratio
		}
		st.MedianRatio, st.P10Ratio = median(vals), percentile(vals, 0.10)
	}
	for _, d := range days {
		if median(d) < cfg.Threshold {
			st.DaysBelowThreshold++
		}
	}

	if f, ok := deadFinding(serial, last, daylight, cfg); ok {
		return st, []PanelFinding{f}
	}
	if f, ok := zeroFinding(serial, days); ok {
		return st, []PanelFinding{f}
	}
	if st.DaysBelowThreshold >= cfg.MinDaysBelow {
		return st, []PanelFinding{{serial, FindingUnderperforming, fmt.Sprintf(
			"below %.0f%% of the fleet median on %d of %d days (median ratio %.2f)",
			cfg.Threshold*100, st.DaysBelowThreshold, st.DaysObserved, st.MedianRatio)}}
	}
	if f, ok := shadeFinding(serial, rs, cfg); ok {
		return st, []PanelFinding{f}
	}
	if f, ok := intermittentFinding(serial, rs, cfg); ok {
		return st, []PanelFinding{f}
	}
	return st, nil
}

// deadFinding flags a panel whose last report is at least DeadAfter older than
// the newest usable daylight poll.
func deadFinding(serial string, last time.Time, daylight []time.Time, cfg HealthConfig) (PanelFinding, bool) {
	if len(daylight) == 0 {
		return PanelFinding{}, false
	}
	latest := daylight[len(daylight)-1]
	gap := latest.Sub(last)
	if gap < cfg.DeadAfter {
		return PanelFinding{}, false
	}
	return PanelFinding{serial, FindingDead, fmt.Sprintf("no report for %s while the rest of the fleet was producing (last seen %s)",
		gap.Round(time.Minute), last.In(cfg.Location).Format("2006-01-02 15:04"))}, true
}

// minZeroSamples is how many daylight polls of 0 W on the latest day make a panel dead.
const minZeroSamples = 5

// zeroFinding flags a panel that reported 0 W for the whole latest day while
// the fleet was producing; waiting for several days would delay a clear failure.
func zeroFinding(serial string, days map[string][]float64) (PanelFinding, bool) {
	if len(days) == 0 {
		return PanelFinding{}, false
	}
	latest := sortedKeys(days)
	last := days[latest[len(latest)-1]]
	if len(last) < minZeroSamples || median(last) != 0 {
		return PanelFinding{}, false
	}
	return PanelFinding{serial, FindingDead, fmt.Sprintf("reported 0 W in all %d daylight polls on %s while the fleet was producing", len(last), latest[len(latest)-1])}, true
}

// shadeFinding flags a panel that is normally fine but dips below the
// threshold in the same local hour on several different days.
func shadeFinding(serial string, rs []ratioSample, cfg HealthConfig) (PanelFinding, bool) {
	type hourDay struct {
		hour int
		day  string
	}
	cells := map[hourDay][]float64{}
	for _, r := range rs {
		t := r.ts.In(cfg.Location)
		k := hourDay{t.Hour(), t.Format("2006-01-02")}
		cells[k] = append(cells[k], r.ratio)
	}
	dipDays, seenDays := map[int]int{}, map[int]int{}
	for k, v := range cells {
		seenDays[k.hour]++
		if median(v) < cfg.Threshold {
			dipDays[k.hour]++
		}
	}
	var hours []int
	for h, n := range dipDays {
		if n >= cfg.ShadeMinDays && float64(n) >= 0.7*float64(seenDays[h]) {
			hours = append(hours, h)
		}
	}
	if len(hours) == 0 {
		return PanelFinding{}, false
	}
	sort.Ints(hours)
	return PanelFinding{serial, FindingShade, fmt.Sprintf("dips below %.0f%% of the fleet median around %s on most days",
		cfg.Threshold*100, hourRanges(hours))}, true
}

func intermittentFinding(serial string, rs []ratioSample, cfg HealthConfig) (PanelFinding, bool) {
	if len(rs) < cfg.MinSamplesForCV {
		return PanelFinding{}, false
	}
	vals := make([]float64, len(rs))
	var sum float64
	for i, r := range rs {
		vals[i] = r.ratio
		sum += r.ratio
	}
	mean := sum / float64(len(vals))
	if mean == 0 {
		return PanelFinding{}, false
	}
	var ss float64
	for _, v := range vals {
		ss += (v - mean) * (v - mean)
	}
	cv := math.Sqrt(ss/float64(len(vals))) / mean
	if cv <= cfg.IntermittentCV {
		return PanelFinding{}, false
	}
	return PanelFinding{serial, FindingIntermittent, fmt.Sprintf("output is erratic relative to the fleet (variation %.2f over %d polls)", cv, len(vals))}, true
}

// hourRanges renders sorted hours as "10:00-12:00, 15:00-16:00" (end exclusive hour boundary).
func hourRanges(hours []int) string {
	var parts []string
	start, prev := hours[0], hours[0]
	flush := func() { parts = append(parts, fmt.Sprintf("%02d:00-%02d:00", start, prev+1)) }
	for _, h := range hours[1:] {
		if h != prev+1 {
			flush()
			start = h
		}
		prev = h
	}
	flush()
	return strings.Join(parts, ", ")
}

func groupByDay(rs []ratioSample, loc *time.Location) map[string][]float64 {
	days := map[string][]float64{}
	for _, r := range rs {
		d := r.ts.In(loc).Format("2006-01-02")
		days[d] = append(days[d], r.ratio)
	}
	return days
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func median(v []float64) float64 { return percentile(v, 0.5) }

// percentile returns the p-quantile (0..1) of v using linear interpolation.
func percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	pos := p * float64(len(s)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
}
