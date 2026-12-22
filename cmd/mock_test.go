package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
	"github.com/spf13/cobra"
)

// useMockEnvoy points localClient at a full mock Envoy with a valid JWT.
func useMockEnvoy(t *testing.T, fw mockenvoy.Firmware) {
	t.Helper()
	srv := mockenvoy.NewServer(mockenvoy.WithFirmware(fw))
	origClient, origFmt := localClient, outputFormat
	localClient = &lib.Client{EnvoyIP: srv.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: srv.HTTPClient()}
	outputFormat = "text"
	t.Cleanup(func() {
		srv.Close()
		localClient, outputFormat = origClient, origFmt
	})
}

func TestEnvoyCommandsAgainstMock(t *testing.T) {
	cmds := map[string]*cobra.Command{
		"status":         envoyStatusCmd,
		"sensors":        envoySensorsCmd,
		"inverters":      envoyInvertersCmd,
		"meters":         envoyMetersCmd,
		"meter-readings": envoyMeterReadingsCmd,
	}
	for _, fw := range []mockenvoy.Firmware{mockenvoy.Metered, mockenvoy.NonMetered} {
		for name, c := range cmds {
			t.Run(string(fw)+"/"+name+"/text", func(t *testing.T) {
				useMockEnvoy(t, fw)
				if _, err := runCmd(t, c); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			})
			t.Run(string(fw)+"/"+name+"/json", func(t *testing.T) {
				useMockEnvoy(t, fw)
				outputFormat = outputJSON
				out, err := runCmd(t, c)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !json.Valid([]byte(out)) {
					t.Errorf("invalid JSON: %q", out)
				}
			})
		}
	}
}

func TestEnvoyCommandsFailWithBadToken(t *testing.T) {
	useMockEnvoy(t, mockenvoy.Metered)
	localClient.EnvoyToken = "not-a-jwt"
	if _, err := runCmd(t, envoyStatusCmd); err == nil {
		t.Error("expected an auth error with a malformed token")
	}
}

func TestMockCommandRejectsUnknownFirmware(t *testing.T) {
	orig := mockFirmware
	mockFirmware = "bogus"
	defer func() { mockFirmware = orig }()
	if err := mockCmd.RunE(mockCmd, nil); err == nil || !strings.Contains(err.Error(), "unknown firmware") {
		t.Errorf("err = %v", err)
	}
}

func TestRunMockPrintsDetailsAndStopsOnCancel(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err := runMock(ctx, srv, mockenvoy.Metered)
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	n, _ := r.Read(buf)
	out := string(buf[:n])
	for _, want := range []string{srv.Host(), "--envoy-token", "metered"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestEnvoyRecordWritesScrubbedFixtures(t *testing.T) {
	useMockEnvoy(t, mockenvoy.Metered)
	dir := t.TempDir()
	n, err := recordEnvoy(localClient, dir, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(mockenvoy.Endpoints()) {
		t.Errorf("wrote %d, want %d", n, len(mockenvoy.Endpoints()))
	}
	for _, f := range []string{"production.json", "inverters.json", "info.xml"} {
		body, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
		if strings.HasSuffix(f, ".json") && !json.Valid(body) {
			t.Errorf("%s is not valid JSON", f)
		}
	}
}

func TestEnvoyRecordSkipsMissingEndpointsAndFailsWhenNothingRecorded(t *testing.T) {
	useMockEnvoy(t, mockenvoy.NoMeters)
	n, err := recordEnvoy(localClient, t.TempDir(), os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	// Older firmware serves only info, production, sensors, api_production and
	// inverters; the meter and ensemble endpoints 404 and are skipped.
	if want := 5; n != want {
		t.Errorf("wrote %d, want %d (meter and ensemble endpoints 404)", n, want)
	}

	// An unauthorized client can still read /info only.
	localClient.EnvoyToken = ""
	if n, err := recordEnvoy(localClient, t.TempDir(), os.Stderr); err != nil || n != 1 {
		t.Errorf("unauthenticated: n=%d err=%v, want only /info", n, err)
	}

	// A server that serves nothing records nothing.
	useEnvoy(t, routes{}, http.StatusOK)
	if _, err := recordEnvoy(localClient, t.TempDir(), os.Stderr); err == nil {
		t.Error("expected error when no endpoint can be recorded")
	}
}

func TestEnvoyRecordUnwritableDirFails(t *testing.T) {
	useMockEnvoy(t, mockenvoy.Metered)
	dir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := recordEnvoy(localClient, dir, os.Stderr); err == nil {
		t.Error("expected error writing into a path that is a file")
	}
}
