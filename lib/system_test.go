package lib

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListSystemsSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/systems" {
			t.Errorf("Expected path /api/v4/systems, got %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"systems":[{"system_id":123,"name":"My System","status":"normal"}]}`))
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	systems, err := client.ListSystems()
	if err != nil {
		t.Fatalf("ListSystems failed: %v", err)
	}

	if len(systems) != 1 {
		t.Fatalf("Expected 1 system, got %d", len(systems))
	}
	if systems[0].SystemID != 123 {
		t.Errorf("Expected SystemID 123, got %d", systems[0].SystemID)
	}
	if systems[0].Name != "My System" {
		t.Errorf("Expected name 'My System', got '%s'", systems[0].Name)
	}
}

func TestListSystemsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListSystems()
	if err == nil {
		t.Error("Expected error for 401, got nil")
	}
}

func TestListSystemsInvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`not json`))
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListSystems()
	if err == nil {
		t.Error("Expected error for invalid JSON, got nil")
	}
}

func TestListSystemsBadURL(t *testing.T) {
	originalURL := CloudBaseURL
	CloudBaseURL = "://bad"
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListSystems()
	if err == nil {
		t.Error("Expected error for bad URL, got nil")
	}
}

func TestGetSystemSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/systems/123" {
			t.Errorf("Expected path /api/v4/systems/123, got %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"system_id":123,"name":"Test System"}`))
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	system, err := client.GetSystem("123")
	if err != nil {
		t.Fatalf("GetSystem failed: %v", err)
	}

	if system.Name != "Test System" {
		t.Errorf("Expected 'Test System', got '%s'", system.Name)
	}
}

func TestGetSystemSummarySuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/systems/123/summary" {
			t.Errorf("Expected path /api/v4/systems/123/summary, got %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"system_id":123,"current_power":5000,"energy_today":25000}`))
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	summary, err := client.GetSystemSummary("123")
	if err != nil {
		t.Fatalf("GetSystemSummary failed: %v", err)
	}

	if summary.CurrentPower != 5000 {
		t.Errorf("Expected CurrentPower 5000, got %d", summary.CurrentPower)
	}
	if summary.EnergyToday != 25000 {
		t.Errorf("Expected EnergyToday 25000, got %d", summary.EnergyToday)
	}
}

func TestListDevicesSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/systems/123/devices" {
			t.Errorf("Expected path /api/v4/systems/123/devices, got %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"micro_inverters":[{"id":1,"serial_number":"SN001","model":"IQ8"}]}`))
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	devices, err := client.ListDevices("123")
	if err != nil {
		t.Fatalf("ListDevices failed: %v", err)
	}

	if len(devices) != 1 {
		t.Fatalf("Expected 1 device, got %d", len(devices))
	}
	if devices[0].SerialNumber != "SN001" {
		t.Errorf("Expected serial 'SN001', got '%s'", devices[0].SerialNumber)
	}
	if devices[0].Type != DeviceTypeMicroInverter {
		t.Errorf("Expected type %q, got %q", DeviceTypeMicroInverter, devices[0].Type)
	}
}

