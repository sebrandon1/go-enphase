package lib

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"time"
)

// Tariff modes.
const (
	ModeFlat        = "flat"         // import at the listed rates; exports earn nothing
	ModeNetBilling  = "net_billing"  // exports are credited at the export rate
	ModeNetMetering = "net_metering" // exports offset imports at the retail rate within the month
)

// ErrIntervalDataRequired is returned when a tariff depends on the time of day
// but only whole-day usage is available.
var ErrIntervalDataRequired = errors.New("this tariff has time-of-day periods, which need interval (hourly or finer) data; daily totals are not enough")

// Tariff describes how electricity is priced. Rates are per kWh in any
// currency; amounts are not converted.
type Tariff struct {
	Name         string  `json:"name"`
	Timezone     string  `json:"timezone,omitempty"`
	Mode         string  `json:"mode"`
	FixedMonthly float64 `json:"fixed_monthly,omitempty"`
	// ImportRate and ExportRate apply when no period or tier overrides them.
	ImportRate float64  `json:"import_rate,omitempty"`
	ExportRate float64  `json:"export_rate,omitempty"`
	Periods    []Period `json:"periods,omitempty"`
	Tiers      []Tier   `json:"tiers,omitempty"`

	loc *time.Location
}

// Period is a rate that applies to a window of the week or year. The first
// matching period wins, so list specific periods before broad ones. Empty
// Days, Months and hours match everything. Hours are local, start inclusive,
// end exclusive, and may wrap midnight (for example 22 to 6).
type Period struct {
	Name       string   `json:"name,omitempty"`
	Days       []string `json:"days,omitempty"`   // mon..sun
	Months     []int    `json:"months,omitempty"` // 1..12
	StartHour  *int     `json:"start_hour,omitempty"`
	EndHour    *int     `json:"end_hour,omitempty"`
	ImportRate *float64 `json:"import_rate,omitempty"`
	ExportRate *float64 `json:"export_rate,omitempty"`

	weekdays map[time.Weekday]bool
}

// Tier prices the monthly import kWh up to UpToKWh; the last tier has no limit.
type Tier struct {
	UpToKWh    *float64 `json:"up_to_kwh,omitempty"`
	ImportRate float64  `json:"import_rate"`
}

var weekdayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// FlatTariff is the implicit tariff behind the --rate flag: one rate, no
// export credit and no fixed charge.
func FlatTariff(rate float64, loc *time.Location) *Tariff {
	if loc == nil {
		loc = time.Local
	}
	return &Tariff{Name: "flat rate", Mode: ModeFlat, ImportRate: rate, loc: loc}
}

// LoadTariffFile reads and validates a JSON tariff file.
func LoadTariffFile(path string) (*Tariff, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening tariff: %w", err)
	}
	defer f.Close()
	return ParseTariff(f)
}

// ParseTariff reads a JSON tariff. Unknown fields are errors so a typo such as
// "import_rte" cannot silently price everything at zero.
func ParseTariff(r io.Reader) (*Tariff, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var t Tariff
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("parsing tariff: %w", err)
	}
	if dec.More() {
		return nil, errors.New("parsing tariff: unexpected data after the tariff object")
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	return &t, nil
}

// Validate checks the tariff and prepares it for use. It reports every
// problem at once.
func (t *Tariff) Validate() error {
	var problems []string
	add := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }

	switch t.Mode {
	case ModeFlat, ModeNetBilling, ModeNetMetering:
	case "":
		add("mode is required (%s, %s or %s)", ModeFlat, ModeNetBilling, ModeNetMetering)
	default:
		add("unknown mode %q (want %s, %s or %s)", t.Mode, ModeFlat, ModeNetBilling, ModeNetMetering)
	}
	t.loc = time.Local
	if t.Timezone != "" {
		loc, err := time.LoadLocation(t.Timezone)
		if err != nil {
			add("unknown timezone %q", t.Timezone)
		} else {
			t.loc = loc
		}
	}
	if t.FixedMonthly < 0 || t.ImportRate < 0 || t.ExportRate < 0 {
		add("rates and charges must not be negative")
	}
	if len(t.Periods) > 0 && len(t.Tiers) > 0 {
		add("use either periods or tiers, not both")
	}
	for i := range t.Periods {
		problems = append(problems, t.Periods[i].validate(i+1)...)
	}
	problems = append(problems, t.validateTiers()...)
	if len(problems) > 0 {
		return errors.New("invalid tariff:\n  " + strings.Join(problems, "\n  "))
	}
	return nil
}

