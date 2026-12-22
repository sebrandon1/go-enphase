package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockcloud"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

const sysID = "1234567"

var fixedNow = time.Date(2023, 11, 15, 12, 0, 0, 0, time.UTC)

// fixture builds a server wired to the mock cloud and mock Envoy.
func fixture(t *testing.T, withEnvoy bool, mutate func(*Options)) *Server {
	t.Helper()
	cloud := mockcloud.NewServer()
	t.Cleanup(cloud.Close)
	orig := lib.CloudBaseURL
	lib.CloudBaseURL = cloud.URL
	t.Cleanup(func() { lib.CloudBaseURL = orig })
	c, err := lib.NewClient("key", "token")
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Cloud: c, SystemID: sysID, Rate: 0.12, Now: func() time.Time { return fixedNow }}
	if withEnvoy {
		env := mockenvoy.NewServer()
		t.Cleanup(env.Close)
		o.Envoy = &lib.Client{EnvoyIP: env.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: env.HTTPClient()}
	}
	if mutate != nil {
		mutate(&o)
	}
	s := NewServer("go-enphase", "test", NewRedactor(false, "key", "token"))
	RegisterTools(s, o)
	return s
}

func call(t *testing.T, s *Server, tool string, args map[string]any) (text string, structured map[string]any, isErr bool) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"name": tool, "arguments": args})
	res, rerr := s.call(context.Background(), b)
	if rerr != nil {
		t.Fatalf("%s: protocol error %v", tool, rerr)
	}
	m := res.(map[string]any)
	isErr, _ = m["isError"].(bool)
	text = m["content"].([]map[string]any)[0]["text"].(string)
	structured, _ = m["structuredContent"].(map[string]any)
	return
}

func TestToolRegistrationDependsOnCredentials(t *testing.T) {
	cloudOnly := strings.Join(fixture(t, false, nil).ToolNames(), ",")
	if strings.Contains(cloudOnly, "envoy_") {
		t.Errorf("envoy tools advertised without an Envoy: %s", cloudOnly)
	}
	for _, want := range []string{"list_systems", "get_summary", "get_devices", "energy_lifetime", "consumption_lifetime", "alerts", "report_today", "report_week", "report_month", "report_compare"} {
		if !strings.Contains(cloudOnly, want) {
			t.Errorf("missing %s in %s", want, cloudOnly)
		}
	}
	both := fixture(t, true, nil).ToolNames()
	if len(both) != len(strings.Split(cloudOnly, ","))+3 {
		t.Errorf("tools with envoy = %v", both)
	}
	envoyOnly := fixture(t, true, func(o *Options) { o.Cloud = nil })
	if got := strings.Join(envoyOnly.ToolNames(), ","); got != "envoy_inverters,envoy_meters,envoy_status" {
		t.Errorf("envoy-only tools = %s", got)
	}
}

func TestCloudToolsReturnTextAndStructuredData(t *testing.T) {
	s := fixture(t, false, nil)
	for _, tool := range []string{"list_systems", "get_summary", "get_devices", "energy_lifetime", "consumption_lifetime", "alerts", "report_today", "report_week", "report_month"} {
		text, data, isErr := call(t, s, tool, nil)
		if isErr || strings.TrimSpace(text) == "" {
			t.Errorf("%s: isErr=%v text=%q", tool, isErr, text)
		}
		if tool != "report_week" && tool != "report_month" && data == nil && tool != "list_systems" && tool != "get_devices" {
			t.Errorf("%s: no structured data", tool)
		}
	}
	text, data, _ := call(t, s, "get_summary", nil)
	if !strings.Contains(text, "4800") && !strings.Contains(text, "720") {
		t.Errorf("summary text = %q", text)
	}
	if data["current_power"] != float64(720) {
		t.Errorf("summary data = %v", data)
	}
	if text, _, _ := call(t, s, "report_compare", map[string]any{"month_a": "2023-09", "month_b": "2023-10"}); !strings.Contains(text, "2023-09") {
		t.Errorf("compare text = %q", text)
	}
}

func TestSystemResolution(t *testing.T) {
	s := fixture(t, false, func(o *Options) { o.SystemID = "" })
	// No default: the first system on the account is used and cached.
	text, _, isErr := call(t, s, "get_summary", nil)
	if isErr || strings.TrimSpace(text) == "" {
		t.Errorf("auto-resolve failed: %q", text)
	}
	// An explicit argument wins, and is validated by the library.
	if _, _, isErr := call(t, s, "get_summary", map[string]any{"system_id": "../etc"}); !isErr {
		t.Error("a malformed system_id must fail")
	}
	if _, _, isErr := call(t, s, "get_summary", map[string]any{"system_id": 5}); !isErr {
		t.Error("non-string system_id must fail")
	}
}

