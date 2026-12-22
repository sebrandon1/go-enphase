package lib

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Bodies follow the Enphase v4 swagger spec for the ev_charger endpoints.
var evRoutes = map[string]string{
	"/api/v4/systems/1/ev_charger/devices":                `{"total_devices":1,"system_id":1,"devices":{"ev_chargers":[{"id":"202320010308:1","serial_number":"202320010308","name":"IQ EV Charger","model":"IQ-EVSE-40R","status":"normal","last_report_at":1700074065,"firmware":"v0.04.22","active":true}]}}`,
	"/api/v4/systems/1/ev_charger/202320010308/sessions":  `{"count":2,"system_id":1,"sessions":[{"start_time":1700059683,"end_time":1700071180,"duration":11497,"energy_added":14830.5,"charge_time":7080,"miles_added":1.2,"cost":0.5},{"start_time":1700100000,"end_time":1700103600,"duration":3600,"energy_added":5000,"charge_time":3000,"miles_added":0,"cost":0}]}`,
	"/api/v4/systems/1/ev_charger/202320010308/schedules": `{"system_id":1,"charger_schedules":[{"type":"Custom","is_active":true,"reminder_flag":false,"reminder_timer":10,"schedules":[{"days":[1,2],"start_time":"1:00","end_time":"2:00","charging_level":70}]}]}`,
	"/api/v4/systems/1/ev_charger/202320010308/lifetime":  `{"system_id":1,"start_date":"2024-01-01","consumption":[3494,21929,0]}`,
}

func evServer(t *testing.T) *[]string {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.RequestURI())
		body, ok := evRoutes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	orig := CloudBaseURL
	CloudBaseURL = srv.URL
	t.Cleanup(func() { CloudBaseURL = orig; srv.Close() })
	return &seen
}

func TestEVEndpoints(t *testing.T) {
	seen := evServer(t)
	c, _ := NewClient("k", "t")

	chargers, err := c.ListEVChargers("1")
	if err != nil || len(chargers) != 1 || chargers[0].SerialNumber != "202320010308" || !chargers[0].Active {
		t.Fatalf("chargers = %+v %v", chargers, err)
	}
	sessions, err := c.GetEVSessions("1", "202320010308", EVSessionOptions{StartDate: "2024-01-01", EndDate: "2024-01-31", Offset: 5, Limit: 10})
	if err != nil || len(sessions) != 2 || sessions[0].EnergyAdded != 14830.5 || sessions[0].Duration != 11497 {
		t.Fatalf("sessions = %+v %v", sessions, err)
	}
	last := (*seen)[len(*seen)-1]
	for _, want := range []string{"start_date=2024-01-01", "end_date=2024-01-31", "offset=5", "limit=10"} {
		if !strings.Contains(last, want) {
			t.Errorf("request %q missing %s", last, want)
		}
	}
	if _, err := c.GetEVSessions("1", "202320010308", EVSessionOptions{}); err != nil {
		t.Fatal(err)
	}
	if last := (*seen)[len(*seen)-1]; strings.Contains(last, "?") {
		t.Errorf("zero options should send no query, got %q", last)
	}
	sched, err := c.GetEVSchedules("1", "202320010308")
	if err != nil || len(sched) != 1 || !sched[0].IsActive || sched[0].Schedules[0].ChargingLevel != 70 || sched[0].Schedules[0].Days[1] != 2 {
		t.Errorf("schedules = %+v %v", sched, err)
	}
	life, err := c.GetEVLifetime("1", "202320010308", "2024-01-01", "")
	if err != nil || life.StartDate != "2024-01-01" || len(life.Consumption) != 3 || life.Consumption[1] != 21929 {
		t.Errorf("lifetime = %+v %v", life, err)
	}
}

func TestEVEndpointsValidateAndFail(t *testing.T) {
	evServer(t)
	c, _ := NewClient("k", "t")
	for _, serial := range []string{"", "../x", "a/b", "a b", strings.Repeat("9", 65)} {
		if _, err := c.GetEVSchedules("1", serial); err == nil {
			t.Errorf("serial %q must be rejected", serial)
		}
	}
	if _, err := c.ListEVChargers("x"); err == nil {
		t.Error("bad system ID must fail")
	}
	if _, err := c.GetEVSessions("x", "S1", EVSessionOptions{}); err == nil {
		t.Error("bad system ID must fail")
	}
	if _, err := c.GetEVLifetime("1", "NOPE", "", ""); err == nil {
		t.Error("an unknown charger (404) must fail")
	}
	if _, err := c.GetEVSchedules("1", "NOPE"); err == nil {
		t.Error("an unknown charger (404) must fail")
	}
	if _, err := c.GetEVSessions("1", "NOPE", EVSessionOptions{}); err == nil {
		t.Error("an unknown charger (404) must fail")
	}
}

func TestFormatEV(t *testing.T) {
	evServer(t)
	c, _ := NewClient("k", "t")
	chargers, _ := c.ListEVChargers("1")
	sessions, _ := c.GetEVSessions("1", "202320010308", EVSessionOptions{})
	sched, _ := c.GetEVSchedules("1", "202320010308")
	life, _ := c.GetEVLifetime("1", "202320010308", "", "")

	checks := map[string][]string{
		FormatEVChargers(chargers): {"EV Chargers (1)", "IQ EV Charger", "202320010308", "v0.04.22"},
		FormatEVSessions(sessions): {"EV Sessions (2)", "14.83 kWh", "3h11m37s", "Total: 19.83 kWh"},
		FormatEVSchedules(sched):   {"Custom  active: true", "days [1 2]  1:00-2:00  level 70"},
		FormatEVLifetime(life):     {"2024-01-01", "2024-01-02", "21.93 kWh", "Total: 25.42 kWh"},
	}
	for out, wants := range checks {
		for _, want := range wants {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in:\n%s", want, out)
			}
		}
	}
	for _, out := range []string{FormatEVChargers(nil), FormatEVSessions(nil), FormatEVSchedules(nil)} {
		if !strings.Contains(out, "None.") {
			t.Errorf("empty output = %q", out)
		}
	}
	if !strings.Contains(FormatEVLifetime(&EVLifetime{}), "No data") || !strings.Contains(FormatEVLifetime(&EVLifetime{StartDate: "bad", Consumption: []int{1}}), "No data") {
		t.Error("empty or malformed lifetime should say no data")
	}
}

func TestValidateSerial(t *testing.T) {
	for _, ok := range []string{"202320010308", "SN-1_a"} {
		if err := validateSerial(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a/b", "..", "a.b", "é"} {
		if err := validateSerial(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
