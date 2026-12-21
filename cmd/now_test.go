package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib"
)

var nowRoutes = routes{
	"/api/v4/systems/123/latest_telemetry": `{"system_id":123,"devices":{"meters":[{"id":1,"name":"Production","channels":[{"channel_id":1,"power":2500.5}]}]}}`,
}

func TestNowCommand(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		useCloud(t, nowRoutes, http.StatusOK)
		out, err := runCmd(t, nowCmd)
		if err != nil || !strings.Contains(out, "2500.5 W") {
			t.Errorf("out=%q err=%v", out, err)
		}
	})
	t.Run("json", func(t *testing.T) {
		useCloud(t, nowRoutes, http.StatusOK)
		outputFormat = outputJSON
		out, err := runCmd(t, nowCmd)
		if err != nil || !json.Valid([]byte(out)) {
			t.Errorf("out=%q err=%v", out, err)
		}
	})
	t.Run("server error is wrapped", func(t *testing.T) {
		useCloud(t, nowRoutes, http.StatusBadRequest)
		_, err := runCmd(t, nowCmd)
		if err == nil || !strings.Contains(err.Error(), "latest telemetry") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestMonthlyQuotaEnv(t *testing.T) {
	tests := []struct {
		env  string
		want int
	}{
		{"", lib.DefaultMonthlyQuota},
		{"250", 250},
		{"abc", lib.DefaultMonthlyQuota},
		{"-5", lib.DefaultMonthlyQuota},
		{"0", lib.DefaultMonthlyQuota},
	}
	for _, tt := range tests {
		t.Setenv(envMonthlyQuota, tt.env)
		if got := monthlyQuota(); got != tt.want {
			t.Errorf("ENPHASE_MONTHLY_QUOTA=%q: got %d, want %d", tt.env, got, tt.want)
		}
	}
}

func TestStateDirFollowsConfigFile(t *testing.T) {
	orig := configFile
	defer func() { configFile = orig }()
	configFile = filepath.Join("/tmp/x", "config")
	if got := stateDir(); got != "/tmp/x" {
		t.Errorf("stateDir = %q", got)
	}
}

func TestApplyCloudOptionsAndIgnoreQuota(t *testing.T) {
	origCfg, origIgnore, origNoCache := configFile, ignoreQuota, noCache
	defer func() { configFile, ignoreQuota, noCache = origCfg, origIgnore, origNoCache }()
	configFile = filepath.Join(t.TempDir(), "config")
	ignoreQuota, noCache = true, true
	t.Setenv(envMonthlyQuota, "1")

	c, _ := lib.NewClient("k", "t")
	applyCloudOptions(c)
	q := newQuotaTracker()
	if !q.Ignore || q.Limit != 1 {
		t.Errorf("tracker = %+v", q)
	}
}

func TestDryRunFlow(t *testing.T) {
	origRec, origDry, origOut := dryRunRec, dryRun, os.Stdout
	defer func() { dryRunRec, dryRun, os.Stdout, realStdout = origRec, origDry, origOut, nil }()

	// Not in dry-run: error passes straight through.
	dryRunRec = nil
	if err := finishDryRun(&bytes.Buffer{}, os.ErrNotExist); err != os.ErrNotExist {
		t.Errorf("err = %v", err)
	}

	dryRun, dryRunRec = true, nil
	startDryRun()
	if dryRunRec == nil {
		t.Fatal("startDryRun should create a recorder")
	}
	startDryRun() // idempotent

	c, _ := lib.NewClient("k", "t")
	applyCloudOptions(c)
	_, _ = c.ListSystems()

	var w bytes.Buffer
	if err := finishDryRun(&w, nil); err != nil {
		t.Fatal(err)
	}
	if os.Stdout != origOut {
		t.Error("stdout not restored")
	}
	if !strings.Contains(w.String(), "1 cloud API call") || !strings.Contains(w.String(), "GET /api/v4/systems") {
		t.Errorf("summary = %q", w.String())
	}
}

func TestFinishDryRunEarlyStopAndHardError(t *testing.T) {
	origRec, origOut := dryRunRec, os.Stdout
	defer func() { dryRunRec, os.Stdout, realStdout = origRec, origOut, nil }()

	dryRunRec = &lib.DryRun{}
	// No recorded calls and an error: a real failure (e.g. missing credentials).
	if err := finishDryRun(&bytes.Buffer{}, os.ErrPermission); err != os.ErrPermission {
		t.Errorf("err = %v", err)
	}

	// Calls recorded then an error on empty data: reported as a note.
	c, _ := lib.NewClient("k", "t")
	lib.WithDryRun(dryRunRec)(c)
	_, _ = c.ListSystems()
	var w bytes.Buffer
	if err := finishDryRun(&w, os.ErrInvalid); err != nil {
		t.Errorf("err = %v, want nil", err)
	}
	if !strings.Contains(w.String(), "Note:") {
		t.Errorf("expected early-stop note: %q", w.String())
	}
}