func TestToolArgumentValidation(t *testing.T) {
	s := fixture(t, false, nil)
	bad := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"energy_lifetime", map[string]any{"start_date": "yesterday"}, "YYYY-MM-DD"},
		{"energy_lifetime", map[string]any{"end_date": "2023-13-45"}, "YYYY-MM-DD"},
		{"consumption_lifetime", map[string]any{"start_date": "2023-11-10", "end_date": "2023-11-01"}, "before"},
		{"energy_lifetime", map[string]any{"start_date": 5}, "string"},
		{"report_week", map[string]any{"days": 0}, "between"},
		{"report_week", map[string]any{"days": maxWeekDays + 1}, "between"},
		{"report_week", map[string]any{"days": "7"}, "whole number"},
		{"report_month", map[string]any{"month": "nov"}, ""},
		{"report_compare", map[string]any{"month_a": "2023-09"}, "required"},
		{"report_compare", map[string]any{"month_a": 1, "month_b": "2023-10"}, "string"},
		{"report_compare", map[string]any{"month_a": "2023-09", "month_b": 2}, "string"},
	}
	for _, tt := range bad {
		text, _, isErr := call(t, s, tt.tool, tt.args)
		if !isErr || !strings.Contains(text, tt.want) {
			t.Errorf("%s %v: isErr=%v text=%q, want error containing %q", tt.tool, tt.args, isErr, text, tt.want)
		}
	}
	if _, _, isErr := call(t, s, "report_week", map[string]any{"days": 3}); isErr {
		t.Error("valid days must succeed")
	}
	if _, _, isErr := call(t, s, "report_month", map[string]any{"month": "2023-10"}); isErr {
		t.Error("explicit month must succeed")
	}
}

func TestEnvoyToolsMaskSerials(t *testing.T) {
	s := fixture(t, true, nil)
	for _, tool := range []string{"envoy_status", "envoy_inverters", "envoy_meters"} {
		text, data, isErr := call(t, s, tool, nil)
		if isErr || text == "" {
			t.Errorf("%s: isErr=%v text=%q", tool, isErr, text)
		}
		_ = data
	}
	text, _, _ := call(t, s, "envoy_inverters", nil)
	if strings.Contains(text, "SN000001") || !strings.Contains(text, "****0001") {
		t.Errorf("serials must be masked to the last four characters:\n%s", text)
	}
	b, _ := json.Marshal(mustStructured(t, s, "envoy_inverters"))
	if strings.Contains(string(b), "SN000001") {
		t.Errorf("serial leaked in structured content: %s", b)
	}

	exposed := fixture(t, true, nil)
	exposed.Redactor = NewRedactor(true)
	if text, _, _ := call(t, exposed, "envoy_inverters", nil); !strings.Contains(text, "SN000001") {
		t.Errorf("--expose-serials should return full serials:\n%s", text)
	}
}

func mustStructured(t *testing.T, s *Server, tool string) any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"name": tool})
	res, _ := s.call(context.Background(), b)
	return res.(map[string]any)["structuredContent"]
}

// No tool result may contain the credentials the clients hold.
func TestNoSecretsInAnyToolResult(t *testing.T) {
	s := fixture(t, true, nil)
	secrets := []string{"key", "token", mockenvoy.ThrowawayJWT()}
	for _, name := range s.ToolNames() {
		text, data, _ := call(t, s, name, map[string]any{"month_a": "2023-09", "month_b": "2023-10"})
		b, _ := json.Marshal(data)
		for _, sec := range secrets[2:] { // "key"/"token" are too short to match safely in prose
			if strings.Contains(text+string(b), sec) {
				t.Errorf("%s leaked a credential", name)
			}
		}
	}
	// An upstream error that echoes a credential is scrubbed.
	s.Redactor = NewRedactor(false, "key-secret-1")
	s.Register(Tool{Name: "leaky", Handler: func(context.Context, Args) (Result, error) {
		return Result{}, errors.New("GET /x?key=key-secret-1 failed")
	}})
	if text, _, isErr := call(t, s, "leaky", nil); !isErr || strings.Contains(text, "key-secret-1") {
		t.Errorf("error text leaked: %q", text)
	}
}

func TestUpstreamFailureBecomesToolError(t *testing.T) {
	s := fixture(t, false, nil)
	lib.CloudBaseURL = "http://127.0.0.1:1"
	for _, tool := range []string{"list_systems", "get_summary", "get_devices", "energy_lifetime", "consumption_lifetime", "alerts", "report_today", "report_week", "report_month", "report_compare"} {
		_, _, isErr := call(t, s, tool, map[string]any{"month_a": "2023-09", "month_b": "2023-10"})
		if !isErr {
			t.Errorf("%s: unreachable API must surface as isError", tool)
		}
	}
}

func TestAlertsToolReportsOpenItemsWithRecommendedAction(t *testing.T) {
	s := fixture(t, false, nil)
	text, data, isErr := call(t, s, "alerts", nil)
	if isErr {
		t.Fatalf("alerts failed: %q", text)
	}
	for _, want := range []string{"Open Alarms", "Open Events", "Microinverter not reporting", "Check the power line connection"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if len(data["alarms"].([]any)) != 1 || len(data["events"].([]any)) != 1 {
		t.Errorf("data = %v", data)
	}
	// Serial numbers never reach the assistant.
	b, _ := json.Marshal(data)
	if strings.Contains(text+string(b), "SN000001") {
		t.Error("alerts leaked a device serial number")
	}
}

func TestAlertsToolRejectsBadSystemID(t *testing.T) {
	s := fixture(t, false, nil)
	if _, _, isErr := call(t, s, "alerts", map[string]any{"system_id": "../x"}); !isErr {
		t.Error("a malformed system_id must fail")
	}
}
