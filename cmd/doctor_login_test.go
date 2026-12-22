package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

func TestEnvoyProbeCommandAgainstMock(t *testing.T) {
	useMockEnvoy(t, mockenvoy.NoMeters)
	out, err := runCmd(t, envoyProbeCmd)
	if err != nil || !strings.Contains(out, "/ivp/meters") || !strings.Contains(out, "404") {
		t.Errorf("out=%q err=%v", out, err)
	}
	outputFormat = outputJSON
	out, err = runCmd(t, envoyProbeCmd)
	if err != nil || !json.Valid([]byte(out)) {
		t.Errorf("json out=%q err=%v", out, err)
	}
}

func TestFormatDiscovered(t *testing.T) {
	if out := formatDiscovered(nil); !strings.Contains(out, "No Envoy found") {
		t.Errorf("empty: %q", out)
	}
	out := formatDiscovered([]lib.EnvoyInfo{{Address: "192.168.1.9", Serial: "SN000000", Software: "D8.2.4225"}})
	for _, want := range []string{"Envoys (1)", "192.168.1.9", "SN000000", "D8.2.4225"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestSaveDiscovered(t *testing.T) {
	origCfg, origLoaded := configFile, loadedConfig
	defer func() { configFile, loadedConfig = origCfg, origLoaded }()
	path := filepath.Join(t.TempDir(), "config")
	configFile, loadedConfig = path, nil

	if err := saveDiscovered(nil); err == nil {
		t.Error("zero results must not save")
	}
	two := []lib.EnvoyInfo{{Address: "a"}, {Address: "b"}}
	if err := saveDiscovered(two); err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Errorf("multiple results: %v", err)
	}
	if err := saveDiscovered([]lib.EnvoyInfo{{Address: "10.0.0.7", Serial: "SN000000"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "ENPHASE_ENVOY_IP=10.0.0.7") || !strings.Contains(string(b), "ENPHASE_ENVOY_SERIAL=SN000000") {
		t.Errorf("config:\n%s", b)
	}
}

func withGlobals(t *testing.T) {
	t.Helper()
	oa, oi, ot, os_, oc, ocs, oe := apiKey, envoyIP, envoyToken, envoySerial, configFile, clientSecret, outputFormat
	oacc, orf, ocid, olc := accessToken, refreshToken, clientID, localClient
	t.Cleanup(func() {
		apiKey, envoyIP, envoyToken, envoySerial, configFile, clientSecret, outputFormat = oa, oi, ot, os_, oc, ocs, oe
		accessToken, refreshToken, clientID, localClient = oacc, orf, ocid, olc
	})
}

func TestDoctorCommand(t *testing.T) {
	withGlobals(t)
	srv := mockenvoy.NewServer()
	defer srv.Close()
	localClient = &lib.Client{EnvoyIP: srv.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: srv.HTTPClient()}
	apiKey, accessToken, refreshToken, clientID, clientSecret = "key-SECRET", "acc-SECRET", "ref-SECRET", "cid", "sec-SECRET"
	envoyIP, envoyToken, envoySerial = srv.Host(), mockenvoy.ThrowawayJWT(), "SN000000"
	configFile = filepath.Join(t.TempDir(), "config")
	_ = os.WriteFile(configFile, []byte("x"), 0o600)

	out, err := runCmd(t, doctorCmd)
	if strings.Contains(out, "SECRET") || strings.Contains(out, "eyJ") {
		t.Errorf("doctor output leaks secrets:\n%s", out)
	}
	// The mock's clock is fixed in 2023, so the only acceptable non-pass is a clock WARN; no FAIL.
	if err != nil {
		t.Errorf("unexpected failure: %v\n%s", err, out)
	}
	if !strings.Contains(out, "envoy reachability") {
		t.Errorf("missing checks:\n%s", out)
	}

	outputFormat = outputJSON
	if out, _ := runCmd(t, doctorCmd); !json.Valid([]byte(out)) {
		t.Errorf("json: %q", out)
	}
}

func TestDoctorCommandFailsWhenEnvoyDown(t *testing.T) {
	withGlobals(t)
	localClient = &lib.Client{EnvoyIP: "127.0.0.1:1", HTTPClient: &http.Client{Timeout: time.Second}}
	envoyIP = "127.0.0.1:1"
	configFile = filepath.Join(t.TempDir(), "none")
	_, err := runCmd(t, doctorCmd)
	if err == nil || !strings.Contains(err.Error(), "failures") {
		t.Errorf("err = %v, want a failure exit", err)
	}
}

func TestLoopbackTarget(t *testing.T) {
	tests := []struct {
		in       string
		wantAddr string
		wantPath string
		wantOK   bool
	}{
		{"", "127.0.0.1:0", "/callback", true},
		{"http://127.0.0.1:8123/cb", "127.0.0.1:8123", "/cb", true},
		{"http://localhost:9000", "localhost:9000", "/", true},
		{"http://[::1]:7000/x", "[::1]:7000", "/x", true},
		{"https://127.0.0.1:8123/cb", "", "", false},
		{"http://example.com/cb", "", "", false},
		{"https://api.enphaseenergy.com/oauth/redirect_uri", "", "", false},
		{"://bad", "", "", false},
	}
	for _, tt := range tests {
		addr, path, ok := loopbackTarget(tt.in)
		if addr != tt.wantAddr || path != tt.wantPath || ok != tt.wantOK {
			t.Errorf("loopbackTarget(%q) = %q %q %v", tt.in, addr, path, ok)
		}
	}
}

// syncBuf is a bytes.Buffer safe for a writer goroutine plus a polling reader.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func fakeDeps(out *syncBuf, in string) (loginDeps, *struct{ code, redirect, at, rt string }) {
	got := &struct{ code, redirect, at, rt string }{}
	return loginDeps{
		clientID: "cid", in: strings.NewReader(in), out: out,
		exchange: func(_ context.Context, code, redirect string) (*lib.TokenInfo, error) {
			got.code, got.redirect = code, redirect
			return &lib.TokenInfo{AccessToken: "NEWACCESS", RefreshToken: "NEWREFRESH"}, nil
		},
		save: func(a, r string) error { got.at, got.rt = a, r; return nil },
	}, got
}

var urlRE = regexp.MustCompile(`https?://\S+/oauth/authorize\?\S+`)

func authorizeParams(t *testing.T, out string) url.Values {
	t.Helper()
	m := urlRE.FindString(out)
	if m == "" {
		t.Fatalf("no authorize URL in output:\n%s", out)
	}
	u, err := url.Parse(m)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestRunLoginLoopbackSuccess(t *testing.T) {
	var out syncBuf
	deps, got := fakeDeps(&out, "")
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { done <- runLogin(ctx, deps) }()

	var q url.Values
	var redirect string
	for i := 0; i < 100 && redirect == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		if m := urlRE.FindString(out.String()); m != "" {
			q = authorizeParams(t, out.String())
			redirect = q.Get("redirect_uri")
		}
	}
	if redirect == "" {
		t.Fatal("login never printed the authorization URL")
	}
	resp, err := http.Get(redirect + "?code=THECODE&state=" + url.QueryEscape(q.Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got.code != "THECODE" || got.redirect != redirect || got.at != "NEWACCESS" || got.rt != "NEWREFRESH" {
		t.Errorf("got %+v", got)
	}
	if strings.Contains(out.String(), "NEWACCESS") || strings.Contains(out.String(), "NEWREFRESH") {
		t.Error("tokens must not be printed")
	}
}

func TestRunLoginRejectsWrongState(t *testing.T) {
	var out syncBuf
	deps, got := fakeDeps(&out, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runLogin(ctx, deps) }()
	var redirect string
	for i := 0; i < 100 && redirect == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		if urlRE.MatchString(out.String()) {
			redirect = authorizeParams(t, out.String()).Get("redirect_uri")
		}
	}
	resp, err := http.Get(redirect + "?code=X&state=forged")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d", resp.StatusCode)
	}
	err = <-done
	if !errors.Is(err, lib.ErrOAuthState) {
		t.Errorf("err = %v, want state mismatch", err)
	}
	if got.code != "" || got.at != "" {
		t.Error("a forged callback must not reach the token exchange or save")
	}
}

func TestRunLoginManualMode(t *testing.T) {
	var out syncBuf
	deps, got := fakeDeps(&out, "  PASTED \n")
	deps.redirect = "https://api.enphaseenergy.com/oauth/redirect_uri"
	if err := runLogin(context.Background(), deps); err != nil {
		t.Fatal(err)
	}
	if got.code != "PASTED" || got.redirect != deps.redirect || got.at != "NEWACCESS" {
		t.Errorf("got %+v", got)
	}
	if authorizeParams(t, out.String()).Get("redirect_uri") != deps.redirect {
		t.Error("authorize URL must carry the configured redirect")
	}
}

func TestRunLoginFailures(t *testing.T) {
	var out syncBuf
	deps, _ := fakeDeps(&out, "")
	deps.redirect = "https://example.com/cb"
	if err := runLogin(context.Background(), deps); err == nil {
		t.Error("empty stdin should fail")
	}

	deps, _ = fakeDeps(&out, "code\n")
	deps.redirect = "https://example.com/cb"
	deps.exchange = func(context.Context, string, string) (*lib.TokenInfo, error) { return nil, errors.New("denied") }
	if err := runLogin(context.Background(), deps); err == nil || !strings.Contains(err.Error(), "exchanging") {
		t.Errorf("exchange failure: %v", err)
	}

	deps, _ = fakeDeps(&out, "code\n")
	deps.redirect = "https://example.com/cb"
	deps.save = func(string, string) error { return errors.New("disk full") }
	if err := runLogin(context.Background(), deps); err == nil || !strings.Contains(err.Error(), "saving") {
		t.Errorf("save failure: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	deps, _ = fakeDeps(&out, "")
	if err := runLogin(ctx, deps); err == nil {
		t.Error("an unanswered loopback login must time out")
	}
}

func TestAuthLoginRequiresClientCredentials(t *testing.T) {
	withGlobals(t)
	clientID, clientSecret = "", ""
	if err := authLoginCmd.RunE(authLoginCmd, nil); err == nil {
		t.Error("expected error without client credentials")
	}
}

func TestSaveLoginTokens(t *testing.T) {
	origCfg, origLoaded := configFile, loadedConfig
	defer func() { configFile, loadedConfig = origCfg, origLoaded }()
	configFile, loadedConfig = filepath.Join(t.TempDir(), "missing"), nil
	if err := saveLoginTokens("a", "r"); err == nil {
		t.Error("SaveTokens needs an existing config file")
	}
	_ = os.WriteFile(configFile, []byte("ENPHASE_API_KEY=k\n"), 0o600)
	if err := saveLoginTokens("a", "r"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(configFile)
	if !strings.Contains(string(b), "ENPHASE_ACCESS_TOKEN=a") || !strings.Contains(string(b), "ENPHASE_REFRESH_TOKEN=r") {
		t.Errorf("config:\n%s", b)
	}
}
