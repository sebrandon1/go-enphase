package cmd

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib"
)

var batteryRoutes = routes{
	"/ivp/ensemble/inventory": `[{"type":"ENCHARGE","devices":[{"serial_num":"S1","admin_state_str":"READY","percentFull":55,"communicating":true}]}]`,
	"/ivp/ensemble/power":     `{"devices:":[{"serial_num":"S1","real_power_mw":2000000}]}`,
	"/ivp/ensemble/secctrl":   `{"agg_soc":55,"configured_backup_soc":20}`,
	"/ivp/ensemble/relay":     `{"mains_admin_state":"closed","mains_oper_state":"open","Enchg_grid_mode":"multimode-offgrid"}`,
	"/ivp/livedata/status":    `{"meters":{"soc":55,"main_relay_state":0,"pv":{"agg_p_mw":0}}}`,
	"/admin/lib/tariff":       `{"tariff":{"storage_settings":{"mode":"backup","reserved_soc":100}}}`,
}

func TestEnvoyBattery(t *testing.T) {
	useEnvoy(t, batteryRoutes, http.StatusOK)
	out, err := runCmd(t, envoyBatteryCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ENCHARGE", "S1", "55%", "2000 W", "State of charge   55%"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	outputFormat = outputJSON
	out, _ = runCmd(t, envoyBatteryCmd)
	if !strings.Contains(out, `"inventory"`) || !strings.Contains(out, `"secctrl"`) {
		t.Errorf("json = %s", out)
	}
}

func TestEnvoyBatteryUnsupportedAndPartial(t *testing.T) {
	// Nothing served: a clean message, not a raw HTTP error.
	useEnvoy(t, routes{}, http.StatusOK)
	_, err := runCmd(t, envoyBatteryCmd)
	if err == nil || !strings.Contains(err.Error(), "not available on this gateway") || strings.Contains(err.Error(), "404") {
		t.Errorf("err = %v", err)
	}
	// Inventory only: the optional parts are skipped with a note.
	useEnvoy(t, routes{"/ivp/ensemble/inventory": `[]`}, http.StatusOK)
	out, err := runCmd(t, envoyBatteryCmd)
	if err != nil || !strings.Contains(out, "No batteries installed") {
		t.Errorf("out=%q err=%v", out, err)
	}
	// A real failure is still an error.
	useEnvoy(t, batteryRoutes, http.StatusInternalServerError)
	if _, err := runCmd(t, envoyBatteryCmd); err == nil || errors.Is(err, lib.ErrUnsupportedFirmware) {
		t.Errorf("server error should surface: %v", err)
	}
}

func TestEnvoyGrid(t *testing.T) {
	useEnvoy(t, batteryRoutes, http.StatusOK)
	out, err := runCmd(t, envoyGridCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"islanded", "multimode-offgrid", "Mode              backup"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	outputFormat = outputJSON
	out, _ = runCmd(t, envoyGridCmd)
	if !strings.Contains(out, `"islanded"`) {
		t.Errorf("json = %s", out)
	}
}

func TestEnvoyGridDegradesAndFails(t *testing.T) {
	// Tariff missing (needs installer access): the rest still prints.
	r := routes{"/ivp/ensemble/relay": batteryRoutes["/ivp/ensemble/relay"], "/ivp/livedata/status": batteryRoutes["/ivp/livedata/status"]}
	useEnvoy(t, r, http.StatusOK)
	out, err := runCmd(t, envoyGridCmd)
	if err != nil || !strings.Contains(out, "islanded") || strings.Contains(out, "Storage settings") {
		t.Errorf("out=%q err=%v", out, err)
	}
	useEnvoy(t, routes{}, http.StatusOK)
	if _, err := runCmd(t, envoyGridCmd); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("no endpoints: %v", err)
	}
}
