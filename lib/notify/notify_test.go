package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type capture struct {
	hits    atomic.Int32
	bodies  []string
	headers []http.Header
}

func server(t *testing.T, statuses ...int) (*httptest.Server, *capture) {
	t.Helper()
	c := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(c.hits.Add(1))
		b, _ := io.ReadAll(r.Body)
		c.bodies = append(c.bodies, string(b))
		c.headers = append(c.headers, r.Header.Clone())
		code := http.StatusOK
		if n <= len(statuses) {
			code = statuses[n-1]
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

var sample = Alert{Key: "k", Severity: SeverityCritical, Title: "Panel down", Message: "Check it"}

func fast(w *Webhook) *Webhook { w.delay = time.Millisecond; return w }

func TestWebhookSendsJSON(t *testing.T) {
	srv, c := server(t)
	if err := fast(NewWebhook(srv.URL)).Notify(context.Background(), sample); err != nil {
		t.Fatal(err)
	}
	var got Alert
	if err := json.Unmarshal([]byte(c.bodies[0]), &got); err != nil || got != sample {
		t.Errorf("body = %q (%v)", c.bodies[0], err)
	}
	if c.headers[0].Get("Content-Type") != "application/json" {
		t.Error("missing JSON content type")
	}
}

func TestRetriesServerErrorsWithFullBodyEachTime(t *testing.T) {
	srv, c := server(t, 503, 500)
	if err := fast(NewWebhook(srv.URL)).Notify(context.Background(), sample); err != nil {
		t.Fatalf("should succeed on the third attempt: %v", err)
	}
	if c.hits.Load() != 3 {
		t.Errorf("hits = %d, want 3", c.hits.Load())
	}
	for i, b := range c.bodies {
		if b != c.bodies[0] || b == "" {
			t.Errorf("attempt %d body %q differs from first %q", i, b, c.bodies[0])
		}
	}
}

func TestDoesNotRetryClientErrors(t *testing.T) {
	for _, code := range []int{400, 401, 403, 404} {
		srv, c := server(t, code, code, code)
		err := fast(NewWebhook(srv.URL)).Notify(context.Background(), sample)
		if err == nil || !strings.Contains(err.Error(), "rejected") {
			t.Errorf("%d: err = %v", code, err)
		}
		if c.hits.Load() != 1 {
			t.Errorf("%d: hits = %d, want 1 (no retry)", code, c.hits.Load())
		}
	}
}

func TestGivesUpAfterMaxAttemptsAndHidesURL(t *testing.T) {
	srv, c := server(t, 500, 500, 500, 500)
	w := fast(NewWebhook(srv.URL + "/secret-token-path"))
	err := w.Notify(context.Background(), sample)
	if err == nil {
		t.Fatal("expected error")
	}
	if c.hits.Load() != maxAttempts {
		t.Errorf("hits = %d, want %d", c.hits.Load(), maxAttempts)
	}
	if strings.Contains(err.Error(), "secret-token-path") {
		t.Errorf("error leaks the destination URL: %v", err)
	}
}

func TestUnreachableErrorHidesURL(t *testing.T) {
	w := fast(NewWebhook("http://127.0.0.1:1/hook-secret"))
	err := w.Notify(context.Background(), sample)
	if err == nil || strings.Contains(err.Error(), "hook-secret") {
		t.Errorf("err = %v", err)
	}
}

func TestCanceledContextStops(t *testing.T) {
	srv, _ := server(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := fast(NewWebhook(srv.URL)).Notify(ctx, sample); err == nil {
		t.Error("expected context error")
	}
}

func TestNtfyHeadersAndBody(t *testing.T) {
	srv, c := server(t)
	n := NewNtfy(srv.URL, "tok")
	n.delay = time.Millisecond
	a := Alert{Title: "Line1\r\nInjected: x", Message: "body text", Severity: SeverityCritical}
	if err := n.Notify(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	h := c.headers[0]
	if c.bodies[0] != "body text" || h.Get("Priority") != "urgent" || h.Get("Tags") != "warning" || h.Get("Authorization") != "Bearer tok" {
		t.Errorf("headers=%v body=%q", h, c.bodies[0])
	}
	if strings.ContainsAny(h.Get("Title"), "\r\n") || h.Get("Injected") != "" {
		t.Errorf("header injection not neutralized: %q", h.Get("Title"))
	}

	a.Resolved = true
	_ = n.Notify(context.Background(), a)
	if c.headers[1].Get("Tags") != "white_check_mark" || c.headers[1].Get("Priority") != "default" {
		t.Errorf("resolved headers = %v", c.headers[1])
	}
	n.Token = ""
	_ = n.Notify(context.Background(), sample)
	if c.headers[2].Get("Authorization") != "" {
		t.Error("no token, no Authorization header")
	}
}

func TestSlackPayload(t *testing.T) {
	srv, c := server(t)
	s := NewSlack(srv.URL)
	s.delay = time.Millisecond
	if err := s.Notify(context.Background(), sample); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	_ = json.Unmarshal([]byte(c.bodies[0]), &got)
	if !strings.Contains(got["text"], "Panel down") || !strings.Contains(got["text"], ":rotating_light:") {
		t.Errorf("text = %q", got["text"])
	}
	r := sample
	r.Resolved = true
	_ = s.Notify(context.Background(), r)
	if !strings.Contains(c.bodies[1], "white_check_mark") {
		t.Errorf("resolved body = %q", c.bodies[1])
	}
	w := sample
	w.Severity = SeverityWarning
	_ = s.Notify(context.Background(), w)
	if !strings.Contains(c.bodies[2], ":warning:") {
		t.Errorf("warning body = %q", c.bodies[2])
	}
}

type recorder struct {
	got []Alert
	err error
}

func (r *recorder) Notify(_ context.Context, a Alert) error { r.got = append(r.got, a); return r.err }

func TestMultiDeliversToAllAndJoinsErrors(t *testing.T) {
	ok := &recorder{}
	bad := &recorder{err: io.ErrUnexpectedEOF}
	err := Multi{bad, ok}.Notify(context.Background(), sample)
	if err == nil || len(ok.got) != 1 {
		t.Errorf("err=%v delivered=%d (a failing notifier must not block the rest)", err, len(ok.got))
	}
	if err := (Multi{}).Notify(context.Background(), sample); err != nil {
		t.Errorf("empty multi: %v", err)
	}
}

func TestNew(t *testing.T) {
	for _, kind := range []string{"webhook", "ntfy", "slack"} {
		if n, err := New(kind, "http://x", "t"); err != nil || n == nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if _, err := New("webhook", "", ""); err == nil {
		t.Error("missing URL must fail")
	}
	if _, err := New("pager", "http://x", ""); err == nil || !strings.Contains(err.Error(), "unknown notifier") {
		t.Errorf("unknown kind: %v", err)
	}
}
