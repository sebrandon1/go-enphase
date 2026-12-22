package lib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")

	content := `ENPHASE_API_KEY=test-key
ENPHASE_ACCESS_TOKEN=test-token
ENPHASE_SYSTEM_ID=12345
ENPHASE_RATE_PER_KWH=0.12
# This is a comment
ENPHASE_CLIENT_ID=client-id
ENPHASE_CLIENT_SECRET=client-secret
ENPHASE_REFRESH_TOKEN=refresh-token
ENPHASE_TIMEZONE=America/Chicago
`
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.APIKey != "test-key" {
		t.Errorf("Expected APIKey 'test-key', got %q", cfg.APIKey)
	}
	if cfg.SystemID != "12345" {
		t.Errorf("Expected SystemID '12345', got %q", cfg.SystemID)
	}
	if cfg.RatePerKWh != "0.12" {
		t.Errorf("Expected RatePerKWh '0.12', got %q", cfg.RatePerKWh)
	}
	if cfg.Timezone != "America/Chicago" {
		t.Errorf("Expected Timezone 'America/Chicago', got %q", cfg.Timezone)
	}
}

func TestLoadConfigMissingFile(t *testing.T) {
	_, err := LoadConfig("/nonexistent/path/config")
	if err == nil {
		t.Error("Expected error for missing config file")
	}
}

func TestSaveTokens(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")

	content := `ENPHASE_API_KEY=test-key
ENPHASE_ACCESS_TOKEN=old-token
ENPHASE_REFRESH_TOKEN=old-refresh
ENPHASE_SYSTEM_ID=12345
`
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{Path: configPath}
	if err := cfg.SaveTokens("new-token", "new-refresh"); err != nil {
		t.Fatalf("SaveTokens failed: %v", err)
	}

	updated, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig after save failed: %v", err)
	}

	if updated.AccessToken != "new-token" {
		t.Errorf("Expected AccessToken 'new-token', got %q", updated.AccessToken)
	}
	if updated.RefreshToken != "new-refresh" {
		t.Errorf("Expected RefreshToken 'new-refresh', got %q", updated.RefreshToken)
	}
	if updated.APIKey != "test-key" {
		t.Errorf("Expected APIKey preserved as 'test-key', got %q", updated.APIKey)
	}
	if updated.SystemID != "12345" {
		t.Errorf("Expected SystemID preserved as '12345', got %q", updated.SystemID)
	}
}

func TestSaveTokensAtomic(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")

	if err := os.WriteFile(configPath, []byte("ENPHASE_API_KEY=k\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{Path: configPath}
	if err := cfg.SaveTokens("tok", "ref"); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}

	// No tmp file left behind.
	if _, err := os.Stat(configPath + ".tmp"); !os.IsNotExist(err) {
		t.Error("tmp file still present after SaveTokens")
	}

	// File has restricted permissions.
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("file mode = %04o, want 0600", info.Mode().Perm())
	}
}

func TestSaveTokensMissingFile(t *testing.T) {
	cfg := &Config{Path: "/nonexistent/dir/config"}
	err := cfg.SaveTokens("tok", "ref")
	if err == nil {
		t.Error("expected error for missing config file, got nil")
	}
}

func TestSaveTokensAppendsNew(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")

	content := `ENPHASE_API_KEY=test-key
`
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{Path: configPath}
	if err := cfg.SaveTokens("new-token", "new-refresh"); err != nil {
		t.Fatalf("SaveTokens failed: %v", err)
	}

	updated, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig after save failed: %v", err)
	}

	if updated.AccessToken != "new-token" {
		t.Errorf("Expected AccessToken 'new-token', got %q", updated.AccessToken)
	}
	if updated.RefreshToken != "new-refresh" {
		t.Errorf("Expected RefreshToken 'new-refresh', got %q", updated.RefreshToken)
	}
}

func TestSaveEnvoyCreatesAndPreservesConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	cfg := &Config{Path: path}

	// Creates the file when absent.
	if err := cfg.SaveEnvoy("192.168.1.9", "SN000000"); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil || loaded.EnvoyIP != "192.168.1.9" || loaded.EnvoySerial != "SN000000" {
		t.Fatalf("loaded=%+v err=%v", loaded, err)
	}

	// Preserves unrelated lines and does not blank the serial when none is given.
	if err := os.WriteFile(path, []byte("# keep\nENPHASE_API_KEY=k\nENPHASE_ENVOY_SERIAL=OLD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveEnvoy("10.0.0.2", ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	for _, want := range []string{"# keep", "ENPHASE_API_KEY=k", "ENPHASE_ENVOY_SERIAL=OLD", "ENPHASE_ENVOY_IP=10.0.0.2"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config missing %q:\n%s", want, b)
		}
	}
}

func TestLoadConfigNotifyKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	body := "ENPHASE_NOTIFY_WEBHOOK_URL=http://w\nENPHASE_NOTIFY_NTFY_URL=http://n\nENPHASE_NOTIFY_NTFY_TOKEN=tk\nENPHASE_NOTIFY_SLACK_URL=http://s\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NotifyWebhookURL != "http://w" || cfg.NotifyNtfyURL != "http://n" || cfg.NotifyNtfyToken != "tk" || cfg.NotifySlackURL != "http://s" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadConfigKeepsUnknownKeysInVars(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("ENPHASE_INFLUX_URL=http://i\nENPHASE_OTLP_TOKEN=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Vars["ENPHASE_INFLUX_URL"] != "http://i" || cfg.Vars["ENPHASE_OTLP_TOKEN"] != "secret" || cfg.Vars["MISSING"] != "" {
		t.Errorf("vars = %v", cfg.Vars)
	}
}
