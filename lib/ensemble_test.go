package lib

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

func envoyFor(t *testing.T, fw mockenvoy.Firmware) *Client {
	t.Helper()
	srv := mockenvoy.NewServer(mockenvoy.WithFirmware(fw))
	t.Cleanup(srv.Close)
	return &Client{EnvoyIP: srv.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: srv.HTTPClient()}
}

func TestEnsembleEndpointsOnBatterySystem(t *testing.T) {
	c := envoyFor(t, mockenvoy.Metered)

	inv, err := c.GetEnsembleInventory()
	if err != nil || len(inv) != 2 || inv[0].Type != "ENCHARGE" || len(inv[0].Devices) != 2 {
		t.Fatalf("inventory = %+v %v", inv, err)
	}
	d := inv[0].Devices[0]
	if d.PercentFull == nil || *d.PercentFull != 59 || d.Operating == nil || !*d.Operating {
		t.Errorf("device = %+v", d)
	}
	if inv[1].Devices[0].PercentFull != nil {
		t.Error("a relay has no charge level; the pointer must stay nil")
	}

	power, err := c.GetEnsemblePower()
	if err != nil || len(power.Devices) != 2 || *power.Devices[0].RealPowerMW != -450000 {
		t.Errorf("power = %+v %v", power, err)
	}
	sec, err := c.GetEnsembleSecCtrl()
	if err != nil || *sec.AggSOC != 60 || *sec.ConfiguredBackup != 20 || sec.Shutdown {
		t.Errorf("secctrl = %+v %v", sec, err)
	}
	relay, err := c.GetEnsembleRelay()
	if err != nil || relay.MainsOperState != "closed" || relay.GridMode != "multimode-ongrid" {
		t.Errorf("relay = %+v %v", relay, err)
	}
	live, err := c.GetLiveDataStatus()
	if err != nil || live.Meters.PV.AggPMW != 3200000 || *live.Meters.SOC != 60 || *live.Meters.MainRelayState != 1 {
		t.Errorf("live = %+v %v", live, err)
	}
	st, err := c.GetStorageSettings()
	if err != nil || st.Mode != "self-consumption" || st.ReservedSOC != 20 || !st.ChargeFromGrid {
		t.Errorf("settings = %+v %v", st, err)
	}
	if got := DeriveGridStatus(relay, live); got.State != GridTied {
		t.Errorf("grid = %+v", got)
	}
}

func TestEnsembleOnBatterylessSystem(t *testing.T) {
	c := envoyFor(t, mockenvoy.NonMetered)
	inv, err := c.GetEnsembleInventory()
	if err != nil || len(inv) != 0 {
		t.Errorf("empty inventory should decode cleanly: %+v %v", inv, err)
	}
	power, err := c.GetEnsemblePower()
	if err != nil || len(power.Devices) != 0 {
		t.Errorf("power = %+v %v", power, err)
	}
	// Endpoints a battery-less gateway does not serve are a clean "unsupported".
	if _, err := c.GetEnsembleSecCtrl(); !errors.Is(err, ErrUnsupportedFirmware) {
		t.Errorf("secctrl err = %v", err)
	}
	if _, err := c.GetEnsembleRelay(); !errors.Is(err, ErrUnsupportedFirmware) {
		t.Errorf("relay err = %v", err)
	}
}

func TestEnsembleUnsupportedFirmwareIsCleanError(t *testing.T) {
	c := envoyFor(t, mockenvoy.NoMeters)
	ctx := context.Background()
	checks := map[string]error{}
	_, checks["inventory"] = c.GetEnsembleInventoryCtx(ctx)
	_, checks["power"] = c.GetEnsemblePowerCtx(ctx)
	_, checks["secctrl"] = c.GetEnsembleSecCtrlCtx(ctx)
	_, checks["relay"] = c.GetEnsembleRelayCtx(ctx)
	_, checks["live"] = c.GetLiveDataStatusCtx(ctx)
	_, checks["tariff"] = c.GetStorageSettingsCtx(ctx)
	for name, err := range checks {
		if !errors.Is(err, ErrUnsupportedFirmware) || strings.Contains(err.Error(), "404") {
			t.Errorf("%s: %v (want a clean ErrUnsupportedFirmware, no raw HTTP error)", name, err)
		}
	}
}

func TestEnsembleRequiresEnvoyIP(t *testing.T) {
	c := &Client{}
	if _, err := c.GetEnsembleInventory(); err == nil || errors.Is(err, ErrUnsupportedFirmware) {
		t.Errorf("err = %v", err)
	}
}

