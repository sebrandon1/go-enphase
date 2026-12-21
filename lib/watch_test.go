package lib

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib/notify"
)

var noon = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

func keys(alerts []notify.Alert) string {
	var k []string
	for _, a := range alerts {
		k = append(k, a.Key)
	}
	return strings.Join(k, ",")
}

func TestRules(t *testing.T) {
	cfg := DefaultRuleConfig()
	stale := noon.Add(-3 * time.Hour).Unix()
	fresh := noon.Add(-5 * time.Minute).Unix()
	tests := []struct {
		name  string
		rule  Rule
		state State
		want  string
	}{
		{"alarm uses catalog", OpenAlarmRule{}, State{Alarms: []Alarm{{ID: "1", EventTypeID: 9, Severity: 2}}, EventTypes: map[int]EventType{9: {EventName: "Outage", RecommendedAction: "Wait"}}}, "open-alarm:1"},
		{"two alarms two keys", OpenAlarmRule{}, State{Alarms: []Alarm{{ID: "1", Severity: 3}, {ID: "2", Severity: 1}}}, "open-alarm:1,open-alarm:2"},
		{"info alarms are ignored", OpenAlarmRule{}, State{Alarms: []Alarm{{ID: "1", Severity: 4}, {ID: "2", Severity: 6}}}, ""},
		{"no alarms", OpenAlarmRule{}, State{}, ""},

		{"zero production at noon", ZeroProductionRule{cfg}, State{Now: noon, Summary: &SystemSummary{CurrentPower: 0}}, "zero-production"},
		{"producing at noon", ZeroProductionRule{cfg}, State{Now: noon, Summary: &SystemSummary{CurrentPower: 100}}, ""},
		{"zero at night is fine", ZeroProductionRule{cfg}, State{Now: noon.Add(9 * time.Hour), Summary: &SystemSummary{}}, ""},
		{"window start inclusive", ZeroProductionRule{cfg}, State{Now: noon.Add(-2 * time.Hour), Summary: &SystemSummary{}}, "zero-production"},
		{"window end exclusive", ZeroProductionRule{cfg}, State{Now: noon.Add(3 * time.Hour), Summary: &SystemSummary{}}, ""},
		{"no summary stays quiet", ZeroProductionRule{cfg}, State{Now: noon}, ""},

		{"envoy down", EnvoyUnreachableRule{}, State{EnvoyChecked: true, EnvoyErr: errors.New("timeout")}, "envoy-unreachable"},
		{"envoy up", EnvoyUnreachableRule{}, State{EnvoyChecked: true}, ""},
		{"envoy not checked", EnvoyUnreachableRule{}, State{EnvoyErr: errors.New("x")}, ""},

		{"stale report", StaleReportRule{cfg}, State{Now: noon, Summary: &SystemSummary{LastReportAt: stale}}, "stale-report"},
		{"fresh report", StaleReportRule{cfg}, State{Now: noon, Summary: &SystemSummary{LastReportAt: fresh}}, ""},
		{"never reported is unknown", StaleReportRule{cfg}, State{Now: noon, Summary: &SystemSummary{}}, ""},
		{"no summary", StaleReportRule{cfg}, State{Now: noon}, ""},

		{"token expired", TokenExpiringRule{cfg}, State{Now: noon, EnvoyTokenExpiry: noon.Add(-time.Hour)}, "token-expiring"},
		{"token expiring", TokenExpiringRule{cfg}, State{Now: noon, EnvoyTokenExpiry: noon.Add(5 * 24 * time.Hour)}, "token-expiring"},
		{"token fine", TokenExpiringRule{cfg}, State{Now: noon, EnvoyTokenExpiry: noon.Add(200 * 24 * time.Hour)}, ""},
		{"token unknown", TokenExpiringRule{cfg}, State{Now: noon}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.rule.Evaluate(tt.state)
			if keys(got) != tt.want {
				t.Errorf("alerts = %q, want %q", keys(got), tt.want)
			}
			for _, a := range got {
				if a.Title == "" || a.Message == "" || a.Severity == "" {
					t.Errorf("incomplete alert %+v", a)
				}
			}
		})
	}
}

func TestOpenAlarmMessageIncludesRecommendedAction(t *testing.T) {
	got := OpenAlarmRule{}.Evaluate(State{
		Alarms:     []Alarm{{ID: "1", EventTypeID: 9, Severity: 2, Events: map[string][]AlarmDevice{"e": {{SerialNumber: "SN7"}}}}},
		EventTypes: map[int]EventType{9: {EventName: "Outage", RecommendedAction: "Wait for the utility"}},
	})
	if len(got) != 1 || !strings.Contains(got[0].Message, "Wait for the utility") || !strings.Contains(got[0].Message, "SN7") || got[0].Severity != notify.SeverityCritical {
		t.Errorf("got %+v", got)
	}
	// Unknown type falls back gracefully.
	got = OpenAlarmRule{}.Evaluate(State{Alarms: []Alarm{{ID: "2", EventTypeID: 404, Severity: 3}}})
	if !strings.Contains(got[0].Title, "type 404") {
		t.Errorf("fallback title = %q", got[0].Title)
	}
}

