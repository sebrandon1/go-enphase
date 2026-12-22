package lib

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseRateLimit(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	tests := []struct {
		name string
		body string
		want RateLimitError
	}{
		{"full", `{"period":"minute","limit":10,"period_end":1000045}`, RateLimitError{"minute", 10, 45 * time.Second}},
		{"month", `{"period":"month","limit":1000}`, RateLimitError{Period: "month", Limit: 1000}},
		{"period end in the past", `{"period":"minute","period_end":999000}`, RateLimitError{Period: "minute"}},
		{"absurd period end ignored", `{"period_end":9999999999}`, RateLimitError{}},
		{"not json", `<html>`, RateLimitError{}},
		{"empty", ``, RateLimitError{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := *parseRateLimit([]byte(tt.body), now); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRateLimitErrorMessage(t *testing.T) {
	e := &RateLimitError{Period: "minute", Limit: 10, RetryAfter: 42 * time.Second}
	for _, want := range []string{"minute", "10", "42s"} {
		if !strings.Contains(e.Error(), want) {
			t.Errorf("%q missing %q", e.Error(), want)
		}
	}
	if (&RateLimitError{}).Error() == "" {
		t.Error("zero value must still produce a message")
	}
}

func TestCloud409ReturnsRateLimitErrorWithoutRetry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"Too many requests","period":"minute","limit":10}`))
	}))
	defer srv.Close()
	orig := CloudBaseURL
	CloudBaseURL = srv.URL
	defer func() { CloudBaseURL = orig }()

	c, _ := NewClient("k", "t")
	_, err := c.ListSystems()
	var rle *RateLimitError
	if !errors.As(err, &rle) || rle.Period != "minute" || rle.Limit != 10 {
		t.Fatalf("err = %v, want RateLimitError(minute, 10)", err)
	}
	if hits.Load() != 1 {
		t.Errorf("server hit %d times, want 1 (no retry storm)", hits.Load())
	}
}
