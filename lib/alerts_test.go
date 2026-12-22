package lib

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Response bodies follow the Enphase v4 swagger spec: lists are grouped under a map key.
const (
	openAlarmsBody = `{"system_id":1,"alarms":{"alarms":[{"id":"a-5","event_type_id":9,"alarm_start_time":1700000000,"severity":2,"events":{"events":[{"serial_number":"SN2","start_date":1700000000},{"serial_number":"SN1","start_date":1700000001}]}}]}}`
	openEventsBody = `{"system_id":1,"events":{"events":[{"status":"open","event_type_id":10,"event_start_time":1700000000,"event_end_time":null,"serial_number":"SN3"}]}}`
	eventTypesBody = `{"event_types":{"event_types":[{"event_type_id":9,"event_type_key":9,"stateful":true,"event_name":"Grid outage","event_description":"The grid is down","recommended_action":"Wait"},{"event_type_id":10,"event_name":"","event_description":"Only a description"}]}}`
)

func alertsServer(t *testing.T, routes map[string]string) *[]string {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.RequestURI())
		body, ok := routes[r.URL.Path]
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

func TestAlarmEndpoints(t *testing.T) {
	seen := alertsServer(t, map[string]string{
		"/api/v4/systems/1/open_alarms": openAlarmsBody,
		"/api/v4/systems/1/open_events": openEventsBody,
		"/api/v4/systems/event_types":   eventTypesBody,
		"/api/v4/systems/1/alarms":      `{"alarms":{"alarms":[]}}`,
		"/api/v4/systems/1/events":      `{"events":{"events":[{"status":"Closed","event_type_id":1,"event_end_time":1700000500}]}}`,
	})
	c, _ := NewClient("k", "t")

	alarms, err := c.ListOpenAlarms("1")
	if err != nil || len(alarms) != 1 || alarms[0].ID != "a-5" || alarms[0].Severity != 2 {
		t.Fatalf("alarms = %+v %v", alarms, err)
	}
	if got := strings.Join(AlarmSerials(alarms[0]), ","); got != "SN1,SN2" {
		t.Errorf("serials = %s (want sorted)", got)
	}
	ev, err := c.ListOpenEvents("1")
	if err != nil || len(ev) != 1 || ev[0].EventTypeID != 10 || ev[0].EventEndTime != nil || ev[0].SerialNumber != "SN3" {
		t.Errorf("events = %+v %v", ev, err)
	}
	types, err := c.ListEventTypes()
	if err != nil || len(types) != 2 || types[0].RecommendedAction != "Wait" {
		t.Errorf("types = %+v %v", types, err)
	}
	if a, err := c.ListAlarmHistory("1", 1000, 2000, true); err != nil || len(a) != 0 {
		t.Errorf("alarm history = %v %v", a, err)
	}
	e, err := c.ListEventHistory("1", 1000, 2000)
	if err != nil || len(e) != 1 || e[0].EventEndTime == nil || *e[0].EventEndTime != 1700000500 {
		t.Errorf("event history = %v %v", e, err)
	}
	joined := strings.Join(*seen, " ")
	for _, want := range []string{"start_time=1000", "end_time=2000", "cleared=true"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s in %v", want, *seen)
		}
	}
}

func TestEventTypeIndexAndDescribe(t *testing.T) {
	alertsServer(t, map[string]string{"/api/v4/systems/event_types": eventTypesBody})
	c, _ := NewClient("k", "t")
	types, _ := c.ListEventTypes()
	idx := EventTypeIndex(types)
	if name, action := describeType(9, idx); name != "Grid outage" || action != "Wait" {
		t.Errorf("9: %q %q", name, action)
	}
	if name, _ := describeType(10, idx); name != "Only a description" {
		t.Errorf("falls back to the description: %q", name)
	}
	if name, action := describeType(77, idx); name != "type 77" || action != "" {
		t.Errorf("unknown: %q %q", name, action)
	}
}

func TestAlarmEndpointsValidateInput(t *testing.T) {
	alertsServer(t, nil)
	c, _ := NewClient("k", "t")
	for _, id := range []string{"../x", "x", ""} {
		if _, err := c.ListOpenAlarms(id); err == nil {
			t.Errorf("%q must fail", id)
		}
		if _, err := c.ListOpenEvents(id); err == nil {
			t.Errorf("%q must fail", id)
		}
	}
	for _, w := range [][2]int64{{2000, 1000}, {1000, 1000}} {
		if _, err := c.ListAlarmHistory("1", w[0], w[1], false); err == nil || !strings.Contains(err.Error(), "history window") {
			t.Errorf("%v alarms: %v", w, err)
		}
		if _, err := c.ListEventHistory("1", w[0], w[1]); err == nil {
			t.Errorf("%v events: expected error", w)
		}
	}
}

func TestAlarmEndpointsServerError(t *testing.T) {
	alertsServer(t, map[string]string{}) // every path 404s
	c, _ := NewClient("k", "t")
	if _, err := c.ListOpenAlarms("1"); err == nil {
		t.Error("open alarms: expected error")
	}
	if _, err := c.ListOpenEvents("1"); err == nil {
		t.Error("open events: expected error")
	}
	if _, err := c.ListEventTypes(); err == nil {
		t.Error("event types: expected error")
	}
	if _, err := c.ListAlarmHistory("1", 1, 2, false); err == nil {
		t.Error("alarm history: expected error")
	}
	if _, err := c.ListEventHistory("1", 1, 2); err == nil {
		t.Error("event history: expected error")
	}
}

func TestJWTExpiryHelper(t *testing.T) {
	if _, err := JWTExpiry("garbage"); err == nil {
		t.Error("expected error")
	}
	exp, err := JWTExpiry(makeTestJWT(1811721600))
	if err != nil || !exp.Equal(time.Unix(1811721600, 0)) {
		t.Errorf("exp=%v err=%v", exp, err)
	}
}

func TestFormatAlarmsAndEvents(t *testing.T) {
	types := map[int]EventType{9: {EventTypeID: 9, EventName: "Grid outage", RecommendedAction: "Wait for utility"}}
	out := FormatAlarms("Open Alarms", []Alarm{
		{ID: "1", EventTypeID: 9, AlarmStartTime: 1700000000, Severity: 1, Events: map[string][]AlarmDevice{"events": {{SerialNumber: "SN1"}}}},
		{ID: "2", EventTypeID: 88, Severity: 99},
	}, types)
	for _, want := range []string{"Open Alarms (2)", "Grid outage  [fatal]", "Devices: SN1", "Action:  Wait for utility", "type 88  [unknown]"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if out := FormatAlarms("Open Alarms", nil, nil); !strings.Contains(out, "None.") {
		t.Errorf("empty: %q", out)
	}
	end := int64(5)
	ev := FormatEvents("Open Events", []Event{{Status: "open", EventTypeID: 9, EventStartTime: 1700000000, SerialNumber: "SN3", EventEndTime: &end}}, types)
	for _, want := range []string{"Grid outage  [open]", "Device:  SN3", "Action:  Wait for utility"} {
		if !strings.Contains(ev, want) {
			t.Errorf("missing %q in:\n%s", want, ev)
		}
	}
	if out := FormatEvents("Open Events", nil, nil); !strings.Contains(out, "None.") {
		t.Errorf("empty events: %q", out)
	}
}