func TestEnsemblePowerAcceptsBothKeySpellings(t *testing.T) {
	for _, body := range []string{`{"devices:":[{"serial_num":"A","real_power_mw":5}]}`, `{"devices":[{"serial_num":"A","real_power_mw":5}]}`} {
		var p EnsemblePower
		if err := json.Unmarshal([]byte(body), &p); err != nil || len(p.Devices) != 1 || *p.Devices[0].RealPowerMW != 5 {
			t.Errorf("%s: %+v %v", body, p, err)
		}
	}
	var p EnsemblePower
	if err := json.Unmarshal([]byte(`{}`), &p); err != nil || p.Devices != nil {
		t.Errorf("missing key: %+v %v", p, err)
	}
	if err := json.Unmarshal([]byte(`[1]`), &p); err == nil {
		t.Error("a non-object must fail")
	}
	if err := json.Unmarshal([]byte(`{"devices":"x"}`), &p); err == nil {
		t.Error("a wrong-typed devices value must fail")
	}
}

func TestDeriveGridStatus(t *testing.T) {
	one, zero := 1, 0
	live := func(v *int) *LiveDataStatus { return &LiveDataStatus{Meters: LiveDataMeters{MainRelayState: v}} }
	tests := []struct {
		name  string
		relay *EnsembleRelay
		live  *LiveDataStatus
		want  string
		from  string
	}{
		{"relay closed", &EnsembleRelay{MainsOperState: "closed"}, nil, GridTied, pathEnsembleRelay},
		{"relay open", &EnsembleRelay{MainsOperState: "open"}, live(&one), Islanded, pathEnsembleRelay},
		{"relay unknown falls back to live closed", &EnsembleRelay{}, live(&one), GridTied, pathLiveDataStatus},
		{"live open", nil, live(&zero), Islanded, pathLiveDataStatus},
		{"live without relay state", nil, live(nil), GridUnknown, ""},
		{"nothing", nil, nil, GridUnknown, ""},
	}
	for _, tt := range tests {
		got := DeriveGridStatus(tt.relay, tt.live)
		if got.State != tt.want || got.Source != tt.from {
			t.Errorf("%s: %+v, want %s from %q", tt.name, got, tt.want, tt.from)
		}
	}
}

func TestStorageSettingsMissingSection(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tariff":{"currency":{"code":"USD"}}}`))
	}))
	defer srv.Close()
	c := &Client{EnvoyIP: strings.TrimPrefix(srv.URL, "https://"), HTTPClient: srv.Client()}
	if _, err := c.GetStorageSettings(); !errors.Is(err, ErrUnsupportedFirmware) {
		t.Errorf("a tariff without storage settings is unsupported, got %v", err)
	}
}

func TestFormatBatteryAndGrid(t *testing.T) {
	c := envoyFor(t, mockenvoy.Metered)
	inv, _ := c.GetEnsembleInventory()
	power, _ := c.GetEnsemblePower()
	sec, _ := c.GetEnsembleSecCtrl()
	out := FormatBattery(inv, power, sec)
	for _, want := range []string{"ENCHARGE", "SN000001", "59%", "-450 W", "State of charge   60%", "Backup reserve    20%", "Available energy  4200 Wh", "ENPOWER"} {
		if !strings.Contains(out, want) {
			t.Errorf("battery output missing %q:\n%s", want, out)
		}
	}
	if out := FormatBattery(nil, nil, nil); !strings.Contains(out, "No batteries installed") {
		t.Errorf("empty: %q", out)
	}
	if out := FormatBattery([]EnsembleInventoryGroup{{Type: "ENCHARGE"}}, nil, nil); !strings.Contains(out, "No batteries") {
		t.Errorf("group with no devices: %q", out)
	}

	relay, _ := c.GetEnsembleRelay()
	live, _ := c.GetLiveDataStatus()
	st, _ := c.GetStorageSettings()
	g := FormatGrid(DeriveGridStatus(relay, live), relay, live, st)
	for _, want := range []string{"grid-tied", "admin closed, oper closed", "multimode-ongrid", "Solar          3200 W", "Grid          -1100 W", "state of charge  60%", "self-consumption", "Charge from grid  true"} {
		if !strings.Contains(g, want) {
			t.Errorf("grid output missing %q:\n%s", want, g)
		}
	}
	minimal := FormatGrid(GridStatus{State: GridUnknown}, &EnsembleRelay{}, nil, nil)
	if !strings.Contains(minimal, "unknown") || !strings.Contains(minimal, "admin -, oper -") {
		t.Errorf("minimal grid: %q", minimal)
	}
}
