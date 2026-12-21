package lib

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// sseTestServer creates a TLS test server that sends the provided SSE data lines and
// then optionally blocks until the provided channel is closed.
func sseTestServer(t *testing.T, events []string, block <-chan struct{}) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("ResponseWriter does not support Flusher")
			return
		}
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
			flusher.Flush()
		}
		if block != nil {
			<-block
		}
	}))
}

// envoyClientForTLSServer creates a Client wired to the given TLS test server.
func envoyClientForTLSServer(server *httptest.Server) *Client {
	hostPort := server.Listener.Addr().String()
	return &Client{
		EnvoyIP:    hostPort,
		HTTPClient: &http.Client{Transport: server.Client().Transport},
	}
}

func TestStreamMeterMissingEnvoyIP(t *testing.T) {
	client := &Client{HTTPClient: newHTTPClientWithTLS(false)}
	var gotErr error
	client.StreamMeter(context.Background(), func(ev *StreamMeterEvent, err error) {
		if gotErr == nil {
			gotErr = err
		}
	})
	if gotErr == nil {
		t.Error("Expected error for missing envoy IP, got nil")
	}
}

func TestStreamMeterSuccess(t *testing.T) {
	events := []string{
		`{"eid":1,"timestamp":1000,"activePower":100.0,"apparentPower":110.5,"reactivePower":20.5,"rmsCurrent":0.46,"rmsVoltage":241.2,"pwrFactor":0.98,"frequency":60.01}`,
		`{"eid":1,"timestamp":1001,"activePower":200.0}`,
		`{"eid":1,"timestamp":1002,"activePower":300.0}`,
	}
	server := sseTestServer(t, events, nil)
	defer server.Close()

	client := envoyClientForTLSServer(server)

	var received []*StreamMeterEvent
	err := client.streamMeterOnce(context.Background(), func(ev *StreamMeterEvent, e error) {
		if e == nil {
			received = append(received, ev)
		}
	})
	if err != nil {
		t.Fatalf("streamMeterOnce returned error: %v", err)
	}
	if len(received) != 3 {
		t.Fatalf("Expected 3 events, got %d", len(received))
	}
	if received[0].ActPower != 100.0 {
		t.Errorf("Expected first event ActPower 100.0, got %f", received[0].ActPower)
	}
	if received[2].ActPower != 300.0 {
		t.Errorf("Expected third event ActPower 300.0, got %f", received[2].ActPower)
	}
	first := received[0]
	if first.ApprntPwr != 110.5 || first.ReactPwr != 20.5 || first.RmsCurrent != 0.46 ||
		first.RmsVoltage != 241.2 || first.PwrFactor != 0.98 || first.Frequency != 60.01 {
		t.Errorf("Extended SSE fields not populated: %+v", first)
	}
}

func TestStreamMeterContextCancel(t *testing.T) {
	// Server sends events in a loop until the client disconnects.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		for {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			fmt.Fprintf(w, "data: {\"eid\":1,\"timestamp\":1000,\"activePower\":100.0}\n\n")
			flusher.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}))
	defer server.Close()

	client := envoyClientForTLSServer(server)
	ctx, cancel := context.WithCancel(context.Background())

	received := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.StreamMeter(ctx, func(ev *StreamMeterEvent, err error) {
			if ev != nil {
				received++
				cancel()
			}
		})
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("StreamMeter did not return after context cancel")
	}
	if received < 1 {
		t.Errorf("Expected at least 1 event before cancel, got %d", received)
	}
}

func TestStreamMeterMalformedEvent(t *testing.T) {
	events := []string{
		`not valid json`,
		`{"eid":1,"timestamp":1000,"activePower":100.0}`,
	}
	server := sseTestServer(t, events, nil)
	defer server.Close()

	client := envoyClientForTLSServer(server)

	var mu sync.Mutex
	var goodCount, errCount int
	err := client.streamMeterOnce(context.Background(), func(ev *StreamMeterEvent, e error) {
		mu.Lock()
		defer mu.Unlock()
		if e != nil {
			errCount++
		} else {
			goodCount++
		}
	})
	if err != nil {
		t.Fatalf("streamMeterOnce returned unexpected error: %v", err)
	}
	if goodCount != 1 {
		t.Errorf("Expected 1 good event, got %d", goodCount)
	}
	if errCount != 1 {
		t.Errorf("Expected 1 parse error, got %d", errCount)
	}
}