func (p *Period) validate(n int) []string {
	label := fmt.Sprintf("period %d", n)
	if p.Name != "" {
		label += " (" + p.Name + ")"
	}
	problems := p.validateDaysAndMonths(label)
	problems = append(problems, p.validateHours(label)...)
	for _, r := range []*float64{p.ImportRate, p.ExportRate} {
		if r != nil && *r < 0 {
			problems = append(problems, label+": rates must not be negative")
		}
	}
	return problems
}

func (p *Period) validateDaysAndMonths(label string) []string {
	var problems []string
	p.weekdays = nil
	for _, d := range p.Days {
		wd, ok := weekdayNames[strings.ToLower(d)]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: unknown day %q (want mon..sun)", label, d))
			continue
		}
		if p.weekdays == nil {
			p.weekdays = map[time.Weekday]bool{}
		}
		p.weekdays[wd] = true
	}
	for _, m := range p.Months {
		if m < 1 || m > 12 {
			problems = append(problems, fmt.Sprintf("%s: month %d is not 1-12", label, m))
		}
	}
	return problems
}

func (p *Period) validateHours(label string) []string {
	if (p.StartHour == nil) != (p.EndHour == nil) {
		return []string{label + ": start_hour and end_hour must be given together"}
	}
	if p.StartHour == nil {
		return nil
	}
	s, e := *p.StartHour, *p.EndHour
	if s < 0 || s > 23 || e < 1 || e > 24 || s == e {
		return []string{fmt.Sprintf("%s: hours %d-%d are invalid (start 0-23, end 1-24, not equal)", label, s, e)}
	}
	return nil
}

func (t *Tariff) validateTiers() []string {
	var problems []string
	prev := 0.0
	for i, tier := range t.Tiers {
		last := i == len(t.Tiers)-1
		switch {
		case tier.ImportRate < 0:
			problems = append(problems, fmt.Sprintf("tier %d: rate must not be negative", i+1))
		case tier.UpToKWh == nil && !last:
			problems = append(problems, fmt.Sprintf("tier %d: only the last tier may omit up_to_kwh", i+1))
		case tier.UpToKWh != nil && last:
			problems = append(problems, fmt.Sprintf("tier %d: the last tier must have no up_to_kwh limit", i+1))
		case tier.UpToKWh != nil && *tier.UpToKWh <= prev:
			problems = append(problems, fmt.Sprintf("tier %d: up_to_kwh must be above the previous tier (%.0f)", i+1, prev))
		}
		if tier.UpToKWh != nil {
			prev = *tier.UpToKWh
		}
	}
	return problems
}

// timeOfDay reports whether any period depends on the hour or weekday, which
// whole-day samples cannot be priced against.
func (t *Tariff) timeOfDay() bool {
	for _, p := range t.Periods {
		if p.StartHour != nil || len(p.weekdays) > 0 {
			return true
		}
	}
	return false
}

