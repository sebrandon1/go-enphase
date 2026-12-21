package lib

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, u string) int {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestAuthorizeURL(t *testing.T) {
	u, err := url.Parse(AuthorizeURL("cid", "http://127.0.0.1:9/cb", "st"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Path != "/oauth/authorize" || q.Get("client_id") != "cid" || q.Get("redirect_uri") != "http://127.0.0.1:9/cb" ||
		q.Get("state") != "st" || q.Get("response_type") != "code" {
		t.Errorf("unexpected URL %s", u)
	}
}

func TestNewOAuthStateIsUnique(t *testing.T) {
	a, _ := NewOAuthState()
	b, _ := NewOAuthState()
	if len(a) != 32 || a == b {
		t.Errorf("states %q %q", a, b)
	}
}

func TestCallbackServerAcceptsMatchingState(t *testing.T) {
	cs, err := NewCallbackServer("127.0.0.1:0", "/callback", "good")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if !strings.HasPrefix(cs.RedirectURI, "http://127.0.0.1:") {
		t.Errorf("RedirectURI = %q", cs.RedirectURI)
	}
	if status := get(t, cs.RedirectURI+"?code=abc&state=good"); status != http.StatusOK {
		t.Errorf("status = %d", status)
	}
	code, err := cs.Wait(context.Background())
	if err != nil || code != "abc" {
		t.Errorf("code=%q err=%v", code, err)
	}
}

func TestCallbackServerRejectsBadRequests(t *testing.T) {
	tests := []struct {
		name, query string
		wantStatus  int
		wantErr     func(error) bool
	}{
		{"wrong state", "?code=abc&state=evil", http.StatusBadRequest, func(e error) bool { return errors.Is(e, ErrOAuthState) }},
		{"missing state", "?code=abc", http.StatusBadRequest, func(e error) bool { return errors.Is(e, ErrOAuthState) }},
		{"denied", "?error=access_denied&state=good", http.StatusForbidden, func(e error) bool { return e != nil && strings.Contains(e.Error(), "access_denied") }},
		{"no code", "?state=good", http.StatusBadRequest, func(e error) bool { return e != nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs, err := NewCallbackServer("127.0.0.1:0", "/callback", "good")
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			if status := get(t, cs.RedirectURI+tt.query); status != tt.wantStatus {
				t.Errorf("status = %d, want %d", status, tt.wantStatus)
			}
			code, err := cs.Wait(context.Background())
			if code != "" || !tt.wantErr(err) {
				t.Errorf("code=%q err=%v", code, err)
			}
		})
	}
}

func TestCallbackServerOnlyFirstResultCounts(t *testing.T) {
	cs, _ := NewCallbackServer("127.0.0.1:0", "/callback", "good")
	defer cs.Close()
	get(t, cs.RedirectURI+"?state=evil")
	get(t, cs.RedirectURI+"?code=late&state=good") // must not block or overwrite
	if _, err := cs.Wait(context.Background()); !errors.Is(err, ErrOAuthState) {
		t.Errorf("err = %v, want the first (rejected) result", err)
	}
}

func TestCallbackServerWaitHonorsContext(t *testing.T) {
	cs, _ := NewCallbackServer("127.0.0.1:0", "/callback", "s")
	defer cs.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := cs.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}

func TestCallbackServerListenError(t *testing.T) {
	first, _ := NewCallbackServer("127.0.0.1:0", "/callback", "s")
	defer first.Close()
	addr := strings.TrimSuffix(strings.TrimPrefix(first.RedirectURI, "http://"), "/callback")
	if _, err := NewCallbackServer(addr, "/callback", "s"); err == nil {
		t.Error("expected error binding a port that is in use")
	}
}
