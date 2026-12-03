package lib

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestClientsNegotiatePostQuantumKeyExchange guards against changes that would
// stop the library's HTTP clients from offering the hybrid post-quantum key
// exchange X25519MLKEM768. Examples: setting CurvePreferences, pinning
// MaxVersion below TLS 1.3, lowering the go directive, or GODEBUG=tlsmlkem=0.
//
// The test server accepts only X25519MLKEM768. A client that doesn't offer it
// fails the handshake.
func TestClientsNegotiatePostQuantumKeyExchange(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.X25519MLKEM768},
	}
	srv.StartTLS()
	defer srv.Close()

	tests := []struct {
		name   string
		client func(t *testing.T) *Client
	}{
		{"cloud client", func(t *testing.T) *Client {
			c, err := NewClient("key", "token")
			if err != nil {
				t.Fatal(err)
			}
			return c
		}},
		{"envoy client (insecure)", func(t *testing.T) *Client {
			c, err := NewEnvoyClient("127.0.0.1", "token")
			if err != nil {
				t.Fatal(err)
			}
			return c
		}},
		{"client with WithInsecureSkipVerify", func(t *testing.T) *Client {
			c, err := NewClientWithOptions("key", "token", WithInsecureSkipVerify(true))
			if err != nil {
				t.Fatal(err)
			}
			return c
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hc := trustServer(t, tt.client(t).HTTPClient, srv)
			resp, err := hc.Get(srv.URL)
			if err != nil {
				t.Fatalf("handshake with ML-KEM-only server failed (client no longer offers X25519MLKEM768?): %v", err)
			}
			defer resp.Body.Close()

			if resp.TLS == nil {
				t.Fatal("response has no TLS connection state")
			}
			if resp.TLS.CurveID != tls.X25519MLKEM768 {
				t.Errorf("negotiated key exchange %s, want %s", resp.TLS.CurveID, tls.X25519MLKEM768)
			}
		})
	}
}

// trustServer returns a copy of hc whose transport also trusts srv's
// certificate. It copies the client's TLS config and adds only RootCAs, so
// the key exchange settings under test stay the same.
func trustServer(t *testing.T, hc *http.Client, srv *httptest.Server) *http.Client {
	t.Helper()
	inner := innerTransport(hc.Transport)
	if inner == nil {
		t.Fatalf("client transport is %T, want *http.Transport", hc.Transport)
	}
	tr := inner.Clone()
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{} //nolint:gosec
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	tr.TLSClientConfig.RootCAs = pool
	return &http.Client{Transport: tr, Timeout: hc.Timeout}
}
