package cmd

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib/mcp"
)

func TestMCPOptionsRequireCredentials(t *testing.T) {
	origKey, origAT, origRT, origIP := apiKey, accessToken, refreshToken, envoyIP
	origCloud, origLocal := cloudClient, localClient
	defer func() {
		apiKey, accessToken, refreshToken, envoyIP = origKey, origAT, origRT, origIP
		cloudClient, localClient = origCloud, origLocal
	}()
	apiKey, accessToken, refreshToken, envoyIP = "", "", "", ""
	cloudClient, localClient = nil, nil
	if _, err := mcpOptions(); err == nil || !strings.Contains(err.Error(), "no credentials") {
		t.Errorf("err = %v", err)
	}

	envoyIP = "192.0.2.1"
	opts, err := mcpOptions()
	if err != nil || opts.Envoy == nil || opts.Cloud != nil {
		t.Errorf("envoy only: %+v %v", opts, err)
	}

	cloudClient, localClient = nil, nil
	apiKey, accessToken, envoyIP = "k", "t", ""
	opts, err = mcpOptions()
	if err != nil || opts.Cloud == nil || opts.Envoy != nil {
		t.Errorf("cloud only: %+v %v", opts, err)
	}
}

// Anything printed to os.Stdout while serving must not reach the protocol stream.
func TestMCPCommandKeepsStdoutClean(t *testing.T) {
	useCloud(t, routes{"/api/v4/systems": `{"systems":[]}`}, 200)
	origKey, origAT := apiKey, accessToken
	apiKey, accessToken = "k", "t"
	defer func() { apiKey, accessToken = origKey, origAT }()

	r, w, _ := os.Pipe()
	origStdout, origStdin := os.Stdout, os.Stdin
	os.Stdout = w
	stdinR, stdinW, _ := os.Pipe()
	os.Stdin = stdinR
	_, _ = stdinW.WriteString(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n")
	stdinW.Close()

	errR, errW, _ := os.Pipe()
	origStderr := os.Stderr
	os.Stderr = errW

	err := mcpCmd.RunE(mcpCmd, nil)

	os.Stdout, os.Stdin, os.Stderr = origStdout, origStdin, origStderr
	w.Close()
	errW.Close()
	var out, errOut bytes.Buffer
	_, _ = out.ReadFrom(r)
	_, _ = errOut.ReadFrom(errR)

	if err != nil {
		t.Fatalf("RunE: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"jsonrpc":"2.0","id":1,"result":{}}` {
		t.Errorf("stdout = %q, want exactly one ping frame", got)
	}
	if !strings.Contains(errOut.String(), "MCP server ready") {
		t.Errorf("startup banner belongs on stderr, got %q", errOut.String())
	}
	if os.Stdout != origStdout {
		t.Error("os.Stdout must be restored")
	}
}

func TestMCPRedactsConfiguredSecrets(t *testing.T) {
	origKey, origAT, origRT, origCS, origET := apiKey, accessToken, refreshToken, clientSecret, envoyToken
	defer func() {
		apiKey, accessToken, refreshToken, clientSecret, envoyToken = origKey, origAT, origRT, origCS, origET
	}()
	apiKey, accessToken, refreshToken, clientSecret, envoyToken = "api-key-value", "access-tok-value", "refresh-tok-value", "client-secret-value", "envoy-tok-value"
	r := mcp.NewRedactor(false, apiKey, accessToken, refreshToken, clientSecret, envoyToken)
	got := r.Text("a api-key-value b access-tok-value c refresh-tok-value d client-secret-value e envoy-tok-value")
	for _, s := range []string{apiKey, accessToken, refreshToken, clientSecret, envoyToken} {
		if strings.Contains(got, s) {
			t.Errorf("%q not redacted: %s", s, got)
		}
	}
}