func TestStreamMeterLargeEvent(t *testing.T) {
	// Build a valid JSON event whose wire size exceeds the default 64 KB scanner
	// buffer. The extra bytes live in a padding field ignored by StreamMeterEvent.
	padding := strings.Repeat("x", 70_000)
	bigEvent := fmt.Sprintf(`{"eid":42,"timestamp":9999,"activePower":123.0,"_pad":%q}`, padding)
	if len(bigEvent) <= bufio.MaxScanTokenSize {
		t.Fatalf("test event too small (%d bytes); increase padding", len(bigEvent))
	}

	server := sseTestServer(t, []string{bigEvent}, nil)
	defer server.Close()

	client := envoyClientForTLSServer(server)

	var received []*StreamMeterEvent
	var parseErr error
	err := client.streamMeterOnce(context.Background(), func(ev *StreamMeterEvent, e error) {
		if e != nil {
			parseErr = e
		} else {
			received = append(received, ev)
		}
	})
	if err != nil {
		t.Fatalf("streamMeterOnce returned scanner error: %v", err)
	}
	if parseErr != nil {
		t.Fatalf("handler received parse error: %v", parseErr)
	}
	if len(received) != 1 {
		t.Fatalf("expected 1 event, got %d", len(received))
	}
	if received[0].EID != 42 || received[0].ActPower != 123.0 {
		t.Errorf("event fields wrong: got eid=%d activePower=%f", received[0].EID, received[0].ActPower)
	}
}

func TestStreamMeterUnauthorized(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		status := status
		t.Run(fmt.Sprintf("HTTP%d", status), func(t *testing.T) {
			requests := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.WriteHeader(status)
			}))
			defer server.Close()

			client := envoyClientForTLSServer(server)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			var gotErr error
			client.StreamMeter(ctx, func(ev *StreamMeterEvent, err error) {
				if err != nil && gotErr == nil {
					gotErr = err
				}
			})

			if requests != 1 {
				t.Errorf("expected exactly 1 request, got %d", requests)
			}
			if !errors.Is(gotErr, ErrStreamUnauthorized) {
				t.Errorf("expected ErrStreamUnauthorized, got %v", gotErr)
			}
		})
	}
}

func TestStreamMeterBackoffReset(t *testing.T) {
	// Server closes after each event; backoff should reset so we see many reconnects quickly.
	requests := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		fmt.Fprintf(w, "data: {\"eid\":1,\"timestamp\":1000,\"activePower\":1.0}\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	client := envoyClientForTLSServer(server)
	ctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
	defer cancel()

	client.StreamMeter(ctx, func(ev *StreamMeterEvent, err error) {})

	// With backoff reset to 1s after each event, we expect at least 3 connections in 3.5s.
	if requests < 3 {
		t.Errorf("expected at least 3 reconnects (backoff reset), got %d", requests)
	}
}

func TestStreamMeterReconnect(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	events := []string{`{"eid":1,"timestamp":1000,"activePower":100.0}`}

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		attempt := attempts
		mu.Unlock()

		if attempt == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
			flusher.Flush()
		}
	}))
	defer server.Close()

	client := envoyClientForTLSServer(server)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	received := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.StreamMeter(ctx, func(ev *StreamMeterEvent, err error) {
			if ev != nil {
				received++
				cancel()
			}
		})
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("StreamMeter did not receive event after reconnect")
	}
	if received != 1 {
		t.Errorf("Expected 1 event after reconnect, got %d", received)
	}
	if attempts < 2 {
		t.Errorf("Expected at least 2 attempts (reconnect), got %d", attempts)
	}
}

func TestReconnectError(t *testing.T) {
	inner := errors.New("connection refused")
	err := error(&ReconnectError{Delay: 4 * time.Second, Err: inner})
	if got := err.Error(); got != "stream disconnected, reconnecting in 4s: connection refused" {
		t.Errorf("message = %q", got)
	}
	var re *ReconnectError
	if !errors.As(err, &re) || re.Delay != 4*time.Second || !errors.Is(err, inner) {
		t.Errorf("errors.As/Is failed: %+v", re)
	}
}
