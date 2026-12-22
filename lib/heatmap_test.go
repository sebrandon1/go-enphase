package lib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseLayout(t *testing.T) {
	known := []string{"A", "B", "C"}
	tests := []struct {
		name    string
		in      string
		known   []string
		wantErr string
		want    int
	}{
		{"with header", "serial,row,col\nA,0,0\nB,0,1\n", known, "", 2},
		{"no header, spaces, blank lines", "A, 0, 0\n\nB , 1 , 1\n", known, "", 2},
		{"no known list skips the serial check", "X,0,0\n", nil, "", 1},
		{"duplicate serial", "A,0,0\nA,0,1\n", known, `serial "A" is listed twice`, 0},
		{"two in one cell", "A,0,0\nB,0,0\n", known, `already used by "A"`, 0},
		{"unknown serial", "A,0,0\nZ,0,1\n", known, `unknown serial "Z"`, 0},
		{"too few fields", "A,0\n", known, "want serial,row,col", 0},
		{"too many fields", "A,0,0,9\n", known, "want serial,row,col", 0},
		{"not a number", "A,x,0\n", known, "whole numbers", 0},
		{"negative", "A,-1,0\n", known, "must not be negative", 0},
		{"empty serial", ",0,0\n", known, "empty serial", 0},
		{"empty file", "", known, "no panels listed", 0},
		{"header only", "serial,row,col\n", known, "no panels listed", 0},
		{"bad quoting", "A,\"0,0\n", known, "reading layout", 0},
	}
	for _, tt := range tests {
		got, err := ParseLayout(strings.NewReader(tt.in), tt.known)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s: err = %v, want %q", tt.name, err, tt.wantErr)
			}
			continue
		}
		if err != nil || len(got) != tt.want {
			t.Errorf("%s: got %v err %v", tt.name, got, err)
		}
	}
}

func TestParseLayoutReportsEveryProblem(t *testing.T) {
	_, err := ParseLayout(strings.NewReader("A,0,0\nA,1,1\nZ,0,1\nB,x,x\n"), []string{"A", "B"})
	if err == nil {
		t.Fatal("want error")
	}
	for _, want := range []string{"line 2", "line 3", "line 4"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func heatmapFixture() (Layout, []PanelStat) {
	layout := Layout{"AAA111": {0, 0}, "BBB222": {0, 1}, "CCC333": {1, 0}, "DDD<&>": {1, 2}, "NOSTAT": {2, 0}}
	stats := []PanelStat{
		{Serial: "AAA111", Samples: 50, MedianRatio: 1.0, P10Ratio: 0.97},
		{Serial: "BBB222", Samples: 50, MedianRatio: 0.85, P10Ratio: 0.8},
		{Serial: "CCC333", Samples: 50, MedianRatio: 0.55, P10Ratio: 0.4},
		{Serial: "DDD<&>", Samples: 50, MedianRatio: 0.1, P10Ratio: 0},
		{Serial: "EXTRA9", Samples: 50, MedianRatio: 1},
	}
	return layout, stats
}

func TestRenderHeatmapText(t *testing.T) {
	layout, stats := heatmapFixture()
	out := RenderHeatmapText(layout, stats)
	lines := strings.Split(out, "\n")
	want := []string{"██ ▓▓    ", "▒▒    ░░ ", "??       "}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d = %q, want %q", i, lines[i], w)
		}
	}
	if !strings.Contains(out, "no data") {
		t.Error("missing legend")
	}
	if got := layout.Unplaced(stats); len(got) != 1 || got[0] != "EXTRA9" {
		t.Errorf("Unplaced = %v", got)
	}
}

func TestRenderHeatmapSVGGolden(t *testing.T) {
	layout, stats := heatmapFixture()
	got := RenderHeatmapSVG(layout, stats)
	if strings.Contains(got, "DDD<&>") || !strings.Contains(got, "DDD&lt;&amp;&gt;") {
		t.Error("serials must be escaped")
	}
	path := filepath.Join("testdata", "heatmap.svg.golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("SVG differs from %s (run with UPDATE_GOLDEN=1 to refresh):\n%s", path, got)
	}
	if RenderHeatmapSVG(layout, stats) != got {
		t.Error("output must be deterministic")
	}
}

func TestRatioColorClamps(t *testing.T) {
	if ratioColor(-1) != ratioColor(0) || ratioColor(2) != ratioColor(1) {
		t.Error("ratios outside 0..1 should clamp")
	}
	if ratioColor(0) == ratioColor(1) || ratioColor(0.5) == ratioColor(1) {
		t.Error("distinct ratios should differ")
	}
}

func TestFormatPanelHealth(t *testing.T) {
	cfg := DefaultHealthConfig()
	cfg.Location = time.UTC
	if got := FormatPanelHealth(nil, nil, cfg); !strings.Contains(got, "sync --inverters") {
		t.Errorf("empty: %s", got)
	}
	stats := []PanelStat{{Serial: "SN1", Samples: 9, MedianRatio: 0.62, P10Ratio: 0.5, DaysObserved: 7, DaysBelowThreshold: 6,
		LastReport: time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)}}
	got := FormatPanelHealth(stats, nil, cfg)
	for _, w := range []string{"SN1", "62%", "6 of 7", "2026-06-07 12:00", "No problems found"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q:\n%s", w, got)
		}
	}
	got = FormatPanelHealth(stats, []PanelFinding{{"SN1", FindingUnderperforming, "low"}}, cfg)
	if !strings.Contains(got, "1 finding(s)") || !strings.Contains(got, "underperforming") {
		t.Errorf("findings:\n%s", got)
	}
}
