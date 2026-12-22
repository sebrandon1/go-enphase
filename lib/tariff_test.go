package lib

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func mustTariff(t *testing.T, js string) *Tariff {
	t.Helper()
	tf, err := ParseTariff(strings.NewReader(js))
	if err != nil {
		t.Fatal(err)
	}
	return tf
}

// threeDays: three June days, each 20 kWh used, 30 produced, 5 imported, 15 exported.
func threeDays() []UsageSample {
	var s []UsageSample
	for d := 1; d <= 3; d++ {
		s = append(s, UsageSample{Start: time.Date(2026, 6, d, 0, 0, 0, 0, time.UTC), Daily: true,
			ImportKWh: 5, ExportKWh: 15, ConsumptionKWh: 20, ProductionKWh: 30})
	}
	return s
}

func TestFlatBill(t *testing.T) {
	// Hand-computed: import 15 kWh x 0.20 = 3.00; no export credit; fixed 10 -> 13.00.
	// Without solar: 60 kWh x 0.20 = 12.00 + 10 = 22.00; savings 9.00.
	b, err := ComputeBill(threeDays(), mustTariff(t, `{"name":"flat","timezone":"UTC","mode":"flat","fixed_monthly":10,"import_rate":0.20,"export_rate":0.05}`))
	if err != nil {
		t.Fatal(err)
	}
	near(t, "import", b.ImportCost, 3)
	near(t, "credit", b.ExportCredit, 0) // flat mode ignores export_rate
	near(t, "total", b.Total, 13)
	near(t, "without", b.WithoutSolar, 22)
	near(t, "savings", b.Savings, 9)
	if len(b.Months) != 1 || b.Months[0].Month != "2026-06" {
		t.Errorf("months = %+v", b.Months)
	}
}

func TestNetBillingBill(t *testing.T) {
	// Import 3.00; export 45 kWh x 0.05 = 2.25; fixed 10 -> 10.75; savings 22 - 10.75 = 11.25.
	b, _ := ComputeBill(threeDays(), mustTariff(t, `{"name":"nb","timezone":"UTC","mode":"net_billing","fixed_monthly":10,"import_rate":0.20,"export_rate":0.05}`))
	near(t, "credit", b.ExportCredit, 2.25)
	near(t, "total", b.Total, 10.75)
	near(t, "savings", b.Savings, 11.25)
}

func TestNetMeteringSurplusMonth(t *testing.T) {
	// Exports (45 kWh) exceed imports (15 kWh). Retail credit 9.00 > import cost 3.00, so
	// the credit is 3.00 + surplus 30 kWh x 0.04 = 4.20; total 3.00 - 4.20 + 10 = 8.80.
	b, _ := ComputeBill(threeDays(), mustTariff(t, `{"name":"nem","timezone":"UTC","mode":"net_metering","fixed_monthly":10,"import_rate":0.20,"export_rate":0.04}`))
	near(t, "credit", b.ExportCredit, 4.2)
	near(t, "total", b.Total, 8.8)
}

func TestNetMeteringDeficitMonth(t *testing.T) {
	// Imports 20 kWh, exports 5 kWh: gross 4.00, retail credit 1.00 (<= gross) -> total 3.00.
	s := []UsageSample{{Start: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Daily: true, ImportKWh: 20, ExportKWh: 5, ConsumptionKWh: 30, ProductionKWh: 15}}
	b, _ := ComputeBill(s, mustTariff(t, `{"name":"nem","timezone":"UTC","mode":"net_metering","import_rate":0.20,"export_rate":0.04}`))
	near(t, "credit", b.ExportCredit, 1)
	near(t, "total", b.Total, 3)
	near(t, "without", b.WithoutSolar, 6) // 30 kWh x 0.20
}

func TestTieredBills(t *testing.T) {
	tiers := `"tiers":[{"up_to_kwh":10,"import_rate":0.10},{"import_rate":0.30}]`
	s := []UsageSample{{Start: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Daily: true, ImportKWh: 25, ExportKWh: 10, ConsumptionKWh: 40, ProductionKWh: 25}}

	// Flat tiers: 10 x 0.10 + 15 x 0.30 = 5.50; no export credit. Without solar: 10 x 0.1 + 30 x 0.3 = 10.00.
	b, _ := ComputeBill(s, mustTariff(t, `{"name":"t","timezone":"UTC","mode":"flat",`+tiers+`}`))
	near(t, "flat total", b.Total, 5.5)
	near(t, "flat without", b.WithoutSolar, 10)

	// Net metering with tiers prices only the net import (15 kWh): 10 x 0.1 + 5 x 0.3 = 2.50.
	b, _ = ComputeBill(s, mustTariff(t, `{"name":"t","timezone":"UTC","mode":"net_metering",`+tiers+`}`))
	near(t, "nem total", b.Total, 2.5)
	near(t, "nem credit", b.ExportCredit, 3)
}

