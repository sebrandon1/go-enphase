package lib

import (
	"encoding/json"
	"fmt"
	"time"
)

// RateLimitError is returned for an Enphase HTTP 409 (plan usage limit hit).
// It is deliberately not retried: the limit window will not reopen for a while.
type RateLimitError struct {
	// Period is the exhausted window, e.g. "minute" or "month".
	Period string
	// Limit is the plan's call allowance for that window, when reported.
	Limit int
	// RetryAfter is how long until the window ends; zero when unknown.
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	msg := "api usage limit reached"
	if e.Period != "" {
		msg += fmt.Sprintf(" for this %s", e.Period)
	}
	if e.Limit > 0 {
		msg += fmt.Sprintf(" (limit %d)", e.Limit)
	}
	if e.RetryAfter > 0 {
		msg += fmt.Sprintf("; try again in %s", e.RetryAfter.Round(time.Second))
	}
	return msg
}

// maxRetryAfter bounds a server-supplied window end so a bad value cannot
// produce an absurd message.
const maxRetryAfter = 32 * 24 * time.Hour

// parseRateLimit builds a RateLimitError from a 409 response body. Unknown or
// malformed bodies still yield an error with whatever could be read.
func parseRateLimit(body []byte, now time.Time) *RateLimitError {
	var b struct {
		Period    string `json:"period"`
		Limit     int    `json:"limit"`
		PeriodEnd int64  `json:"period_end"`
	}
	_ = json.Unmarshal(body, &b)
	e := &RateLimitError{Period: b.Period, Limit: b.Limit}
	if b.PeriodEnd > 0 {
		if d := time.Unix(b.PeriodEnd, 0).Sub(now); d > 0 && d <= maxRetryAfter {
			e.RetryAfter = d
		}
	}
	return e
}
