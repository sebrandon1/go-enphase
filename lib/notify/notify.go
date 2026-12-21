// Package notify delivers alerts to webhook, ntfy and Slack endpoints. It does
// not import go-enphase/lib.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/sebrandon1/go-toolbox/retry"
)

// Severity levels.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// Alert is one notification. Resolved marks a condition that has cleared.
type Alert struct {
	// Key identifies the condition for de-duplication, e.g. "alarm:42".
	Key      string `json:"key"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Resolved bool   `json:"resolved"`
}

// Notifier delivers an alert to one destination.
type Notifier interface {
	Notify(ctx context.Context, a Alert) error
}

const (
	maxAttempts = 3
	baseDelay   = 500 * time.Millisecond
	maxDelay    = 5 * time.Second
	userAgent   = "go-enphase"
)

// retryable retries server errors and rate limiting but never other 4xx:
// a rejected payload or bad credentials will not improve on a retry.
func retryable(code int) bool { return code == http.StatusTooManyRequests || code >= 500 }

func httpClient() *http.Client { return &http.Client{Timeout: 15 * time.Second} }

// post sends body with retries. delay is a parameter so tests can be quick.
func post(ctx context.Context, hc *http.Client, delay time.Duration, url string, body []byte, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := retry.Do(ctx, hc, req,
		retry.WithMaxAttempts(maxAttempts),
		retry.WithBaseDelay(delay),
		retry.WithHTTPMaxDelay(maxDelay),
		retry.WithRetryMethods(http.MethodPost),
		retry.WithRetryStatus(retryable),
		retry.WithJitter(func(d time.Duration) time.Duration { return d }),
	)
	if err != nil {
		return redact(url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("notification rejected: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// redact removes the destination URL (which may embed a secret token) from errors.
func redact(url string, err error) error {
	if err == nil {
		return nil
	}
	return errors.New(strings.ReplaceAll(err.Error(), url, "<url>"))
}

// Webhook POSTs the alert as JSON.
type Webhook struct {
	URL    string
	client *http.Client
	delay  time.Duration
}

// NewWebhook returns a generic JSON webhook notifier.
func NewWebhook(url string) *Webhook {
	return &Webhook{URL: url, client: httpClient(), delay: baseDelay}
}

// Notify implements Notifier.
func (w *Webhook) Notify(ctx context.Context, a Alert) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return post(ctx, w.client, w.delay, w.URL, b, map[string]string{"Content-Type": "application/json"})
}

// Ntfy publishes to an ntfy topic URL such as https://ntfy.sh/my-topic.
type Ntfy struct {
	URL    string
	Token  string // optional bearer token for protected topics
	client *http.Client
	delay  time.Duration
}

// NewNtfy returns an ntfy notifier.
func NewNtfy(url, token string) *Ntfy {
	return &Ntfy{URL: url, Token: token, client: httpClient(), delay: baseDelay}
}

var ntfyPriority = map[string]string{SeverityInfo: "default", SeverityWarning: "high", SeverityCritical: "urgent"}

// Notify implements Notifier.
func (n *Ntfy) Notify(ctx context.Context, a Alert) error {
	h := map[string]string{"Title": headerSafe(a.Title), "Priority": ntfyPriority[a.Severity]}
	if a.Resolved {
		h["Tags"] = "white_check_mark"
		h["Priority"] = "default"
	} else {
		h["Tags"] = "warning"
	}
	if n.Token != "" {
		h["Authorization"] = "Bearer " + n.Token
	}
	return post(ctx, n.client, n.delay, n.URL, []byte(a.Message), h)
}

// headerSafe strips characters that cannot appear in an HTTP header value.
func headerSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// Slack posts to a Slack incoming-webhook URL.
type Slack struct {
	URL    string
	client *http.Client
	delay  time.Duration
}

// NewSlack returns a Slack incoming-webhook notifier.
func NewSlack(url string) *Slack { return &Slack{URL: url, client: httpClient(), delay: baseDelay} }

// Notify implements Notifier.
func (s *Slack) Notify(ctx context.Context, a Alert) error {
	icon := ":warning:"
	if a.Resolved {
		icon = ":white_check_mark:"
	} else if a.Severity == SeverityCritical {
		icon = ":rotating_light:"
	}
	b, err := json.Marshal(map[string]string{"text": fmt.Sprintf("%s *%s*\n%s", icon, a.Title, a.Message)})
	if err != nil {
		return err
	}
	return post(ctx, s.client, s.delay, s.URL, b, map[string]string{"Content-Type": "application/json"})
}

// Multi fans an alert out to several notifiers, returning every failure.
type Multi []Notifier

// Notify implements Notifier.
func (m Multi) Notify(ctx context.Context, a Alert) error {
	var errs []error
	for _, n := range m {
		if err := n.Notify(ctx, a); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// New builds a notifier by name ("webhook", "ntfy" or "slack") from its URL.
func New(kind, url, token string) (Notifier, error) {
	if url == "" {
		return nil, fmt.Errorf("no URL configured for %s notifications", kind)
	}
	switch kind {
	case "webhook":
		return NewWebhook(url), nil
	case "ntfy":
		return NewNtfy(url, token), nil
	case "slack":
		return NewSlack(url), nil
	}
	return nil, fmt.Errorf("unknown notifier %q (want webhook, ntfy or slack)", kind)
}
