package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
	"github.com/sebrandon1/go-enphase/lib/notify"
)

var (
	catalogJSON = `{"event_types":{"event_types":[{"event_type_id":9,"event_name":"Grid outage","recommended_action":"Wait"}]}}`
	openRoutes  = routes{
		"/api/v4/systems/123/open_alarms": `{"alarms":{"alarms":[{"id":"a1","event_type_id":9,"alarm_start_time":1700000000,"severity":2,"events":{"e":[{"serial_number":"SN1"}]}}]}}`,
		"/api/v4/systems/123/open_events": `{"events":{"events":[]}}`,
		"/api/v4/systems/event_types":     catalogJSON,
	}
	clearRoutes = routes{
		"/api/v4/systems/123/open_alarms": `{"alarms":{"alarms":[]}}`,
		"/api/v4/systems/123/open_events": `{"events":{"events":[]}}`,
	}
)

func TestAlertsExitCodes(t *testing.T) {
	tests := []struct {
		name     string
		routes   routes
		wantCode int // 0 = success
		wantText string
	}{
		{"open alarm exits 2 with description and action", openRoutes, ExitOpenAlerts, "Grid outage"},
		{"all clear exits 0", clearRoutes, 0, "None."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useCloud(t, tt.routes, http.StatusOK)
			out, err := runCmd(t, alertsCmd)
			var ee *ExitError
			switch {
			case tt.wantCode == 0 && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantCode != 0 && (!errors.As(err, &ee) || ee.Code != tt.wantCode):
				t.Fatalf("err = %v, want exit code %d", err, tt.wantCode)
			}
			if !strings.Contains(out, tt.wantText) {
				t.Errorf("output missing %q:\n%s", tt.wantText, out)
			}
		})
	}
}

func TestAlertsOpenShowsRecommendedActionAndSkipsCatalogWhenClear(t *testing.T) {
	useCloud(t, openRoutes, http.StatusOK)
	out, _ := runCmd(t, alertsCmd)
	if !strings.Contains(out, "Action:  Wait") {
		t.Errorf("missing recommended action:\n%s", out)
	}
	// With nothing open the catalog is never requested (saves a quota call): the
	// clear routes have no event_types route, so a request would 404 and fail.
	useCloud(t, clearRoutes, http.StatusOK)
	if _, err := runCmd(t, alertsCmd); err != nil {
		t.Errorf("clear system should not need the catalog: %v", err)
	}
}

func TestAlertsJSONAndHistory(t *testing.T) {
	useCloud(t, openRoutes, http.StatusOK)
	outputFormat = outputJSON
	out, err := runCmd(t, alertsCmd)
	var ee *ExitError
	if !errors.As(err, &ee) || !json.Valid([]byte(out)) {
		t.Errorf("json: out=%q err=%v", out, err)
	}

	hist := routes{
		"/api/v4/systems/123/alarms":  `{"alarms":{"alarms":[{"id":"a2","event_type_id":9,"severity":3}]}}`,
		"/api/v4/systems/123/events":  `{"events":{"events":[]}}`,
		"/api/v4/systems/event_types": catalogJSON,
	}
	useCloud(t, hist, http.StatusOK)
	origH, origD := alertsHistory, alertsDays
	defer func() { alertsHistory, alertsDays = origH, origD }()
	alertsHistory, alertsDays = true, 3
	out, err = runCmd(t, alertsCmd)
	if err != nil {
		t.Errorf("history never exits 2: %v", err)
	}
	if !strings.Contains(out, "Last 3 day(s)") || !strings.Contains(out, "Grid outage") {
		t.Errorf("history output:\n%s", out)
	}
}

func TestAlertsRejectsBadDaysAndPropagatesErrors(t *testing.T) {
	useCloud(t, openRoutes, http.StatusOK)
	origH, origD := alertsHistory, alertsDays
	defer func() { alertsHistory, alertsDays = origH, origD }()
	alertsHistory = true
	for _, d := range []int{0, -1, 32} {
		alertsDays = d
		if _, err := runCmd(t, alertsCmd); err == nil || !strings.Contains(err.Error(), "--days") {
			t.Errorf("days=%d: %v", d, err)
		}
	}
	alertsHistory = false
	useCloud(t, openRoutes, http.StatusBadRequest)
	if _, err := runCmd(t, alertsCmd); err == nil || errors.As(err, new(*ExitError)) {
		t.Errorf("an API failure must be a plain error (exit 1), got %v", err)
	}
}