func TestTierBoundaries(t *testing.T) {
	tf := mustTariff(t, `{"mode":"flat","tiers":[{"up_to_kwh":10,"import_rate":1},{"up_to_kwh":20,"import_rate":2},{"import_rate":3}]}`)
	for kwh, want := range map[float64]float64{0: 0, 5: 5, 10: 10, 10.5: 11, 20: 30, 25: 45} {
		near(t, "tierCost", tf.tierCost(kwh), want)
	}
}

func hourly(loc *time.Location, hour int, imp, exp float64) UsageSample {
	return UsageSample{Start: time.Date(2026, 6, 1, hour, 0, 0, 0, loc), ImportKWh: imp, ExportKWh: exp, ConsumptionKWh: imp}
}

const touTariff = `{"name":"tou","timezone":"America/Chicago","mode":"net_billing","import_rate":0.15,"export_rate":0.05,
  "periods":[{"name":"peak","start_hour":16,"end_hour":21,"import_rate":0.40,"export_rate":0.10}]}`

func TestTimeOfUseBillAndPeriodEdges(t *testing.T) {
	loc, _ := time.LoadLocation("America/Chicago")
	s := []UsageSample{
		hourly(loc, 15, 2, 0), // 15:00 off-peak: 2 x 0.15 = 0.30
		hourly(loc, 16, 2, 0), // 16:00 peak (start inclusive): 2 x 0.40 = 0.80
		hourly(loc, 20, 1, 0), // 20:00 peak: 0.40
		hourly(loc, 21, 1, 0), // 21:00 off-peak (end exclusive): 0.15
		hourly(loc, 17, 0, 3), // export at peak: 3 x 0.10 = 0.30
		hourly(loc, 12, 0, 4), // export off-peak: 4 x 0.05 = 0.20
	}
	b, err := ComputeBill(s, mustTariff(t, touTariff))
	if err != nil {
		t.Fatal(err)
	}
	near(t, "import", b.ImportCost, 1.65)
	near(t, "credit", b.ExportCredit, 0.5)
	near(t, "total", b.Total, 1.15)
}

func TestTimeOfUseNeedsIntervalData(t *testing.T) {
	_, err := ComputeBill(threeDays(), mustTariff(t, touTariff))
	if !errors.Is(err, ErrIntervalDataRequired) {
		t.Errorf("err = %v", err)
	}
}

func TestDSTUsesLocalTime(t *testing.T) {
	tf := mustTariff(t, touTariff)
	// 21:00Z is 16:00 CDT on 8 March (after spring forward, peak) but 15:00 CST on 7 March (off-peak).
	after := UsageSample{Start: time.Date(2026, 3, 8, 21, 0, 0, 0, time.UTC), ImportKWh: 1}
	before := UsageSample{Start: time.Date(2026, 3, 7, 21, 0, 0, 0, time.UTC), ImportKWh: 1}
	if imp, _ := tf.rates(after.Start.In(tf.loc)); imp != 0.40 {
		t.Errorf("after DST import rate = %v, want peak", imp)
	}
	if imp, _ := tf.rates(before.Start.In(tf.loc)); imp != 0.15 {
		t.Errorf("before DST import rate = %v, want off-peak", imp)
	}
}

func TestPeriodWrapWeekdaysAndSeasons(t *testing.T) {
	tf := mustTariff(t, `{"mode":"flat","timezone":"UTC","import_rate":0.20,"periods":[
		{"name":"night","start_hour":22,"end_hour":6,"import_rate":0.05},
		{"name":"weekend","days":["sat","sun"],"import_rate":0.10},
		{"name":"summer","months":[7,8],"import_rate":0.30}]}`)
	at := func(m time.Month, d, h int) float64 {
		imp, _ := tf.rates(time.Date(2026, m, d, h, 0, 0, 0, time.UTC))
		return imp
	}
	// 2026-06-01 is a Monday; 06-06 a Saturday.
	cases := []struct {
		name string
		got  float64
		want float64
	}{
		{"22:00 night starts", at(6, 1, 22), 0.05},
		{"05:00 still night", at(6, 1, 5), 0.05},
		{"06:00 night over", at(6, 1, 6), 0.20},
		{"23:59 hour", at(6, 1, 23), 0.05},
		{"saturday noon", at(6, 6, 12), 0.10},
		{"saturday night: first match wins", at(6, 6, 23), 0.05},
		{"july weekday", at(7, 1, 12), 0.30},
		{"july saturday: weekend listed first", at(7, 4, 12), 0.10},
	}
	for _, c := range cases {
		near(t, c.name, c.got, c.want)
	}
}

