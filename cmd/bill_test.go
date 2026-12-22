package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib/mockcloud"
)

func useBillEnv(t *testing.T) {
	t.Helper()
	origSys, origFmt, origRate, origFrom := systemID, outputFormat, ratePerKWh, fromStore
	origTariff, origCost, origCmp := billTariff, billSystemCost, compareTariffs
	useMockCloud(t)
	systemID = mockcloud.SystemID
	billTariff, billSystemCost, compareTariffs, ratePerKWh, fromStore = "", 0, nil, 0, false
	t.Cleanup(func() {
		systemID, outputFormat, ratePerKWh, fromStore = origSys, origFmt, origRate, origFrom
		billTariff, billSystemCost, compareTariffs = origTariff, origCost, origCmp
	})
}

func writeTariff(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Mock fixture totals for 2023-11: consumption 65.1 kWh, import 33.3 kWh, export 5.1 kWh.

func TestBillWithFlatRate(t *testing.T) {
	useBillEnv(t)
	ratePerKWh = 0.20
	out, err := runCmd(t, reportBillCmd, "2023-11")
	if err != nil {
		t.Fatal(err)
	}
	// Import 33.3 x 0.20 = 6.66; without solar 65.1 x 0.20 = 13.02; savings 6.36.
	for _, want := range []string{"flat rate (flat)", "2023-11", "6.66", "13.02", "6.36"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "estimated by netting") {
		t.Error("real import/export data was available; nothing should be estimated")
	}
}

func TestBillWithTariffFileAndPayback(t *testing.T) {
	useBillEnv(t)
	billTariff = writeTariff(t, "t.json", `{"name":"Plan A","timezone":"UTC","mode":"net_billing","fixed_monthly":5,"import_rate":0.20,"export_rate":0.10}`)
	billSystemCost = 10000
	out, err := runCmd(t, reportBillCmd, "2023-11")
	if err != nil {
		t.Fatal(err)
	}
	// 6.66 - 5.1 x 0.10 (0.51) + 5 = 11.15; without 13.02 + 5 = 18.02; savings 6.87.
	for _, want := range []string{"Plan A (net_billing)", "11.15", "18.02", "6.87", "Payback progress", "0.1%"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	outputFormat = outputJSON
	out, err = runCmd(t, reportBillCmd, "2023-11")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"estimated_grid_flows": false`, `"payback_progress_pct"`, `"self_sufficiency_pct"`, `"month": "2023-11"`} {
		if !strings.Contains(out, want) {
			t.Errorf("json missing %q:\n%s", want, out)
		}
	}
}

func TestBillEstimatesWhenGridDataIsUnavailable(t *testing.T) {
	useBillEnv(t)
	body := func(f string) string {
		b, err := os.ReadFile(filepath.Join("..", "lib", "mockcloud", "testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Production and consumption exist; the import and export endpoints 404 (no consumption meter).
	useCloud(t, routes{
		"/api/v4/systems/" + testSystemID + "/energy_lifetime":      body("energy_lifetime.json"),
		"/api/v4/systems/" + testSystemID + "/consumption_lifetime": body("consumption_lifetime.json"),
	}, 200)
	ratePerKWh = 0.20
	out, err := runCmd(t, reportBillCmd, "2023-11")
	if err != nil || !strings.Contains(out, "estimated by netting") {
		t.Errorf("out=%q err=%v", out, err)
	}
}

func TestBillFromStoreEstimates(t *testing.T) {
	useBillEnv(t)
	useStore(t)
	if _, err := runCmd(t, syncCmd); err != nil {
		t.Fatal(err)
	}
	fromStore = true
	ratePerKWh = 0.20
	out, err := runCmd(t, reportBillCmd, "2023-11")
	if err != nil || !strings.Contains(out, "estimated by netting") || !strings.Contains(out, "2023-11") {
		t.Errorf("out=%q err=%v", out, err)
	}
}

func TestBillErrors(t *testing.T) {
	tests := []struct {
		name string
		set  func(t *testing.T)
		args []string
		want string
	}{
		{"no tariff or rate", func(*testing.T) {}, []string{"2023-11"}, "--tariff FILE or --rate"},
		{"bad month", func(*testing.T) { ratePerKWh = 0.2 }, []string{"11-2023"}, "expected YYYY-MM"},
		{"future month", func(*testing.T) { ratePerKWh = 0.2 }, []string{"2999-01"}, "no complete days"},
		{"missing tariff file", func(*testing.T) { billTariff = "/nonexistent.json" }, []string{"2023-11"}, "opening tariff"},
		{"invalid tariff", func(t *testing.T) { billTariff = writeTariff(t, "x.json", `{"mode":"nope"}`) }, []string{"2023-11"}, "unknown mode"},
		{"time of use on daily data", func(t *testing.T) {
			billTariff = writeTariff(t, "tou.json", `{"mode":"flat","timezone":"UTC","import_rate":0.1,"periods":[{"start_hour":16,"end_hour":21,"import_rate":0.4}]}`)
		}, []string{"2023-11"}, "interval"},
	}
	for _, tt := range tests {
		useBillEnv(t)
		tt.set(t)
		if _, err := runCmd(t, reportBillCmd, tt.args...); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
}

func TestBillNeedsConsumption(t *testing.T) {
	useBillEnv(t)
	useCloud(t, routes{}, 200)
	ratePerKWh = 0.2
	if _, err := runCmd(t, reportBillCmd, "2023-11"); err == nil || !strings.Contains(err.Error(), "fetching production") {
		t.Errorf("err = %v", err)
	}
}

func TestCompareTariffs(t *testing.T) {
	useBillEnv(t)
	flat := writeTariff(t, "a.json", `{"name":"Flat","timezone":"UTC","mode":"flat","import_rate":0.20}`)
	nb := writeTariff(t, "b.json", `{"name":"Net billing","timezone":"UTC","mode":"net_billing","import_rate":0.20,"export_rate":0.10}`)
	compareTariffs = []string{flat, nb}
	out, err := runCmd(t, reportCompareTariffsCmd, "2023-11")
	if err != nil {
		t.Fatal(err)
	}
	// Flat total 6.66; net billing 6.66 - 0.51 = 6.15, which is the lower bill.
	for _, want := range []string{"Flat", "Net billing", "6.66", "6.15", "Lowest bill with solar: Net billing"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	outputFormat = outputJSON
	out, err = runCmd(t, reportCompareTariffsCmd, "2023-11")
	if err != nil || !strings.Contains(out, `"bills"`) {
		t.Errorf("json: %q %v", out, err)
	}
}

func TestCompareTariffsErrors(t *testing.T) {
	useBillEnv(t)
	if _, err := runCmd(t, reportCompareTariffsCmd, "2023-11"); err == nil || !strings.Contains(err.Error(), "at least twice") {
		t.Errorf("none: %v", err)
	}
	ok := writeTariff(t, "a.json", `{"mode":"flat","timezone":"UTC","import_rate":0.2}`)
	compareTariffs = []string{ok, "/nonexistent.json"}
	if _, err := runCmd(t, reportCompareTariffsCmd, "2023-11"); err == nil || !strings.Contains(err.Error(), "opening tariff") {
		t.Errorf("missing file: %v", err)
	}
	tou := writeTariff(t, "t.json", `{"mode":"flat","timezone":"UTC","import_rate":0.1,"periods":[{"start_hour":1,"end_hour":2,"import_rate":0.4}]}`)
	compareTariffs = []string{ok, tou}
	if _, err := runCmd(t, reportCompareTariffsCmd, "2023-11"); err == nil || !strings.Contains(err.Error(), "t.json") {
		t.Errorf("tou error should name the file: %v", err)
	}
	compareTariffs = []string{ok, ok}
	if _, err := runCmd(t, reportCompareTariffsCmd, "bad"); err == nil {
		t.Error("bad month should fail")
	}
}

func TestExistingRateReportsAreUnchanged(t *testing.T) {
	// --rate on the existing commands still goes through resolveRate, not the tariff engine.
	useBillEnv(t)
	ratePerKWh = 0.15
	out, err := runCmd(t, reportMonthCmd, "2023-11")
	if err != nil || !strings.Contains(out, "$") {
		t.Errorf("out=%q err=%v", out, err)
	}
}