func TestExitError(t *testing.T) {
	e := &ExitError{Code: 2}
	if e.Error() != "exit status 2" || e.Unwrap() != nil {
		t.Errorf("silent: %q", e.Error())
	}
	inner := errors.New("boom")
	e = &ExitError{Code: 3, Err: inner}
	if e.Error() != "boom" || !errors.Is(e, inner) {
		t.Errorf("wrapped: %q", e.Error())
	}
}

type fakeNotifier struct {
	mu   sync.Mutex
	sent []notify.Alert
	fail bool
}

func (f *fakeNotifier) Notify(_ context.Context, a notify.Alert) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("down")
	}
	f.sent = append(f.sent, a)
	return nil
}

func (f *fakeNotifier) keys() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var k []string
	for _, a := range f.sent {
		k = append(k, a.Key)
	}
	return strings.Join(k, ",")
}

func newTestWatcher(states *[]lib.State, n notify.Notifier, buf *bytes.Buffer, now *time.Time) *watcher {
	i := 0
	return &watcher{
		collect: func(context.Context) (lib.State, []string) {
			st := (*states)[min(i, len(*states)-1)]
			i++
			return st, nil
		},
		rules:    []lib.Rule{lib.OpenAlarmRule{}},
		tracker:  lib.NewTracker(time.Hour),
		notifier: n,
		out:      buf,
		now:      func() time.Time { return *now },
	}
}

func TestWatcherDedupesAndResolves(t *testing.T) {
	withAlarm := lib.State{Alarms: []lib.Alarm{{ID: "1", EventTypeID: 9, Severity: 2}}}
	states := []lib.State{withAlarm, withAlarm, withAlarm, {}}
	fn := &fakeNotifier{}
	var buf bytes.Buffer
	now := time.Now()
	w := newTestWatcher(&states, fn, &buf, &now)

	for i := 0; i < 3; i++ {
		w.poll(context.Background())
		now = now.Add(10 * time.Minute)
	}
	if fn.keys() != "open-alarm:1" {
		t.Fatalf("same alert re-sent: %q", fn.keys())
	}
	w.poll(context.Background()) // clears
	if fn.keys() != "open-alarm:1,open-alarm:1" || !fn.sent[1].Resolved {
		t.Errorf("resolution missing: %+v", fn.sent)
	}
}

func TestWatcherRetriesFailedDeliveryAndReportsIt(t *testing.T) {
	states := []lib.State{{Alarms: []lib.Alarm{{ID: "1", Severity: 2}}}}
	fn := &fakeNotifier{fail: true}
	var buf bytes.Buffer
	now := time.Now()
	w := newTestWatcher(&states, fn, &buf, &now)

	w.poll(context.Background())
	if !strings.Contains(buf.String(), "notification failed") {
		t.Errorf("failure not reported: %q", buf.String())
	}
	fn.fail = false
	now = now.Add(time.Minute)
	w.poll(context.Background())
	if fn.keys() != "open-alarm:1" {
		t.Errorf("failed alert should be retried next poll, sent %q", fn.keys())
	}
}

func TestWatcherPrintsWarningsAndWorksWithoutNotifier(t *testing.T) {
	var buf bytes.Buffer
	now := time.Now()
	w := &watcher{
		collect: func(context.Context) (lib.State, []string) {
			return lib.State{Alarms: []lib.Alarm{{ID: "1", Severity: 2}}}, []string{"system summary: boom"}
		},
		rules: []lib.Rule{lib.OpenAlarmRule{}}, tracker: lib.NewTracker(time.Hour),
		out: &buf, now: func() time.Time { return now },
	}
	w.poll(context.Background())
	if !strings.Contains(buf.String(), "Warning: system summary: boom") || !strings.Contains(buf.String(), "[critical]") {
		t.Errorf("output:\n%s", buf.String())
	}
}

