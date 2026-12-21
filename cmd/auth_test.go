package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAuthStatusFields(t *testing.T) {
	tests := []struct {
		name     string
		setup    func()
		teardown func()
		want     map[string]bool
	}{
		{
			name:     "all fields empty",
			setup:    func() {},
			teardown: func() {},
			want: map[string]bool{
				statusAPIKeySet:       false,
				statusAccessTokenSet:  false,
				statusRefreshTokenSet: false,
				statusClientIDSet:     false,
				statusClientSecretSet: false,
				statusSystemIDSet:     false,
				statusEnvoyIPSet:      false,
				statusEnvoyTokenSet:   false,
				statusEnvoySerialSet:  false,
			},
		},
		{
			name: "envoy fields set",
			setup: func() {
				envoyIP = "192.168.1.10"
				envoyToken = "mytoken"
				envoySerial = "123456"
			},
			teardown: func() {
				envoyIP = ""
				envoyToken = ""
				envoySerial = ""
			},
			want: map[string]bool{
				statusAPIKeySet:       false,
				statusAccessTokenSet:  false,
				statusRefreshTokenSet: false,
				statusClientIDSet:     false,
				statusClientSecretSet: false,
				statusSystemIDSet:     false,
				statusEnvoyIPSet:      true,
				statusEnvoyTokenSet:   true,
				statusEnvoySerialSet:  true,
			},
		},
		{
			name: "system_id set",
			setup: func() {
				systemID = "67890"
			},
			teardown: func() {
				systemID = ""
			},
			want: map[string]bool{
				statusAPIKeySet:       false,
				statusAccessTokenSet:  false,
				statusRefreshTokenSet: false,
				statusClientIDSet:     false,
				statusClientSecretSet: false,
				statusSystemIDSet:     true,
				statusEnvoyIPSet:      false,
				statusEnvoyTokenSet:   false,
				statusEnvoySerialSet:  false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup()
			defer tt.teardown()
			origCfg := configFile
			configFile = filepath.Join(t.TempDir(), "config")
			defer func() { configFile = origCfg }()

			orig := os.Stdout
			r, w, _ := os.Pipe()
			os.Stdout = w

			if err := authStatusCmd.RunE(nil, nil); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			w.Close()
			os.Stdout = orig

			var buf bytes.Buffer
			_, _ = buf.ReadFrom(r)

			var got map[string]any
			if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
				t.Fatalf("output is not valid JSON: %v\noutput: %s", err, buf.String())
			}

			for field, wantVal := range tt.want {
				gotVal, ok := got[field]
				if !ok {
					t.Errorf("field %q missing from output", field)
					continue
				}
				if gotVal != any(wantVal) {
					t.Errorf("field %q: want %v, got %v", field, wantVal, gotVal)
				}
			}
		})
	}
}

func TestAuthStatusReportsQuota(t *testing.T) {
	origCfg := configFile
	configFile = filepath.Join(t.TempDir(), "config")
	defer func() { configFile = origCfg }()
	t.Setenv(envMonthlyQuota, "50")

	out := captureStdout(t, func() {
		if err := authStatusCmd.RunE(nil, nil); err != nil {
			t.Fatal(err)
		}
	})
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["quota_limit"] != float64(50) || got["quota_remaining"] != float64(50) || got["quota_used_month"] != float64(0) {
		t.Errorf("unexpected quota fields: %v", got)
	}
}

func TestEnvoyTokenPasswordStdinFlag(t *testing.T) {
	f := envoyTokenCmd.Flags().Lookup("password-stdin")
	if f == nil {
		t.Fatal("--password-stdin flag not registered on envoy-token command")
	}
	if f.Usage != "Read Enlighten password from stdin" {
		t.Errorf("unexpected usage: %s", f.Usage)
	}
}

func TestEnvoyTokenEmailRequired(t *testing.T) {
	f := envoyTokenCmd.Flags().Lookup("email")
	if f == nil {
		t.Fatal("--email flag not registered")
	}
	const requiredAnnotation = "cobra_annotation_bash_completion_one_required_flag"
	if _, ok := f.Annotations[requiredAnnotation]; !ok {
		t.Error("--email should be marked required (MarkFlagRequired annotation missing)")
	}
}

func TestEnvoyTokenPasswordFlag(t *testing.T) {
	f := envoyTokenCmd.Flags().Lookup("password")
	if f == nil {
		t.Fatal("--password flag not registered on envoy-token command")
	}
}