func TestSeasonalOnlyPeriodsWorkWithDailyData(t *testing.T) {
	tf := mustTariff(t, `{"mode":"flat","timezone":"UTC","import_rate":0.10,"periods":[{"months":[6],"import_rate":0.30}]}`)
	s := []UsageSample{
		{Start: time.Date(2026, 5, 31, 0, 0, 0, 0, time.UTC), Daily: true, ImportKWh: 10, ConsumptionKWh: 10},
		{Start: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Daily: true, ImportKWh: 10, ConsumptionKWh: 10},
	}
	b, err := ComputeBill(s, tf)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "total", b.Total, 4) // May 10 x 0.10 + June 10 x 0.30
	if len(b.Months) != 2 {
		t.Errorf("months = %+v", b.Months)
	}
}

func TestMonthBoundaryUsesTariffTimezone(t *testing.T) {
	tf := mustTariff(t, `{"mode":"flat","timezone":"America/Chicago","fixed_monthly":5,"import_rate":0.10}`)
	// 04:30Z on 1 June is 23:30 CDT on 31 May, so it belongs to May.
	s := []UsageSample{
		{Start: time.Date(2026, 6, 1, 4, 30, 0, 0, time.UTC), ImportKWh: 1, ConsumptionKWh: 1},
		{Start: time.Date(2026, 6, 1, 5, 30, 0, 0, time.UTC), ImportKWh: 1, ConsumptionKWh: 1},
	}
	b, _ := ComputeBill(s, tf)
	if len(b.Months) != 2 || b.Months[0].Month != "2026-05" || b.Months[1].Month != "2026-06" {
		t.Fatalf("months = %+v", b.Months)
	}
	near(t, "fixed charged per month", b.FixedCharge, 10)
}

func TestComputeBillErrors(t *testing.T) {
	if _, err := ComputeBill(nil, FlatTariff(0.1, time.UTC)); err == nil || !strings.Contains(err.Error(), "no usage") {
		t.Errorf("empty: %v", err)
	}
	if _, err := ComputeBill(threeDays(), nil); err == nil {
		t.Error("nil tariff should error")
	}
	// A tariff built without Validate is validated on first use.
	if _, err := ComputeBill(threeDays(), &Tariff{Mode: "weird"}); err == nil || !strings.Contains(err.Error(), "unknown mode") {
		t.Errorf("unvalidated: %v", err)
	}
	if b, err := ComputeBill(threeDays(), &Tariff{Name: "x", Mode: ModeFlat, ImportRate: 0.1, Timezone: "UTC"}); err != nil || b.Total <= 0 {
		t.Errorf("literal tariff: %v %+v", err, b)
	}
}

