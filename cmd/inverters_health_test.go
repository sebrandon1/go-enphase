package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

func resetHealthFlags(t *testing.T) {
	t.Helper()
	d, th, sm, ly, sv := healthDays, healthThreshold, healthSamples, healthLayout, healthSVG
	healthDays, healthThreshold, healthSamples, healthLayout, healthSVG = 7, 0.8, "", "", ""
	origFmt := outputFormat
	t.Cleanup(func() {
		healthDays, healthThreshold, healthSamples, healthLayout, healthSVG = d, th, sm, ly, sv
		outputFormat = origFmt
	})
}

// writeFleet writes five days of polls for six panels where SN6 produces 50%.
func writeFleet(t *testing.T) string {
	t.Helper()
	var samples []lib.InverterSample
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for d := 0; d < 5; d++ {
		for q := 0; q < 24; q++ {
			ts := base.AddDate(0, 0, d).Add(time.Duration(9*60+q*15) * time.Minute)
			for i := 1; i <= 6; i++ {
				w := 200
				if i == 6 {
					w = 100
				}
				samples = append(samples, lib.InverterSample{TS: ts, Serial: fmt.Sprintf("SN%d", i), Watts: w})
			}
		}
	}
	data, _ := json.Marshal(samples)
	path := filepath.Join(t.TempDir(), "samples.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInvertersHealthFromSamplesFile(t *testing.T) {
	resetHealthFlags(t)
	healthSamples = writeFleet(t)
	healthDays = 5
	out, err := runCmd(t, envoyInvertersHealthCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SN6", "underperforming", "1 finding(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	outputFormat = outputJSON
	out, err = runCmd(t, envoyInvertersHealthCmd)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Stats    []lib.PanelStat    `json:"stats"`
		Findings []lib.PanelFinding `json:"findings"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Stats) != 6 || len(got.Findings) != 1 || got.Findings[0].Serial != "SN6" {
		t.Errorf("json: %v %+v", err, got)
	}
}

func TestInvertersHealthLayoutAndSVG(t *testing.T) {
	resetHealthFlags(t)
	healthSamples = writeFleet(t)
	healthDays = 5
	dir := t.TempDir()
	healthLayout = filepath.Join(dir, "layout.csv")
	healthSVG = filepath.Join(dir, "out.svg")
	if err := os.WriteFile(healthLayout, []byte("serial,row,col\nSN1,0,0\nSN2,0,1\nSN6,1,0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, envoyInvertersHealthCmd)
	if err != nil || !strings.Contains(out, "██") || !strings.Contains(out, "Not in the layout file") || !strings.Contains(out, "Wrote ") {
		t.Errorf("out=%q err=%v", out, err)
	}
	svg, err := os.ReadFile(healthSVG)
	if err != nil || !strings.HasPrefix(string(svg), "<svg") || !strings.Contains(string(svg), "SN6") {
		t.Errorf("svg: %v %.80s", err, svg)
	}
}

func TestInvertersHealthFromStore(t *testing.T) {
	resetHealthFlags(t)
	useStore(t)
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	now := reportNow()
	for i := 0; i < 4; i++ {
		inv := []lib.InverterReading{{SerialNumber: "A", LastReportWatts: 200}, {SerialNumber: "B", LastReportWatts: 200}, {SerialNumber: "C", LastReportWatts: 200}}
		if err := s.RecordInverters(t.Context(), now.Add(-time.Duration(i)*time.Hour), inv); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runCmd(t, envoyInvertersHealthCmd)
	if err != nil || !strings.Contains(out, "No problems found") || !strings.Contains(out, "100%") {
		t.Errorf("out=%q err=%v", out, err)
	}
}

func TestInvertersHealthEmptyStoreExplains(t *testing.T) {
	resetHealthFlags(t)
	useStore(t)
	out, err := runCmd(t, envoyInvertersHealthCmd)
	if err != nil || !strings.Contains(out, "sync --inverters") {
		t.Errorf("out=%q err=%v", out, err)
	}
}

func TestInvertersHealthErrors(t *testing.T) {
	good := writeFleet(t)
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("{not json"), 0o600)
	badLayout := filepath.Join(t.TempDir(), "layout.csv")
	_ = os.WriteFile(badLayout, []byte("NOPE,0,0\n"), 0o600)
	tests := []struct {
		name string
		set  func()
		want string
	}{
		{"days too small", func() { healthDays = 0 }, "--days"},
		{"days too large", func() { healthDays = 91 }, "--days"},
		{"threshold zero", func() { healthThreshold = 0 }, "--threshold"},
		{"threshold above one", func() { healthThreshold = 1.5 }, "--threshold"},
		{"svg needs layout", func() { healthSVG = "x.svg" }, "--svg needs --layout"},
		{"missing samples file", func() { healthSamples = "/nonexistent/s.json" }, "reading samples file"},
		{"malformed samples file", func() { healthSamples = bad }, "parsing samples file"},
		{"missing layout file", func() { healthSamples = good; healthLayout = "/nonexistent/l.csv" }, "opening layout file"},
		{"unknown serial in layout", func() { healthSamples = good; healthLayout = badLayout }, "unknown serial"},
	}
	for _, tt := range tests {
		resetHealthFlags(t)
		tt.set()
		if _, err := runCmd(t, envoyInvertersHealthCmd); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
}

func TestHealthConfigClampsMinimumDays(t *testing.T) {
	resetHealthFlags(t)
	healthDays = 2
	cfg, err := healthConfigFromFlags()
	if err != nil || cfg.MinDaysBelow != 2 || cfg.ShadeMinDays != 2 || cfg.WindowDays != 2 {
		t.Errorf("cfg = %+v err %v", cfg, err)
	}
}