func TestTokenExpiringSeverity(t *testing.T) {
	cfg := DefaultRuleConfig()
	expired := TokenExpiringRule{cfg}.Evaluate(State{Now: noon, EnvoyTokenExpiry: noon.Add(-time.Second)})
	soon := TokenExpiringRule{cfg}.Evaluate(State{Now: noon, EnvoyTokenExpiry: noon.Add(24 * time.Hour)})
	if expired[0].Severity != notify.SeverityCritical || soon[0].Severity != notify.SeverityWarning {
		t.Errorf("expired=%s soon=%s", expired[0].Severity, soon[0].Severity)
	}
}

func TestEvaluateCombinesRules(t *testing.T) {
	st := State{Now: noon, Summary: &SystemSummary{}, Alarms: []Alarm{{ID: "3", Severity: 2}}}
	got := Evaluate(DefaultRules(DefaultRuleConfig()), st)
	if keys(got) != "open-alarm:3,zero-production" {
		t.Errorf("keys = %q", keys(got))
	}
}

func TestRuleSelection(t *testing.T) {
	names := RuleNames()
	if len(names) != 5 || names[0] != "envoy-unreachable" {
		t.Errorf("names = %v", names)
	}
	rules, err := RuleByName(DefaultRuleConfig(), []string{"stale-report", "open-alarm"})
	if err != nil || len(rules) != 2 || rules[0].Name() != "stale-report" {
		t.Errorf("rules=%v err=%v", rules, err)
	}
	if _, err := RuleByName(DefaultRuleConfig(), []string{"bogus"}); err == nil || !strings.Contains(err.Error(), "available") {
		t.Errorf("unknown rule: %v", err)
	}
}

func alert(key string) notify.Alert {
	return notify.Alert{Key: key, Severity: notify.SeverityWarning, Title: "T " + key, Message: "m"}
}

func TestTrackerSendsOnceThenCooldown(t *testing.T) {
	tr := NewTracker(time.Hour)
	t0 := noon

	if got := tr.Update(t0, []notify.Alert{alert("a")}); keys(got) != "a" {
		t.Fatalf("first poll: %q", keys(got))
	}
	for i := 1; i <= 5; i++ { // same alert on every poll must not repeat
		if got := tr.Update(t0.Add(time.Duration(i)*10*time.Minute), []notify.Alert{alert("a")}); len(got) != 0 {
			t.Fatalf("poll %d re-sent %q", i, keys(got))
		}
	}
	if got := tr.Update(t0.Add(61*time.Minute), []notify.Alert{alert("a")}); keys(got) != "a" {
		t.Errorf("after cooldown should re-notify, got %q", keys(got))
	}
	if got := tr.Update(t0.Add(62*time.Minute), []notify.Alert{alert("a")}); len(got) != 0 {
		t.Errorf("cooldown restarts after re-notify, got %q", keys(got))
	}
}

func TestTrackerAnnouncesResolution(t *testing.T) {
	tr := NewTracker(time.Hour)
	tr.Update(noon, []notify.Alert{alert("a"), alert("b")})
	got := tr.Update(noon.Add(time.Minute), []notify.Alert{alert("b")})
	if len(got) != 1 || got[0].Key != "a" || !got[0].Resolved || !strings.HasPrefix(got[0].Title, "Resolved:") || got[0].Severity != notify.SeverityInfo {
		t.Fatalf("got %+v", got)
	}
	if got := tr.Update(noon.Add(2*time.Minute), []notify.Alert{alert("b")}); len(got) != 0 {
		t.Errorf("resolution must be sent once: %v", got)
	}
	// The condition returning later is a fresh alert.
	if got := tr.Update(noon.Add(3*time.Minute), []notify.Alert{alert("a"), alert("b")}); keys(got) != "a" {
		t.Errorf("recurrence: %q", keys(got))
	}
}

func TestTrackerMarkUnsentRetriesNextPoll(t *testing.T) {
	tr := NewTracker(time.Hour)
	tr.Update(noon, []notify.Alert{alert("a")})
	tr.MarkUnsent("a")
	tr.MarkUnsent("never-seen") // must not panic or create state
	if got := tr.Update(noon.Add(time.Minute), []notify.Alert{alert("a")}); keys(got) != "a" {
		t.Errorf("failed delivery should retry, got %q", keys(got))
	}
}

func TestTrackerNoAlertsNoOutput(t *testing.T) {
	if got := NewTracker(time.Hour).Update(noon, nil); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestOpenAlarmSeverityMapping(t *testing.T) {
	tests := map[int]string{1: notify.SeverityCritical, 2: notify.SeverityCritical, 3: notify.SeverityWarning}
	for sev, want := range tests {
		got := OpenAlarmRule{}.Evaluate(State{Alarms: []Alarm{{ID: "x", Severity: sev}}})
		if len(got) != 1 || got[0].Severity != want {
			t.Errorf("severity %d: %+v, want %s", sev, got, want)
		}
	}
	if got := SeverityName(3); got != "warning" {
		t.Errorf("SeverityName(3) = %q", got)
	}
}
