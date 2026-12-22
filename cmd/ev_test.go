package cmd

import (
	"net/http"
	"strings"
	"testing"
)

var evCmdRoutes = routes{
	"/api/v4/systems/123/ev_charger/devices":        `{"devices":{"ev_chargers":[{"serial_number":"EV1","name":"Garage","model":"IQ-EVSE"}]}}`,
	"/api/v4/systems/123/ev_charger/EV1/sessions":   `{"sessions":[{"start_time":1700059683,"duration":3600,"energy_added":7000,"cost":1.5}]}`,
	"/api/v4/systems/123/ev_charger/EV1/schedules":  `{"charger_schedules":[{"type":"Custom","is_active":true,"schedules":[{"days":[1],"start_time":"1:00","end_time":"2:00","charging_level":50}]}]}`,
	"/api/v4/systems/123/ev_charger/EV1/lifetime":   `{"system_id":123,"start_date":"2024-01-01","consumption":[1000,2000]}`,
	"/api/v4/systems/123/ev_charger/OTHER/lifetime": `{"system_id":123,"start_date":"2024-01-01","consumption":[5]}`,
}

func resetEVFlags(t *testing.T) {
	t.Helper()
	evSerial, evStartDate, evEndDate, evLimit = "", "", "", 0
	t.Cleanup(func() { evSerial, evStartDate, evEndDate, evLimit = "", "", "", 0 })
}

func TestEVCommands(t *testing.T) {
	resetEVFlags(t)
	useCloud(t, evCmdRoutes, http.StatusOK)
	tests := []struct {
		name string
		run  func() (string, error)
		want []string
	}{
		{"devices", func() (string, error) { return runCmd(t, evDevicesCmd) }, []string{"Garage", "EV1"}},
		{"sessions", func() (string, error) { return runCmd(t, evSessionsCmd) }, []string{"7.00 kWh", "1.50"}},
		{"schedules", func() (string, error) { return runCmd(t, evSchedulesCmd) }, []string{"Custom", "level 50"}},
		{"lifetime", func() (string, error) { return runCmd(t, evLifetimeCmd) }, []string{"Total: 3.00 kWh"}},
	}
	for _, tt := range tests {
		out, err := tt.run()
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		for _, w := range tt.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: missing %q:\n%s", tt.name, w, out)
			}
		}
	}
	outputFormat = outputJSON
	if out, err := runCmd(t, evSessionsCmd); err != nil || !strings.Contains(out, `"energy_added"`) {
		t.Errorf("json: %q %v", out, err)
	}
}

func TestEVSerialSelection(t *testing.T) {
	resetEVFlags(t)
	useCloud(t, evCmdRoutes, http.StatusOK)
	evSerial = "OTHER" // explicit serial skips the device lookup
	if out, err := runCmd(t, evLifetimeCmd); err != nil || !strings.Contains(out, "Total: 0.01 kWh") {
		t.Errorf("out=%q err=%v", out, err)
	}

	evSerial = ""
	two := routes{"/api/v4/systems/123/ev_charger/devices": `{"devices":{"ev_chargers":[{"serial_number":"A"},{"serial_number":"B"}]}}`}
	useCloud(t, two, http.StatusOK)
	if _, err := runCmd(t, evSchedulesCmd); err == nil || !strings.Contains(err.Error(), "--serial") {
		t.Errorf("two chargers need --serial: %v", err)
	}
	useCloud(t, routes{"/api/v4/systems/123/ev_charger/devices": `{"devices":{}}`}, http.StatusOK)
	if _, err := runCmd(t, evSchedulesCmd); err == nil || !strings.Contains(err.Error(), "no EV chargers") {
		t.Errorf("no chargers: %v", err)
	}
	useCloud(t, routes{}, http.StatusOK)
	if _, err := runCmd(t, evSessionsCmd); err == nil || !strings.Contains(err.Error(), "listing EV chargers") {
		t.Errorf("lookup failure: %v", err)
	}
}

func TestEVDateFlagValidation(t *testing.T) {
	resetEVFlags(t)
	useCloud(t, evCmdRoutes, http.StatusOK)
	evStartDate = "tomorrow"
	for _, c := range []func() (string, error){func() (string, error) { return runCmd(t, evSessionsCmd) }, func() (string, error) { return runCmd(t, evLifetimeCmd) }} {
		if _, err := c(); err == nil || !strings.Contains(err.Error(), "start-date") {
			t.Errorf("err = %v", err)
		}
	}
	evStartDate, evEndDate = "", "nope"
	if _, err := runCmd(t, evSessionsCmd); err == nil || !strings.Contains(err.Error(), "end-date") {
		t.Errorf("err = %v", err)
	}
}
