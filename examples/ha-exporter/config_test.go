package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfigFile(t *testing.T, dir string, cfg map[string]any) string {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadConfigBasic(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{
		"api_key":      "testkey",
		"access_token": "testtoken",
		"system_id":    "12345",
	})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.APIKey != "testkey" {
		t.Errorf("Expected api_key 'testkey', got %q", cfg.APIKey)
	}
	if cfg.AccessToken != "testtoken" {
		t.Errorf("Expected access_token 'testtoken', got %q", cfg.AccessToken)
	}
	if cfg.SystemID != "12345" {
		t.Errorf("Expected system_id '12345', got %q", cfg.SystemID)
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{
		"api_key":      "k",
		"access_token": "t",
	})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.MetricsAddr != ":9090" {
		t.Errorf("Expected default MetricsAddr ':9090', got %q", cfg.MetricsAddr)
	}
	if cfg.PollInterval != "30s" {
		t.Errorf("Expected default PollInterval '30s', got %q", cfg.PollInterval)
	}
	if cfg.CloudPollInterval != "15m" {
		t.Errorf("Expected default CloudPollInterval '15m', got %q", cfg.CloudPollInterval)
	}
	if cfg.MQTTTopicPrefix != "homeassistant" {
		t.Errorf("Expected default MQTTTopicPrefix 'homeassistant', got %q", cfg.MQTTTopicPrefix)
	}
}

func TestLoadConfigWithRefreshCredentials(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{
		"api_key":       "k",
		"access_token":  "t",
		"refresh_token": "r",
		"client_id":     "cid",
		"client_secret": "csec",
	})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.RefreshToken != "r" {
		t.Errorf("Expected refresh_token 'r', got %q", cfg.RefreshToken)
	}
	if cfg.ClientID != "cid" {
		t.Errorf("Expected client_id 'cid', got %q", cfg.ClientID)
	}
	if cfg.ClientSecret != "csec" {
		t.Errorf("Expected client_secret 'csec', got %q", cfg.ClientSecret)
	}
}

func TestLoadConfigOverridesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{
		"api_key":             "k",
		"access_token":        "t",
		"metrics_addr":        ":8080",
		"poll_interval":       "60s",
		"cloud_poll_interval": "1h",
		"mqtt_topic_prefix":   "myprefix",
	})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.MetricsAddr != ":8080" {
		t.Errorf("Expected MetricsAddr ':8080', got %q", cfg.MetricsAddr)
	}
	if cfg.PollInterval != "60s" {
		t.Errorf("Expected PollInterval '60s', got %q", cfg.PollInterval)
	}
	if cfg.CloudPollInterval != "1h" {
		t.Errorf("Expected CloudPollInterval '1h', got %q", cfg.CloudPollInterval)
	}
	if cfg.MQTTTopicPrefix != "myprefix" {
		t.Errorf("Expected MQTTTopicPrefix 'myprefix', got %q", cfg.MQTTTopicPrefix)
	}
}

func TestMQTTClientIDDefaultsToSerial(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{
		"api_key":      "k",
		"envoy_serial": "SN12345",
	})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.MQTTClientID != "go-enphase-SN12345" {
		t.Errorf("MQTTClientID = %q, want %q", cfg.MQTTClientID, "go-enphase-SN12345")
	}
}

func TestMQTTClientIDDefaultsToRandom(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{"api_key": "k"})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.MQTTClientID == "" {
		t.Error("MQTTClientID should not be empty when serial is unset")
	}
	if len(cfg.MQTTClientID) < len("go-enphase-") {
		t.Errorf("MQTTClientID too short: %q", cfg.MQTTClientID)
	}
}

func TestMQTTClientIDExplicit(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{
		"api_key":        "k",
		"mqtt_client_id": "my-custom-id",
	})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.MQTTClientID != "my-custom-id" {
		t.Errorf("MQTTClientID = %q, want %q", cfg.MQTTClientID, "my-custom-id")
	}
}

func TestLoadConfigWorldReadableSucceeds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	data, _ := json.Marshal(map[string]any{"api_key": "k", "access_token": "t"})
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	// LoadConfig should succeed (warning only, no error) on relaxed permissions.
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.APIKey != "k" {
		t.Errorf("APIKey = %q, want %q", cfg.APIKey, "k")
	}
}

func TestLoadConfigMissingFile(t *testing.T) {
	_, err := LoadConfig("/nonexistent/path/config.json")
	if err == nil {
		t.Error("Expected error for missing file, got nil")
	}
}

func TestLoadConfigInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("not json"), 0600); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, err := LoadConfig(path)
	if err == nil {
		t.Error("Expected error for invalid JSON, got nil")
	}
}

func TestSaveTokens(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigFile(t, dir, map[string]any{
		"api_key":       "k",
		"access_token":  "old-access",
		"refresh_token": "old-refresh",
		"system_id":     "42",
	})

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	if err := cfg.SaveTokens(path, "new-access", "new-refresh"); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}

	// In-memory state updated.
	if cfg.AccessToken != "new-access" {
		t.Errorf("in-memory AccessToken = %q, want %q", cfg.AccessToken, "new-access")
	}
	if cfg.RefreshToken != "new-refresh" {
		t.Errorf("in-memory RefreshToken = %q, want %q", cfg.RefreshToken, "new-refresh")
	}

	// File persisted with new tokens; unrelated fields must survive the rewrite.
	reloaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig after SaveTokens: %v", err)
	}
	if reloaded.AccessToken != "new-access" {
		t.Errorf("file AccessToken = %q, want %q", reloaded.AccessToken, "new-access")
	}
	if reloaded.RefreshToken != "new-refresh" {
		t.Errorf("file RefreshToken = %q, want %q", reloaded.RefreshToken, "new-refresh")
	}
	if reloaded.APIKey != "k" {
		t.Errorf("file APIKey = %q, want %q", reloaded.APIKey, "k")
	}
	if reloaded.SystemID != "42" {
		t.Errorf("file SystemID = %q, want %q", reloaded.SystemID, "42")
	}

	// No leftover tmp file.
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Error("tmp file still exists after SaveTokens")
	}

	// File written with restricted permissions.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("file mode = %o, want 0600", info.Mode().Perm())
	}
}

func TestSaveTokensBadPath(t *testing.T) {
	cfg := &Config{APIKey: "k", AccessToken: "old", RefreshToken: "oldr"}
	err := cfg.SaveTokens("/nonexistent/dir/config.json", "new", "newr")
	if err == nil {
		t.Error("expected error writing to nonexistent path, got nil")
	}
	// In-memory state must not be updated when the file write fails.
	if cfg.AccessToken != "old" {
		t.Errorf("AccessToken mutated on error: got %q, want %q", cfg.AccessToken, "old")
	}
	if cfg.RefreshToken != "oldr" {
		t.Errorf("RefreshToken mutated on error: got %q, want %q", cfg.RefreshToken, "oldr")
	}
}

func TestParseCloudPollInterval(t *testing.T) {
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"15m", 15 * time.Minute, false},
		{"90s", 90 * time.Second, false},
		{"", 0, false},
		{"soon", 0, true},
		{"0s", 0, true},
		{"-5m", 0, true},
	}
	for _, tt := range tests {
		got, err := parseCloudPollInterval(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("parseCloudPollInterval(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			continue
		}
		if got != tt.want {
			t.Errorf("parseCloudPollInterval(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