func TestListDevicesAllTypes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{
			"micro_inverters":[{"id":1,"serial_number":"MI1"}],
			"gateways":[{"id":2,"serial_number":"GW1"}],
			"meters":[{"id":3,"serial_number":"ME1"}],
			"q_relays":[{"id":4,"serial_number":"QR1"}],
			"ac_batteries":[{"id":5,"serial_number":"AB1"}],
			"encharges":[{"id":6,"serial_number":"EN1"}],
			"enpowers":[{"id":7,"serial_number":"EP1"}]
		}`))
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	devices, err := client.ListDevices("123")
	if err != nil {
		t.Fatalf("ListDevices failed: %v", err)
	}

	want := []string{
		DeviceTypeMicroInverter, DeviceTypeGateway, DeviceTypeMeter, DeviceTypeQRelay,
		DeviceTypeACBattery, DeviceTypeEncharge, DeviceTypeEnpower,
	}
	if len(devices) != len(want) {
		t.Fatalf("Expected %d devices, got %d", len(want), len(devices))
	}
	for i, typ := range want {
		if devices[i].Type != typ {
			t.Errorf("device %d: expected type %q, got %q", i, typ, devices[i].Type)
		}
	}
}

func TestListDevicesError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListDevices("999")
	if err == nil {
		t.Error("Expected error for 404, got nil")
	}
}

func TestListDevicesBadURL(t *testing.T) {
	originalURL := CloudBaseURL
	CloudBaseURL = "://bad"
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListDevices("123")
	if err == nil {
		t.Error("Expected error for bad URL, got nil")
	}
}

func TestListDevicesInvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`not json`))
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListDevices("123")
	if err == nil {
		t.Error("Expected error for invalid JSON, got nil")
	}
}

func TestGetSystemError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.GetSystem("999")
	if err == nil {
		t.Error("Expected error for 404, got nil")
	}
}

func TestGetSystemSummaryError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	originalURL := CloudBaseURL
	CloudBaseURL = server.URL
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.GetSystemSummary("123")
	if err == nil {
		t.Error("Expected error for 401, got nil")
	}
}

func TestGetSystemInvalidID(t *testing.T) {
	client, _ := NewClient("key", "token")
	_, err := client.GetSystem("123/../token")
	if err == nil {
		t.Error("Expected error for invalid system ID, got nil")
	}
}

func TestGetSystemSummaryInvalidID(t *testing.T) {
	client, _ := NewClient("key", "token")
	_, err := client.GetSystemSummary("../etc/passwd")
	if err == nil {
		t.Error("Expected error for invalid system ID, got nil")
	}
}

func TestListDevicesInvalidID(t *testing.T) {
	client, _ := NewClient("key", "token")
	_, err := client.ListDevices("")
	if err == nil {
		t.Error("Expected error for empty system ID, got nil")
	}
}

func TestListSystemsConnectionRefused(t *testing.T) {
	originalURL := CloudBaseURL
	CloudBaseURL = "http://localhost:1"
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListSystems()
	if err == nil {
		t.Error("Expected error for connection refused, got nil")
	}
}

func TestListDevicesConnectionRefused(t *testing.T) {
	originalURL := CloudBaseURL
	CloudBaseURL = "http://localhost:1"
	defer func() { CloudBaseURL = originalURL }()

	client, _ := NewClient("key", "token")
	_, err := client.ListDevices("123")
	if err == nil {
		t.Error("Expected error for connection refused, got nil")
	}
}

func TestGetLatestTelemetry(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		status  int
		wantErr bool
		check   func(*testing.T, *LatestTelemetry)
	}{
		{"ok", telemetryBody, http.StatusOK, false, func(t *testing.T, lt *LatestTelemetry) {
			if lt.SystemID != 1 || len(lt.Devices["meters"]) != 1 {
				t.Errorf("unexpected: %+v", lt)
			}
		}},
		{"unknown fields tolerated", `{"system_id":2,"future":{"x":1},"devices":{"new_kind":[{"id":1,"extra":true}]}}`, http.StatusOK, false, func(t *testing.T, lt *LatestTelemetry) {
			if len(lt.Devices["new_kind"]) != 1 {
				t.Errorf("unexpected: %+v", lt)
			}
		}},
		{"no devices", `{"system_id":3}`, http.StatusOK, false, nil},
		{"server error", `{}`, http.StatusBadRequest, true, nil},
		{"bad json", `{`, http.StatusOK, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/systems/1/latest_telemetry" {
					t.Errorf("path = %s", r.URL.Path)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			orig := CloudBaseURL
			CloudBaseURL = srv.URL
			defer func() { CloudBaseURL = orig }()
			c, _ := NewClient("k", "t")
			got, err := c.GetLatestTelemetry("1")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.check != nil {
				tt.check(t, got)
			}
		})
	}
}

func TestGetLatestTelemetryInvalidSystemID(t *testing.T) {
	c, _ := NewClient("k", "t")
	if _, err := c.GetLatestTelemetry("../x"); err == nil {
		t.Error("expected validation error")
	}
}

func TestFormatLatestTelemetry(t *testing.T) {
	lt := &LatestTelemetry{SystemID: 9, Devices: map[string][]TelemetryDevice{
		"meters":    {{ID: 1, Name: "Production", Power: 1500, LastReportAt: 1700000000}},
		"encharges": {{ID: 2, Power: -300, OperationalMode: "Charging"}},
	}}
	out := FormatLatestTelemetry(lt)
	for _, want := range []string{"(9)", "Production", "1500.0 W", "#2", "-300.0 W", "Charging"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "encharges") > strings.Index(out, "meters") {
		t.Error("groups should be sorted alphabetically")
	}
	if !strings.Contains(FormatLatestTelemetry(&LatestTelemetry{}), "No telemetry") {
		t.Error("empty telemetry should say so")
	}
}
