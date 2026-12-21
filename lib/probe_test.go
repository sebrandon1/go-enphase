package lib

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
	"github.com/sebrandon1/go-toolbox/httpx"
)

func probeClient(srv *mockenvoy.Server, token string) *Client {
	return &Client{EnvoyIP: srv.Host(), EnvoyToken: token, HTTPClient: srv.HTTPClient()}
}

func statuses(r *ProbeReport) map[string]string {
	m := map[string]string{}
	for _, e := range r.Endpoints {
		m[e.Path] = e.Status
	}
	return m
}

func TestProbeFirmwareShapes(t *testing.T) {
	tests := []struct {
		fw           mockenvoy.Firmware
		wantMeters   string
		wantMetered  bool
		wantInverter int
	}{
		{mockenvoy.Metered, ProbeOK, true, 3},
		{mockenvoy.NonMetered, ProbeOK, false, 3},
		{mockenvoy.NoMeters, "404", false, 3},
	}
	for _, tt := range tests {
		t.Run(string(tt.fw), func(t *testing.T) {
			srv := mockenvoy.NewServer(mockenvoy.WithFirmware(tt.fw))
			defer srv.Close()
			rep, err := probeClient(srv, mockenvoy.ThrowawayJWT()).Probe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			st := statuses(rep)
			if st["/ivp/meters"] != tt.wantMeters || st["/info"] != ProbeOK || st["/stream/meter"] != ProbeOK {
				t.Errorf("statuses = %v", st)
			}
			if rep.Metered != tt.wantMetered || rep.InverterCount != tt.wantInverter {
				t.Errorf("metered=%v inverters=%d", rep.Metered, rep.InverterCount)
			}
			if len(rep.Endpoints) != len(probePaths)+1 {
				t.Errorf("endpoints = %d", len(rep.Endpoints))
			}
		})
	}
}

func TestProbeWithoutTokenReports401(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	rep, err := probeClient(srv, "").Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st := statuses(rep)
	if st["/info"] != ProbeOK || st["/production.json"] != "401" || st["/stream/meter"] != "401" {
		t.Errorf("statuses = %v", st)
	}
	if rep.InverterCount != -1 {
		t.Errorf("inverter count should be unavailable, got %d", rep.InverterCount)
	}
}

func TestProbeNoIPAndCanceledContext(t *testing.T) {
	if _, err := (&Client{HTTPClient: newHTTPClientWithTLS(true)}).Probe(context.Background()); err == nil {
		t.Error("expected error without an IP")
	}
	srv := mockenvoy.NewServer()
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := probeClient(srv, mockenvoy.ThrowawayJWT()).Probe(ctx); err == nil {
		t.Error("expected the context error")
	}
}

func TestProbeStatusMapping(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{nil, ProbeOK},
		{&httpStatusError{err: &httpx.AuthError{}}, "401"},
		{&httpStatusError{err: &httpx.NotFoundError{}}, "404"},
		{&httpStatusError{err: &httpx.HTTPError{StatusCode: 403}}, "403"},
		{fmt.Errorf("wrapped: %w", context.DeadlineExceeded), ProbeTimeout},
		{errors.New("boom"), ProbeError},
	}
	for _, tt := range tests {
		if got := probeStatus(tt.err); got != tt.want {
			t.Errorf("probeStatus(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestFormatProbeReport(t *testing.T) {
	out := FormatProbeReport(&ProbeReport{
		Endpoints:     []EndpointResult{{"/info", ProbeOK}, {"/ivp/meters", "404"}},
		Metered:       true,
		InverterCount: 12,
	})
	for _, want := range []string{"/info", "404", "metered", "Inverters: 12"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	out = FormatProbeReport(&ProbeReport{InverterCount: -1})
	if !strings.Contains(out, "non-metered") || !strings.Contains(out, "unavailable") {
		t.Errorf("unexpected:\n%s", out)
	}
}
