package export

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// poster sends HTTP requests with a bounded retry on transient failures
// (network errors, 429 and 5xx). Other 4xx responses are returned at once, as
// retrying a bad request or bad credentials cannot succeed.
type poster struct {
	client   *http.Client
	attempts int
	backoff  time.Duration
	sleep    func(context.Context, time.Duration) error
}

func newPoster(c *http.Client) *poster {
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	return &poster{client: c, attempts: 3, backoff: time.Second, sleep: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// do posts body to url with the headers. It never includes the URL in errors
// because it can carry credentials.
func (p *poster) do(ctx context.Context, url, contentType, body string, headers map[string]string) error {
	var last error
	for i := 0; i < p.attempts; i++ {
		if i > 0 {
			if err := p.sleep(ctx, p.backoff<<(i-1)); err != nil {
				return err
			}
		}
		retry, err := p.once(ctx, url, contentType, body, headers)
		if err == nil {
			return nil
		}
		last = err
		if !retry {
			return err
		}
	}
	return fmt.Errorf("giving up after %d attempts: %w", p.attempts, last)
}

func (p *poster) once(ctx context.Context, url, contentType, body string, headers map[string]string) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return false, errors.New("invalid sink URL")
	}
	req.Header.Set("Content-Type", contentType)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return true, errors.New("request failed (network error)")
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode/100 == 2 {
		return false, nil
	}
	retry = resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
	return retry, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
}
