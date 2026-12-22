package lib

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// AuthorizeURL builds the Enlighten OAuth2 authorization URL.
func AuthorizeURL(clientID, redirectURI, state string) string {
	q := url.Values{
		"response_type": {"code"},
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"state":         {state},
	}
	return CloudBaseURL + "/oauth/authorize?" + q.Encode()
}

// NewOAuthState returns an unguessable state value for CSRF protection.
func NewOAuthState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ErrOAuthState is returned when the callback's state does not match.
var ErrOAuthState = errors.New("oauth callback state mismatch")

// CallbackServer receives the OAuth redirect on a loopback address.
type CallbackServer struct {
	// RedirectURI is the URL to register and pass as redirect_uri.
	RedirectURI string

	srv   *http.Server
	codes chan callbackResult
}

type callbackResult struct {
	code string
	err  error
}

// NewCallbackServer listens on addr (use "127.0.0.1:0" for a random port) and
// serves path. Only the first callback is honored; a wrong state is rejected
// with 400 and reported to the waiter as ErrOAuthState.
func NewCallbackServer(addr, path, state string) (*CallbackServer, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}
	cs := &CallbackServer{codes: make(chan callbackResult, 1)}
	cs.RedirectURI = "http://" + l.Addr().String() + path
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var res callbackResult
		switch {
		case q.Get("state") != state:
			res.err = ErrOAuthState
			http.Error(w, "state mismatch", http.StatusBadRequest)
		case q.Get("error") != "":
			res.err = fmt.Errorf("authorization denied: %s", q.Get("error"))
			http.Error(w, "authorization denied", http.StatusForbidden)
		case q.Get("code") == "":
			res.err = fmt.Errorf("callback had no code")
			http.Error(w, "missing code", http.StatusBadRequest)
		default:
			res.code = q.Get("code")
			_, _ = w.Write([]byte("Authorization complete. You can close this tab."))
		}
		select {
		case cs.codes <- res:
		default: // already have a result
		}
	})
	cs.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = cs.srv.Serve(l) }()
	return cs, nil
}

// Wait blocks for the callback result or ctx cancellation.
func (cs *CallbackServer) Wait(ctx context.Context) (string, error) {
	select {
	case res := <-cs.codes:
		return res.code, res.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close shuts the listener down.
func (cs *CallbackServer) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = cs.srv.Shutdown(ctx)
}