func TestWatcherRunOnceAndCancel(t *testing.T) {
	polls := 0
	var buf bytes.Buffer
	w := &watcher{
		collect: func(context.Context) (lib.State, []string) { polls++; return lib.State{}, nil },
		rules:   nil, tracker: lib.NewTracker(time.Hour), out: &buf, now: time.Now,
	}
	if err := w.run(context.Background(), time.Hour, true); err != nil || polls != 1 {
		t.Fatalf("once: polls=%d err=%v", polls, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.run(ctx, 5*time.Millisecond, false) }()
	time.Sleep(40 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil || polls < 3 {
			t.Errorf("err=%v polls=%d", err, polls)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not stop on cancel")
	}
}

func TestCollectorGathersStateAndToleratesFailures(t *testing.T) {
	useCloud(t, routes{
		"/api/v4/systems/123/open_alarms": openRoutes["/api/v4/systems/123/open_alarms"],
		"/api/v4/systems/event_types":     catalogJSON,
		"/api/v4/systems/123/summary":     `{"system_id":123,"current_power":0,"last_report_at":1700000000}`,
	}, http.StatusOK)
	srv := mockenvoy.NewServer()
	defer srv.Close()
	envoy := &lib.Client{EnvoyIP: srv.Host(), HTTPClient: srv.HTTPClient()}

	jwt := makeCmdJWT(1811721600)
	collect := newCollector(cloudClient, envoy, "123", jwt, func() time.Time { return time.Unix(1700000000, 0) })
	st, warns := collect(context.Background())
	if len(warns) != 0 || len(st.Alarms) != 1 || st.Summary == nil || !st.EnvoyChecked || st.EnvoyErr != nil ||
		st.EventTypes[9].RecommendedAction != "Wait" || st.EnvoyTokenExpiry.Unix() != 1811721600 {
		t.Errorf("state=%+v warns=%v", st, warns)
	}

	// A dead Envoy and a failing cloud both degrade to warnings, not errors.
	dead := &lib.Client{EnvoyIP: "127.0.0.1:1", HTTPClient: &http.Client{Timeout: time.Second}}
	useCloud(t, routes{}, http.StatusOK)
	collect = newCollector(cloudClient, dead, "123", "", time.Now)
	st, warns = collect(context.Background())
	if len(warns) != 2 || st.EnvoyErr == nil || !st.EnvoyTokenExpiry.IsZero() {
		t.Errorf("state=%+v warns=%v", st, warns)
	}
}

func makeCmdJWT(exp int64) string {
	return "e30." + b64(`{"exp":`+itoa(exp)+`}`) + ".sig"
}

func TestBuildNotifierAndTargets(t *testing.T) {
	origCfg := loadedConfig
	defer func() { loadedConfig = origCfg }()
	loadedConfig = nil
	t.Setenv("ENPHASE_NOTIFY_WEBHOOK_URL", "http://env-hook")
	t.Setenv("ENPHASE_NOTIFY_NTFY_URL", "")
	t.Setenv("ENPHASE_NOTIFY_SLACK_URL", "")

	if n, err := buildNotifier(nil); err != nil || len(n.(notify.Multi)) != 0 {
		t.Errorf("no destinations: %v %v", n, err)
	}
	if n, err := buildNotifier([]string{" webhook "}); err != nil || len(n.(notify.Multi)) != 1 {
		t.Errorf("env webhook: %v %v", n, err)
	}
	if _, err := buildNotifier([]string{"ntfy"}); err == nil || !strings.Contains(err.Error(), "no URL") {
		t.Errorf("unconfigured ntfy: %v", err)
	}
	if _, err := buildNotifier([]string{"pager"}); err == nil {
		t.Errorf("unknown kind should fail")
	}

	// Config file wins over environment.
	loadedConfig = &lib.Config{NotifyWebhookURL: "http://cfg-hook", NotifyNtfyURL: "http://ntfy", NotifyNtfyToken: "tk", NotifySlackURL: "http://slack"}
	if u, _ := notifyTarget("webhook"); u != "http://cfg-hook" {
		t.Errorf("webhook = %q", u)
	}
	if u, tok := notifyTarget("ntfy"); u != "http://ntfy" || tok != "tk" {
		t.Errorf("ntfy = %q %q", u, tok)
	}
	if u, _ := notifyTarget("slack"); u != "http://slack" {
		t.Errorf("slack = %q", u)
	}
	if u, tok := notifyTarget("other"); u != "" || tok != "" {
		t.Errorf("other = %q %q", u, tok)
	}
}
