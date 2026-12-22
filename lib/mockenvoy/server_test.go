package mockenvoy_test

import (
	"bufio"
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

func newClient(t *testing.T, srv *mockenvoy.Server, token string) *lib.Client {
	t.Helper()
	return &lib.Client{EnvoyIP: srv.Host(), EnvoyToken: token, HTTPClient: srv.HTTPClient()}
}

func TestAllEndpointsDecodeIntoLibStructs(t *testing.T) {
	for _, fw := range []mockenvoy.Firmware{mockenvoy.Metered, mockenvoy.NonMetered} {
		t.Run(string(fw), func(t *testing.T) {
			srv := mockenvoy.NewServer(mockenvoy.WithFirmware(fw))
			defer srv.Close()
			c := newClient(t, srv, mockenvoy.ThrowawayJWT())

			if _, err := c.GetEnvoyProduction(); err != nil {
				t.Errorf("production: %v", err)
			}
			if _, err := c.GetEnvoySensors(); err != nil {
				t.Errorf("sensors: %v", err)
			}
			if _, err := c.GetEnvoySimpleProduction(); err != nil {
				t.Errorf("simple production: %v", err)
			}
			inv, err := c.GetInverterReadings()
			if err != nil || len(inv) != 3 {
				t.Errorf("inverters: len=%d err=%v", len(inv), err)
			}
			cfg, err := c.GetMeterConfig()
			if err != nil {
				t.Errorf("meters: %v", err)
			}
			readings, err := c.GetMeterReadings()
			if err != nil {
				t.Errorf("meter readings: %v", err)
			}
			wantMeters := fw == mockenvoy.Metered
			if (len(cfg) > 0) != wantMeters || (len(readings) > 0) != wantMeters {
				t.Errorf("meters=%d readings=%d, wantMeters=%v", len(cfg), len(readings), wantMeters)
			}
		})
	}
}

func TestNoMetersFirmwareReturns404ForMeterEndpoints(t *testing.T) {
	srv := mockenvoy.NewServer(mockenvoy.WithFirmware(mockenvoy.NoMeters))
	defer srv.Close()
	c := newClient(t, srv, mockenvoy.ThrowawayJWT())

	if _, err := c.GetMeterConfig(); err == nil {
		t.Error("expected error from /ivp/meters on no-meters firmware")
	}
	if _, err := c.GetMeterReadings(); err == nil {
		t.Error("expected error from /ivp/meters/readings on no-meters firmware")
	}
	// Non-meter endpoints still work, including the shared inverters fixture.
	if inv, err := c.GetInverterReadings(); err != nil || len(inv) == 0 {
		t.Errorf("inverters: len=%d err=%v", len(inv), err)
	}
}

func TestAuthRequiredExceptInfo(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	hc := srv.HTTPClient()

	tests := []struct {
		name, path, auth string
		want             int
	}{
		{"info needs no auth", "/info", "", http.StatusOK},
		{"production without token", "/production.json", "", http.StatusUnauthorized},
		{"production with malformed token", "/production.json", "Bearer not-a-jwt", http.StatusUnauthorized},
		{"production with empty segment", "/production.json", "Bearer a..c", http.StatusUnauthorized},
		{"production with wrong scheme", "/production.json", "Basic a.b.c", http.StatusUnauthorized},
		{"production with any well-formed jwt", "/production.json", "Bearer a.b.c", http.StatusOK},
		{"stream without token", "/stream/meter", "", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, srv.URL+tt.path, nil)
			if tt.auth != "" {
				req.Header.Set("Authorization", tt.auth)
			}
			resp, err := hc.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

func TestInfoIsXMLAndMatchesFirmware(t *testing.T) {
	srv := mockenvoy.NewServer(mockenvoy.WithFirmware(mockenvoy.NonMetered))
	defer srv.Close()
	resp, err := srv.HTTPClient().Get(srv.URL + "/info")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "application/xml" {
		t.Errorf("Content-Type = %q", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	var body strings.Builder
	for sc.Scan() {
		body.WriteString(sc.Text())
	}
	if !strings.Contains(body.String(), "<imeter>false</imeter>") {
		t.Errorf("non-metered info should report imeter=false: %s", body.String())
	}
}

func TestStreamEmitsEventsAndStopsOnCancel(t *testing.T) {
	srv := mockenvoy.NewServer(mockenvoy.WithStreamInterval(5 * time.Millisecond))
	c := newClient(t, srv, mockenvoy.ThrowawayJWT())

	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan *lib.StreamMeterEvent, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.StreamMeter(ctx, func(ev *lib.StreamMeterEvent, err error) {
			if ev != nil {
				select {
				case got <- ev:
				default:
				}
			}
		})
	}()

	for i := 0; i < 3; i++ {
		select {
		case ev := <-got:
			if ev.ActPower <= 0 {
				t.Errorf("event %d: ActPower = %v", i, ev.ActPower)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for event %d", i)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("StreamMeter did not return after cancel")
	}
	// Close blocks until every handler has returned, so a hang here means a leaked stream.
	closed := make(chan struct{})
	go func() { srv.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not close cleanly after the client disconnected")
	}
}

func TestStreamUnauthorized(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	c := newClient(t, srv, "")
	var gotErr error
	c.StreamMeter(context.Background(), func(_ *lib.StreamMeterEvent, err error) { gotErr = err })
	if gotErr != lib.ErrStreamUnauthorized {
		t.Errorf("err = %v, want ErrStreamUnauthorized", gotErr)
	}
}

func TestListenErrors(t *testing.T) {
	if _, err := mockenvoy.Listen(mockenvoy.WithFirmware("bogus")); err == nil {
		t.Error("expected error for unknown firmware")
	}
	first, err := mockenvoy.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	port := first.Host()[strings.LastIndex(first.Host(), ":")+1:]
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mockenvoy.Listen(mockenvoy.WithPort(p)); err == nil {
		t.Error("expected error when the port is already bound")
	}
}

func TestNewServerPanicsOnBadFirmware(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected panic for unknown firmware")
		}
	}()
	mockenvoy.NewServer(mockenvoy.WithFirmware("bogus"))
}

func TestParseFirmware(t *testing.T) {
	for _, ok := range []string{"metered", "non-metered", "no-meters"} {
		if fw, err := mockenvoy.ParseFirmware(ok); err != nil || string(fw) != ok {
			t.Errorf("ParseFirmware(%q) = %q, %v", ok, fw, err)
		}
	}
	for _, bad := range []string{"", "bogus", "../metered"} {
		if _, err := mockenvoy.ParseFirmware(bad); err == nil {
			t.Errorf("ParseFirmware(%q) should fail", bad)
		}
	}
}

func TestEndpointsReturnsCopy(t *testing.T) {
	e := mockenvoy.Endpoints()
	if len(e) != 12 || e["/info"] != "info.xml" || e["/admin/lib/tariff"] != "" {
		t.Fatalf("unexpected endpoints: %v", e)
	}
	delete(e, "/info")
	if _, ok := mockenvoy.Endpoints()["/info"]; !ok {
		t.Error("mutating the returned map must not affect the server")
	}
}

func TestThrowawayJWTIsWellFormed(t *testing.T) {
	if parts := strings.Split(mockenvoy.ThrowawayJWT(), "."); len(parts) != 3 {
		t.Errorf("want 3 segments, got %d", len(parts))
	}
}
