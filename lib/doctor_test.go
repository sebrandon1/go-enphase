package lib

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

// mockNow matches the fixture /info clock (1700000000).
var mockNow = time.Unix(1700000000, 0)

func byName(checks []Check) map[string]Check {
	m := map[string]Check{}
	for _, c := range checks {
		m[c.Name] = c
	}
	return m
}

func writeConfig(t *testing.T, mode os.FileMode, age time.Duration, now time.Time) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(p, []byte("X=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	mt := now.Add(-age)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
	return p
}

func healthyInput(t *testing.T, srv *mockenvoy.Server) DoctorInput {
	t.Helper()
	jwt := makeJWT(`{"exp":1811721600,"enphaseUser":"owner","aud":"SN000000"}`)
	return DoctorInput{
		ConfigPath: writeConfig(t, 0o600, time.Hour, mockNow),
		APIKey:     "key-SECRET", AccessToken: "access-SECRET", RefreshToken: "refresh-SECRET",
		ClientID: "cid", ClientSecret: "csecret-SECRET",
		EnvoyIP: srv.Host(), EnvoyToken: jwt, EnvoySerial: "SN000000",
		Now:   mockNow,
		Envoy: &Client{EnvoyIP: srv.Host(), EnvoyToken: jwt, HTTPClient: srv.HTTPClient()},
	}
}

func TestDoctorHealthySystemAllPass(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	checks := RunDoctor(context.Background(), healthyInput(t, srv))
	for _, c := range checks {
		if c.Status != CheckPass {
			t.Errorf("%s: %s (%s)", c.Name, c.Status, c.Detail)
		}
	}
	if HasFailure(checks) {
		t.Error("healthy system must not fail")
	}
}

func TestDoctorOutputNeverContainsSecrets(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	in := healthyInput(t, srv)
	in.EnvoyToken = "expired" + makeJWT(`{"exp":1}`) // force detail paths
	in.Envoy.EnvoyToken = in.EnvoyToken
	out := FormatChecks(RunDoctor(context.Background(), in))
	for _, secret := range []string{"SECRET", in.EnvoyToken, "eyJ"} {
		if strings.Contains(out, secret) {
			t.Errorf("output leaks %q:\n%s", secret, out)
		}
	}
}

func TestDoctorConfigPermissions(t *testing.T) {
	now := mockNow
	tests := []struct {
		name string
		path func() string
		want string
	}{
		{"private file", func() string { return writeConfig(t, 0o600, 0, now) }, CheckPass},
		{"world readable", func() string { return writeConfig(t, 0o644, 0, now) }, CheckWarn},
		{"missing", func() string { return filepath.Join(t.TempDir(), "nope") }, CheckWarn},
	}
	for _, tt := range tests {
		got := checkConfigPerms(DoctorInput{ConfigPath: tt.path()})
		if got.Status != tt.want {
			t.Errorf("%s: %s, want %s (%s)", tt.name, got.Status, tt.want, got.Detail)
		}
		if tt.want == CheckWarn && got.Fix == "" {
			t.Errorf("%s: warning needs a fix", tt.name)
		}
	}
}

func TestDoctorCloudCredentials(t *testing.T) {
	if c := checkCloudCredentials(DoctorInput{}); c.Status != CheckWarn || !strings.Contains(c.Detail, "API key") {
		t.Errorf("empty: %+v", c)
	}
	if c := checkCloudCredentials(DoctorInput{APIKey: "k", AccessToken: "t"}); c.Status != CheckPass {
		t.Errorf("set: %+v", c)
	}
}

func TestDoctorRefreshTokenAge(t *testing.T) {
	day := 24 * time.Hour
	full := func(age time.Duration) DoctorInput {
		return DoctorInput{ConfigPath: writeConfig(t, 0o600, age, mockNow), RefreshToken: "r", ClientID: "c", ClientSecret: "s", Now: mockNow}
	}
	tests := []struct {
		name string
		in   DoctorInput
		want string
	}{
		{"fresh", full(2 * day), CheckPass},
		{"aging", full(27 * day), CheckWarn},
		{"likely expired", full(40 * day), CheckFail},
		{"no refresh token", DoctorInput{ClientID: "c", ClientSecret: "s"}, CheckWarn},
		{"no client secret", DoctorInput{RefreshToken: "r", ClientID: "c"}, CheckWarn},
		{"no config file", DoctorInput{ConfigPath: filepath.Join(t.TempDir(), "x"), RefreshToken: "r", ClientID: "c", ClientSecret: "s", Now: mockNow}, CheckPass},
	}
	for _, tt := range tests {
		if got := checkRefreshToken(tt.in); got.Status != tt.want {
			t.Errorf("%s: %s, want %s (%s)", tt.name, got.Status, tt.want, got.Detail)
		}
	}
}

func TestDoctorEnvoyJWT(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	tok := func(exp int64) string { return makeJWT(`{"enphaseUser":"owner","exp":` + itoa(exp) + `}`) }
	tests := []struct {
		name  string
		token string
		want  string
	}{
		{"valid", tok(now.Add(200 * 24 * time.Hour).Unix()), CheckPass},
		{"expiring soon", tok(now.Add(10 * 24 * time.Hour).Unix()), CheckWarn},
		{"expired", tok(now.Add(-time.Hour).Unix()), CheckFail},
		{"malformed", "not-a-jwt", CheckFail},
		{"missing", "", CheckWarn},
		{"no exp", makeJWT(`{"enphaseUser":"installer"}`), CheckWarn},
	}
	for _, tt := range tests {
		got := checkEnvoyJWT(DoctorInput{EnvoyToken: tt.token, Now: now})
		if got.Status != tt.want {
			t.Errorf("%s: %s, want %s (%s)", tt.name, got.Status, tt.want, got.Detail)
		}
		if tt.token != "" && strings.Contains(got.Detail+got.Fix, tt.token) {
			t.Errorf("%s: leaks token", tt.name)
		}
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestDoctorEnvoySerialAndClock(t *testing.T) {
	info := &EnvoyInfo{Serial: "SN000000", Time: mockNow.Unix()}
	if c := checkSerial(DoctorInput{EnvoySerial: "SN000000"}, info); c.Status != CheckPass {
		t.Errorf("match: %+v", c)
	}
	if c := checkSerial(DoctorInput{EnvoySerial: "OTHER"}, info); c.Status != CheckFail {
		t.Errorf("mismatch: %+v", c)
	}
	if c := checkSerial(DoctorInput{}, info); c.Status != CheckWarn || !strings.Contains(c.Fix, "SN000000") {
		t.Errorf("unset: %+v", c)
	}
	if c := checkClockSkew(DoctorInput{Now: mockNow}, info); c.Status != CheckPass {
		t.Errorf("in sync: %+v", c)
	}
	if c := checkClockSkew(DoctorInput{Now: mockNow.Add(time.Hour)}, info); c.Status != CheckWarn {
		t.Errorf("skewed: %+v", c)
	}
	if c := checkClockSkew(DoctorInput{Now: mockNow.Add(-time.Hour)}, info); c.Status != CheckWarn {
		t.Errorf("negative skew: %+v", c)
	}
	if c := checkClockSkew(DoctorInput{Now: mockNow}, &EnvoyInfo{}); c.Status != CheckWarn {
		t.Errorf("no time: %+v", c)
	}
}

func TestDoctorEnvoyUnreachableFailsAndNoIPWarns(t *testing.T) {
	in := DoctorInput{EnvoyIP: "127.0.0.1:1", Now: mockNow,
		Envoy: &Client{EnvoyIP: "127.0.0.1:1", HTTPClient: newHTTPClientWithTLS(true)}}
	checks := byName(RunDoctor(context.Background(), in))
	if checks[nameEnvoyReach].Status != CheckFail || checks[nameEnvoyReach].Fix == "" {
		t.Errorf("unreachable: %+v", checks[nameEnvoyReach])
	}
	if !HasFailure(RunDoctor(context.Background(), in)) {
		t.Error("HasFailure should be true")
	}

	none := byName(RunDoctor(context.Background(), DoctorInput{Now: mockNow}))
	if none[nameEnvoyReach].Status != CheckWarn {
		t.Errorf("no IP: %+v", none[nameEnvoyReach])
	}
}

func TestFormatChecks(t *testing.T) {
	out := FormatChecks([]Check{{Name: "a", Status: CheckFail, Detail: "bad", Fix: "do x"}, {Name: "b", Status: CheckPass, Detail: "ok"}})
	for _, want := range []string{"[FAIL] a: bad", "fix: do x", "[PASS] b: ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "fix:") != 1 {
		t.Error("passing checks must not print a fix line")
	}
}

func TestCheckQuota(t *testing.T) {
	use := func(limit, calls int) *QuotaTracker {
		q := NewQuotaTracker(filepath.Join(t.TempDir(), "q.json"), limit)
		q.Ignore = true // count without enforcing, so tests can exceed the limit
		for i := 0; i < calls; i++ {
			if err := q.Reserve(); err != nil {
				t.Fatal(err)
			}
		}
		return q
	}
	tests := []struct {
		name         string
		limit, calls int
		want         string
	}{
		{"plenty left", 100, 10, CheckPass},
		{"just under 80%", 100, 79, CheckPass},
		{"at 80%", 100, 80, CheckWarn},
		{"at the limit", 100, 100, CheckFail},
		{"no limit", 0, 5, CheckPass},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := checkQuota(use(tt.limit, tt.calls))
			if c.Status != tt.want || c.Detail == "" {
				t.Errorf("status=%s detail=%q, want %s", c.Status, c.Detail, tt.want)
			}
			if tt.want != CheckPass && c.Fix == "" {
				t.Error("warnings and failures need a fix hint")
			}
		})
	}
}

func TestRunDoctorIncludesQuotaOnlyWhenGiven(t *testing.T) {
	has := func(checks []Check) bool {
		for _, c := range checks {
			if c.Name == "cloud API quota" {
				return true
			}
		}
		return false
	}
	if has(RunDoctor(context.Background(), DoctorInput{})) {
		t.Error("no tracker, no quota check")
	}
	q := NewQuotaTracker(filepath.Join(t.TempDir(), "q.json"), 10)
	if !has(RunDoctor(context.Background(), DoctorInput{Quota: q})) {
		t.Error("quota check missing")
	}
}