func TestParseTariffValidation(t *testing.T) {
	tests := []struct{ name, js, want string }{
		{"unknown field", `{"mode":"flat","import_rte":0.1}`, "unknown field"},
		{"not json", `rate: 1`, "parsing tariff"},
		{"trailing data", `{"mode":"flat"} {}`, "unexpected data"},
		{"missing mode", `{}`, "mode is required"},
		{"bad mode", `{"mode":"fancy"}`, `unknown mode "fancy"`},
		{"bad timezone", `{"mode":"flat","timezone":"Mars/Base"}`, "unknown timezone"},
		{"negative rate", `{"mode":"flat","import_rate":-1}`, "must not be negative"},
		{"periods and tiers", `{"mode":"flat","periods":[{}],"tiers":[{"import_rate":1}]}`, "either periods or tiers"},
		{"bad day", `{"mode":"flat","periods":[{"days":["funday"]}]}`, "unknown day"},
		{"bad month", `{"mode":"flat","periods":[{"months":[13]}]}`, "not 1-12"},
		{"half hours", `{"mode":"flat","periods":[{"start_hour":8}]}`, "given together"},
		{"equal hours", `{"mode":"flat","periods":[{"start_hour":8,"end_hour":8}]}`, "invalid"},
		{"hour range", `{"mode":"flat","periods":[{"start_hour":-1,"end_hour":5}]}`, "invalid"},
		{"negative period rate", `{"mode":"flat","periods":[{"import_rate":-0.1}]}`, "must not be negative"},
		{"open tier not last", `{"mode":"flat","tiers":[{"import_rate":1},{"import_rate":2}]}`, "only the last tier"},
		{"last tier limited", `{"mode":"flat","tiers":[{"up_to_kwh":5,"import_rate":1}]}`, "no up_to_kwh"},
		{"tiers not ascending", `{"mode":"flat","tiers":[{"up_to_kwh":10,"import_rate":1},{"up_to_kwh":5,"import_rate":1},{"import_rate":2}]}`, "above the previous"},
		{"negative tier rate", `{"mode":"flat","tiers":[{"up_to_kwh":5,"import_rate":-1},{"import_rate":2}]}`, "tier 1"},
	}
	for _, tt := range tests {
		if _, err := ParseTariff(strings.NewReader(tt.js)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
	// Every problem is reported at once.
	_, err := ParseTariff(strings.NewReader(`{"mode":"x","timezone":"Mars/Base","import_rate":-1}`))
	if err == nil || strings.Count(err.Error(), "\n") < 3 {
		t.Errorf("want all problems listed: %v", err)
	}
}

func TestLoadTariffFile(t *testing.T) {
	if _, err := LoadTariffFile("/nonexistent/tariff.json"); err == nil || !strings.Contains(err.Error(), "opening tariff") {
		t.Errorf("err = %v", err)
	}
}

func TestMetricsAndPayback(t *testing.T) {
	b, _ := ComputeBill(threeDays(), FlatTariff(0.2, time.UTC))
	m := b.ComputeMetrics()
	near(t, "self-consumption", m.SelfConsumptionPct, (90.0-45)/90*100) // 50%
	near(t, "self-sufficiency", m.SelfSufficiencyPct, (60.0-15)/60*100) // 75%
	near(t, "offset", m.SolarOffsetPct, 150)
	if z := (&Bill{}).ComputeMetrics(); z != (Metrics{}) {
		t.Errorf("zero bill metrics = %+v", z)
	}
	// Exports above production (bad data) clamp rather than going negative.
	if v := (&Bill{ProductionKWh: 10, ExportKWh: 20}).ComputeMetrics().SelfConsumptionPct; v != 0 {
		t.Errorf("clamp = %v", v)
	}
	near(t, "payback", PaybackProgressPct(1500, 15000), 10)
	near(t, "payback zero cost", PaybackProgressPct(100, 0), 0)
}

func TestUsageFromDaily(t *testing.T) {
	rows := []DailyRow{
		{Date: "2026-06-01", ProductionKWh: 30, ConsumptionKWh: 20},
		{Date: "2026-06-02", ProductionKWh: 10, ConsumptionKWh: 25},
		{Date: "bad"},
	}
	// Without grid data: estimated by daily netting.
	s, est := UsageFromDaily(rows, nil, nil, time.UTC)
	if !est || len(s) != 2 || s[0].ExportKWh != 10 || s[0].ImportKWh != 0 || s[1].ImportKWh != 15 || s[1].ExportKWh != 0 || !s[0].Daily {
		t.Errorf("estimated = %v %+v", est, s)
	}
	// With grid data: real values, aligned by date (the series starts a day early).
	imp := &EnergyImportLifetime{StartDate: "2026-05-31", Import: []int{0, 4000, 7000}}
	exp := &EnergyExportLifetime{StartDate: "2026-05-31", Export: []int{0, 12000, 1000}}
	s, est = UsageFromDaily(rows, imp, exp, time.UTC)
	if est || s[0].ImportKWh != 4 || s[0].ExportKWh != 12 || s[1].ImportKWh != 7 || s[1].ExportKWh != 1 {
		t.Errorf("real = %v %+v", est, s)
	}
	// A date outside the series reads as zero, and a bad series start does not panic.
	if s, _ := UsageFromDaily(rows, &EnergyImportLifetime{StartDate: "garbage", Import: []int{5}}, &EnergyExportLifetime{StartDate: "garbage"}, nil); len(s) != 2 {
		t.Errorf("bad start: %+v", s)
	}
}

func TestFormatBill(t *testing.T) {
	b, _ := ComputeBill(threeDays(), mustTariff(t, `{"name":"My plan","timezone":"UTC","mode":"net_billing","fixed_monthly":10,"import_rate":0.20,"export_rate":0.05}`))
	out := FormatBill(b, 15000, true)
	for _, want := range []string{"My plan (net_billing)", "2026-06", "Savings:", "11.25", "Payback progress", "0.1%", "estimated", "Net billing", "Fixed charges"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(FormatBill(b, 0, false), "Payback") || strings.Contains(FormatBill(b, 0, false), "estimated") {
		t.Error("payback and the estimate note should be omitted when not applicable")
	}
}