func (p *Period) matches(at time.Time) bool {
	if len(p.Months) > 0 {
		ok := false
		for _, m := range p.Months {
			if int(at.Month()) == m {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	if len(p.weekdays) > 0 && !p.weekdays[at.Weekday()] {
		return false
	}
	if p.StartHour == nil {
		return true
	}
	h, s, e := at.Hour(), *p.StartHour, *p.EndHour
	if s < e {
		return h >= s && h < e
	}
	return h >= s || h < e // wraps midnight
}

// rates returns the import and export rate in force at the given local time.
func (t *Tariff) rates(at time.Time) (imp, exp float64) {
	imp, exp = t.ImportRate, t.ExportRate
	for i := range t.Periods {
		p := &t.Periods[i]
		if !p.matches(at) {
			continue
		}
		if p.ImportRate != nil {
			imp = *p.ImportRate
		}
		if p.ExportRate != nil {
			exp = *p.ExportRate
		}
		break
	}
	return imp, exp
}

// tierCost prices kwh of monthly import through the tiers (or the flat rate).
func (t *Tariff) tierCost(kwh float64) float64 {
	if len(t.Tiers) == 0 {
		return kwh * t.ImportRate
	}
	var cost, floor float64
	for _, tier := range t.Tiers {
		if kwh <= floor {
			break
		}
		top := kwh
		if tier.UpToKWh != nil && *tier.UpToKWh < kwh {
			top = *tier.UpToKWh
		}
		cost += (top - floor) * tier.ImportRate
		floor = top
	}
	return cost
}

// UsageSample is energy over one interval. Daily marks a sample that spans a
// whole local day (Start is that day's midnight).
type UsageSample struct {
	Start          time.Time `json:"start"`
	Daily          bool      `json:"daily,omitempty"`
	ImportKWh      float64   `json:"import_kwh"`
	ExportKWh      float64   `json:"export_kwh"`
	ConsumptionKWh float64   `json:"consumption_kwh"`
	ProductionKWh  float64   `json:"production_kwh"`
}

// MonthBill is one calendar month of a bill.
type MonthBill struct {
	Month        string  `json:"month"`
	ImportKWh    float64 `json:"import_kwh"`
	ExportKWh    float64 `json:"export_kwh"`
	ImportCost   float64 `json:"import_cost"`
	ExportCredit float64 `json:"export_credit"`
	FixedCharge  float64 `json:"fixed_charge"`
	Total        float64 `json:"total"`
	WithoutSolar float64 `json:"without_solar"`
}

// Bill is the result of pricing usage under a tariff.
type Bill struct {
	Tariff         string      `json:"tariff"`
	Mode           string      `json:"mode"`
	Months         []MonthBill `json:"months"`
	ImportKWh      float64     `json:"import_kwh"`
	ExportKWh      float64     `json:"export_kwh"`
	ConsumptionKWh float64     `json:"consumption_kwh"`
	ProductionKWh  float64     `json:"production_kwh"`
	ImportCost     float64     `json:"import_cost"`
	ExportCredit   float64     `json:"export_credit"`
	FixedCharge    float64     `json:"fixed_charge"`
	Total          float64     `json:"total"`
	WithoutSolar   float64     `json:"without_solar"`
	Savings        float64     `json:"savings"`
	Assumptions    []string    `json:"assumptions"`
}

// ComputeBill prices samples under the tariff, month by month. Tiers and the
// fixed charge reset each calendar month in the tariff's timezone.
func ComputeBill(samples []UsageSample, t *Tariff) (*Bill, error) {
	if t == nil {
		return nil, errors.New("no tariff")
	}
	if t.loc == nil {
		if err := t.Validate(); err != nil {
			return nil, err
		}
	}
	if len(samples) == 0 {
		return nil, errors.New("no usage data to price")
	}
	if t.timeOfDay() {
		for _, s := range samples {
			if s.Daily {
				return nil, ErrIntervalDataRequired
			}
		}
	}
	byMonth := map[string][]UsageSample{}
	for _, s := range samples {
		key := s.Start.In(t.loc).Format("2006-01")
		byMonth[key] = append(byMonth[key], s)
	}
	months := make([]string, 0, len(byMonth))
	for m := range byMonth {
		months = append(months, m)
	}
	sort.Strings(months)

	b := &Bill{Tariff: t.Name, Mode: t.Mode, Assumptions: t.assumptions()}
	for _, m := range months {
		mb := t.priceMonth(m, byMonth[m])
		b.Months = append(b.Months, mb)
		b.ImportCost += mb.ImportCost
		b.ExportCredit += mb.ExportCredit
		b.FixedCharge += mb.FixedCharge
		b.Total += mb.Total
		b.WithoutSolar += mb.WithoutSolar
		b.ImportKWh += mb.ImportKWh
		b.ExportKWh += mb.ExportKWh
	}
	for _, s := range samples {
		b.ConsumptionKWh += s.ConsumptionKWh
		b.ProductionKWh += s.ProductionKWh
	}
	b.Savings = b.WithoutSolar - b.Total
	return b, nil
}

func (t *Tariff) priceMonth(month string, samples []UsageSample) MonthBill {
	mb := MonthBill{Month: month, FixedCharge: t.FixedMonthly}
	var gross, retailCredit, exportCredit, consCost, consKWh float64
	for _, s := range samples {
		at := s.Start.In(t.loc)
		imp, exp := t.rates(at)
		mb.ImportKWh += s.ImportKWh
		mb.ExportKWh += s.ExportKWh
		gross += s.ImportKWh * imp
		retailCredit += s.ExportKWh * imp
		exportCredit += s.ExportKWh * exp
		consCost += s.ConsumptionKWh * imp
		consKWh += s.ConsumptionKWh
	}
	if len(t.Tiers) > 0 {
		gross, consCost = t.tierCost(mb.ImportKWh), t.tierCost(consKWh)
	}

	mb.ImportCost = gross
	switch t.Mode {
	case ModeNetBilling:
		mb.ExportCredit = exportCredit
	case ModeNetMetering:
		mb.ExportCredit = t.netMeteringCredit(mb, gross, retailCredit)
	}
	mb.Total = mb.ImportCost - mb.ExportCredit + mb.FixedCharge
	mb.WithoutSolar = consCost + t.FixedMonthly
	return mb
}

// netMeteringCredit offsets imports with exports at the retail rate for the
// month; exports beyond the month's imports earn the export rate.
func (t *Tariff) netMeteringCredit(mb MonthBill, gross, retailCredit float64) float64 {
	surplusKWh := math.Max(0, mb.ExportKWh-mb.ImportKWh)
	if len(t.Tiers) > 0 {
		netImport := math.Max(0, mb.ImportKWh-mb.ExportKWh)
		return gross - t.tierCost(netImport) + surplusKWh*t.ExportRate
	}
	if retailCredit <= gross {
		return retailCredit
	}
	return gross + surplusKWh*t.ExportRate
}

func (t *Tariff) assumptions() []string {
	a := []string{"Fixed charges are applied in full to every calendar month that has data, including a partial month."}
	switch t.Mode {
	case ModeFlat:
		a = append(a, "Flat mode: exports earn no credit.")
	case ModeNetBilling:
		a = append(a, "Net billing: each exported kWh is credited at the export rate in force when it was exported.")
	case ModeNetMetering:
		a = append(a, "Net metering is settled monthly: exports offset imports at the retail rate, and any surplus earns the export rate. Real programs often settle annually, so surplus months may differ.")
	}
	if len(t.Tiers) > 0 {
		a = append(a, "Tiers apply to each month's total import kWh (to the net import under net metering).")
	}
	return a
}

// Metrics are the self-sufficiency figures for a set of samples.
type Metrics struct {
	// SelfConsumptionPct is the share of production used on site ((P-E)/P).
	SelfConsumptionPct float64 `json:"self_consumption_pct"`
	// SelfSufficiencyPct (grid independence) is the share of consumption not imported ((C-I)/C).
	SelfSufficiencyPct float64 `json:"self_sufficiency_pct"`
	// SolarOffsetPct is production as a share of consumption; it can exceed 100.
	SolarOffsetPct float64 `json:"solar_offset_pct"`
}

// ComputeMetrics derives the metrics from a bill's totals. A figure whose
// denominator is zero is reported as zero.
func (b *Bill) ComputeMetrics() Metrics {
	var m Metrics
	if b.ProductionKWh > 0 {
		m.SelfConsumptionPct = clampPct((b.ProductionKWh - b.ExportKWh) / b.ProductionKWh * 100)
	}
	if b.ConsumptionKWh > 0 {
		m.SelfSufficiencyPct = clampPct((b.ConsumptionKWh - b.ImportKWh) / b.ConsumptionKWh * 100)
		m.SolarOffsetPct = b.ProductionKWh / b.ConsumptionKWh * 100
	}
	return m
}

func clampPct(v float64) float64 { return math.Min(100, math.Max(0, v)) }

// PaybackProgressPct is savings as a share of the system cost; zero when the
// cost is not positive.
func PaybackProgressPct(savings, systemCost float64) float64 {
	if systemCost <= 0 {
		return 0
	}
	return savings / systemCost * 100
}

// UsageFromDaily builds whole-day samples for days in loc. When import or
// export series are missing (no consumption meter), they are estimated by
// netting each day's production against consumption, and estimated is true.
// Daily netting understates both flows, because real usage and production do
// not line up hour by hour.
func UsageFromDaily(rows []DailyRow, imp *EnergyImportLifetime, exp *EnergyExportLifetime, loc *time.Location) (samples []UsageSample, estimated bool) {
	if loc == nil {
		loc = time.Local
	}
	haveGrid := imp != nil && exp != nil
	for _, r := range rows {
		day, err := time.ParseInLocation("2006-01-02", r.Date, loc)
		if err != nil {
			continue
		}
		s := UsageSample{Start: day, Daily: true, ConsumptionKWh: r.ConsumptionKWh, ProductionKWh: r.ProductionKWh}
		if haveGrid {
			s.ImportKWh = float64(lookupWh(imp.Import, mustDate(imp.StartDate), day)) / 1000
			s.ExportKWh = float64(lookupWh(exp.Export, mustDate(exp.StartDate), day)) / 1000
		} else {
			s.ImportKWh = math.Max(0, r.ConsumptionKWh-r.ProductionKWh)
			s.ExportKWh = math.Max(0, r.ProductionKWh-r.ConsumptionKWh)
		}
		samples = append(samples, s)
	}
	return samples, !haveGrid
}

// mustDate parses a YYYY-MM-DD series start in UTC; the zero time makes
// lookupWh miss rather than panic on a bad value.
func mustDate(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

// FormatBill renders a bill as text.
func FormatBill(b *Bill, systemCost float64, estimated bool) string {
	var out bytes.Buffer
	fmt.Fprintf(&out, "Bill estimate: %s (%s)\n\n", b.Tariff, b.Mode)
	fmt.Fprintf(&out, "%-9s %9s %9s %10s %10s %8s %10s %12s\n", "MONTH", "IMPORT", "EXPORT", "IMPORT $", "CREDIT $", "FIXED $", "TOTAL $", "NO SOLAR $")
	for _, m := range b.Months {
		fmt.Fprintf(&out, "%-9s %8.1f %9.1f %10.2f %10.2f %8.2f %10.2f %12.2f\n", m.Month, m.ImportKWh, m.ExportKWh, m.ImportCost, m.ExportCredit, m.FixedCharge, m.Total, m.WithoutSolar)
	}
	fmt.Fprintf(&out, "\nBill with solar:      %10.2f\nBill without solar:   %10.2f\nSavings:              %10.2f\n", b.Total, b.WithoutSolar, b.Savings)
	m := b.ComputeMetrics()
	fmt.Fprintf(&out, "\nSelf-consumption:     %9.0f%%  (of production used on site)\nSelf-sufficiency:     %9.0f%%  (of consumption not imported)\nSolar offset:         %9.0f%%  (production / consumption)\n", m.SelfConsumptionPct, m.SelfSufficiencyPct, m.SolarOffsetPct)
	if systemCost > 0 {
		fmt.Fprintf(&out, "\nPayback progress:     %9.1f%%  (%.2f saved of %.2f system cost)\n", PaybackProgressPct(b.Savings, systemCost), b.Savings, systemCost)
	}
	out.WriteString("\nAssumptions:\n")
	if estimated {
		out.WriteString("  - Import and export were estimated by netting each day's production against consumption (no grid-flow data), which understates both.\n")
	}
	for _, a := range b.Assumptions {
		fmt.Fprintf(&out, "  - %s\n", a)
	}
	return out.String()
}
