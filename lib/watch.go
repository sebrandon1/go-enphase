package lib

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sebrandon1/go-enphase/lib/notify"
)

// ruleTokenExpiring names the token-expiry rule and its alert key.
const ruleTokenExpiring = "token-expiring"

// Alarm severity codes from the v4 API (1 fatal ... 6 none).
const (
	severityError = 2
	severityInfo  = 4
)

// State is a snapshot of everything the watch rules can look at. Fields that
// could not be collected are left zero and the matching rule stays quiet
// rather than guessing.
type State struct {
	Now    time.Time
	Alarms []Alarm
	// EventTypes maps an event type ID to its catalog entry for descriptions.
	EventTypes map[int]EventType
	Summary    *SystemSummary
	// EnvoyChecked is true when the local Envoy was probed; EnvoyErr is the failure.
	EnvoyChecked bool
	EnvoyErr     error
	// EnvoyTokenExpiry is the Envoy JWT expiry; zero when unknown.
	EnvoyTokenExpiry time.Time
}

// RuleConfig tunes the built-in rules.
type RuleConfig struct {
	// DaylightStartHour and DaylightEndHour bound the local-time window in which
	// zero production is suspicious (default 10 to 15).
	DaylightStartHour, DaylightEndHour int
	// StaleAfter is how old last_report_at may be (default 60 minutes).
	StaleAfter time.Duration
	// TokenWarnWindow is how far ahead to warn about token expiry (default 14 days).
	TokenWarnWindow time.Duration
}

// DefaultRuleConfig returns the documented defaults.
func DefaultRuleConfig() RuleConfig {
	return RuleConfig{DaylightStartHour: 10, DaylightEndHour: 15, StaleAfter: time.Hour, TokenWarnWindow: 14 * 24 * time.Hour}
}

// Rule evaluates a State and returns the alerts that currently apply.
type Rule interface {
	Name() string
	Evaluate(s State) []notify.Alert
}

// DefaultRules returns every built-in rule.
func DefaultRules(cfg RuleConfig) []Rule {
	return []Rule{OpenAlarmRule{}, ZeroProductionRule{cfg}, EnvoyUnreachableRule{}, StaleReportRule{cfg}, TokenExpiringRule{cfg}}
}

// RuleByName returns the named built-in rules, for enabling a subset.
func RuleByName(cfg RuleConfig, names []string) ([]Rule, error) {
	all := map[string]Rule{}
	for _, r := range DefaultRules(cfg) {
		all[r.Name()] = r
	}
	var out []Rule
	for _, n := range names {
		r, ok := all[n]
		if !ok {
			return nil, fmt.Errorf("unknown rule %q (available: %v)", n, RuleNames())
		}
		out = append(out, r)
	}
	return out, nil
}

// RuleNames lists the built-in rule names.
func RuleNames() []string {
	var names []string
	for _, r := range DefaultRules(DefaultRuleConfig()) {
		names = append(names, r.Name())
	}
	sort.Strings(names)
	return names
}

// OpenAlarmRule raises one alert per open alarm, enriched from the event catalog.
type OpenAlarmRule struct{}

// Name implements Rule.
func (OpenAlarmRule) Name() string { return "open-alarm" }

// Evaluate implements Rule. Alarms of severity info or lower are ignored.
func (OpenAlarmRule) Evaluate(s State) []notify.Alert {
	var out []notify.Alert
	for _, a := range s.Alarms {
		if a.Severity >= severityInfo {
			continue
		}
		name, action := describeType(a.EventTypeID, s.EventTypes)
		msg := name
		if serials := AlarmSerials(a); len(serials) > 0 {
			msg += " (device " + strings.Join(serials, ", ") + ")"
		}
		if action != "" {
			msg += ". Recommended: " + action
		}
		sev := notify.SeverityWarning
		if a.Severity <= severityError {
			sev = notify.SeverityCritical
		}
		out = append(out, notify.Alert{
			Key: "open-alarm:" + a.ID, Severity: sev,
			Title: "Enphase alarm: " + name, Message: msg,
		})
	}
	return out
}

// ZeroProductionRule fires when the system reports no power inside the daylight window.
type ZeroProductionRule struct{ Cfg RuleConfig }

// Name implements Rule.
func (ZeroProductionRule) Name() string { return "zero-production" }

// Evaluate implements Rule.
func (r ZeroProductionRule) Evaluate(s State) []notify.Alert {
	if s.Summary == nil || s.Summary.CurrentPower > 0 {
		return nil
	}
	h := s.Now.Hour()
	if h < r.Cfg.DaylightStartHour || h >= r.Cfg.DaylightEndHour {
		return nil
	}
	return []notify.Alert{{
		Key: "zero-production", Severity: notify.SeverityWarning, Title: "No solar production",
		Message: fmt.Sprintf("System is producing 0 W at %s, inside the %02d:00-%02d:00 daylight window.", s.Now.Format("15:04"), r.Cfg.DaylightStartHour, r.Cfg.DaylightEndHour),
	}}
}

// EnvoyUnreachableRule fires when a checked local Envoy did not answer.
type EnvoyUnreachableRule struct{}

// Name implements Rule.
func (EnvoyUnreachableRule) Name() string { return "envoy-unreachable" }

// Evaluate implements Rule.
func (EnvoyUnreachableRule) Evaluate(s State) []notify.Alert {
	if !s.EnvoyChecked || s.EnvoyErr == nil {
		return nil
	}
	return []notify.Alert{{
		Key: "envoy-unreachable", Severity: notify.SeverityWarning, Title: "Envoy unreachable",
		Message: "The local Envoy did not respond: " + s.EnvoyErr.Error(),
	}}
}

// StaleReportRule fires when the system has not reported for too long.
type StaleReportRule struct{ Cfg RuleConfig }

// Name implements Rule.
func (StaleReportRule) Name() string { return "stale-report" }

// Evaluate implements Rule.
func (r StaleReportRule) Evaluate(s State) []notify.Alert {
	if s.Summary == nil || s.Summary.LastReportAt == 0 {
		return nil
	}
	age := s.Now.Sub(time.Unix(s.Summary.LastReportAt, 0))
	if age <= r.Cfg.StaleAfter {
		return nil
	}
	return []notify.Alert{{
		Key: "stale-report", Severity: notify.SeverityWarning, Title: "System stopped reporting",
		Message: fmt.Sprintf("Last report was %s ago (limit %s).", age.Round(time.Minute), r.Cfg.StaleAfter),
	}}
}

// TokenExpiringRule fires when the Envoy JWT is expired or close to expiring.
type TokenExpiringRule struct{ Cfg RuleConfig }

// Name implements Rule.
func (TokenExpiringRule) Name() string { return ruleTokenExpiring }

// Evaluate implements Rule.
func (r TokenExpiringRule) Evaluate(s State) []notify.Alert {
	if s.EnvoyTokenExpiry.IsZero() {
		return nil
	}
	left := s.EnvoyTokenExpiry.Sub(s.Now)
	switch {
	case left <= 0:
		return []notify.Alert{{Key: ruleTokenExpiring, Severity: notify.SeverityCritical, Title: "Envoy token expired",
			Message: "The Envoy JWT has expired; local access will fail. Run: go-enphase auth envoy-token"}}
	case left <= r.Cfg.TokenWarnWindow:
		return []notify.Alert{{Key: ruleTokenExpiring, Severity: notify.SeverityWarning, Title: "Envoy token expiring",
			Message: fmt.Sprintf("The Envoy JWT expires in %d days. Run: go-enphase auth envoy-token", int(left.Hours()/24))}}
	}
	return nil
}

// Evaluate runs every rule and returns the combined alerts.
func Evaluate(rules []Rule, s State) []notify.Alert {
	var out []notify.Alert
	for _, r := range rules {
		out = append(out, r.Evaluate(s)...)
	}
	return out
}

// Tracker de-duplicates alerts across polls: an alert is announced when it
// first appears, again only after the cooldown, and a resolution is announced
// when it clears.
type Tracker struct {
	Cooldown time.Duration
	active   map[string]trackedAlert
}

type trackedAlert struct {
	alert    notify.Alert
	lastSent time.Time
}

// NewTracker returns a Tracker with the given re-notify cooldown.
func NewTracker(cooldown time.Duration) *Tracker {
	return &Tracker{Cooldown: cooldown, active: map[string]trackedAlert{}}
}

// Update takes the alerts firing now and returns what to send: new or
// cooled-down alerts, plus Resolved alerts for conditions that cleared.
func (t *Tracker) Update(now time.Time, firing []notify.Alert) []notify.Alert {
	var send []notify.Alert
	seen := map[string]bool{}
	for _, a := range firing {
		seen[a.Key] = true
		prev, known := t.active[a.Key]
		if !known || now.Sub(prev.lastSent) >= t.Cooldown {
			send = append(send, a)
			t.active[a.Key] = trackedAlert{alert: a, lastSent: now}
		} else {
			t.active[a.Key] = trackedAlert{alert: a, lastSent: prev.lastSent}
		}
	}
	keys := make([]string, 0, len(t.active))
	for k := range t.active {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if seen[k] {
			continue
		}
		prev := t.active[k].alert
		send = append(send, notify.Alert{
			Key: k, Severity: notify.SeverityInfo, Resolved: true,
			Title: "Resolved: " + prev.Title, Message: "The condition has cleared.",
		})
		delete(t.active, k)
	}
	return send
}

// MarkUnsent makes the next Update re-announce key, for when delivery failed.
func (t *Tracker) MarkUnsent(key string) {
	if a, ok := t.active[key]; ok {
		a.lastSent = time.Time{}
		t.active[key] = a
	}
}
