// Package mockenvoy provides a fixture-driven fake Enphase Envoy gateway for
// tests and offline development. It serves the local Envoy endpoints that
// go-enphase uses over TLS, including the /stream/meter SSE feed.
//
// The package deliberately does not import go-enphase/lib so that lib's own
// tests can use it without an import cycle.
package mockenvoy

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
)

//go:embed testdata
var fixtures embed.FS

// Firmware selects which fixture set the server serves.
type Firmware string

const (
	// Metered is a gateway with production and net-consumption meters.
	Metered Firmware = "metered"
	// NonMetered is an inverter-only system: no consumption, empty meter lists.
	NonMetered Firmware = "non-metered"
	// NoMeters is older firmware that has no /ivp/meters endpoints at all (404).
	NoMeters Firmware = "no-meters"
)

// DefaultStreamInterval is the SSE event cadence unless overridden.
const DefaultStreamInterval = 100 * time.Millisecond

const (
	pathInfo          = "/info"
	pathProduction    = "/production.json"
	pathSensors       = "/ivp/sensors/readings_object"
	pathAPIProduction = "/api/v1/production"
	pathInverters     = "/api/v1/production/inverters"
	pathMeters        = "/ivp/meters"
	pathMeterReadings = "/ivp/meters/readings"
	pathStreamMeter   = "/stream/meter"

	pathEnsembleInventory = "/ivp/ensemble/inventory"
	pathEnsemblePower     = "/ivp/ensemble/power"
	pathEnsembleSecCtrl   = "/ivp/ensemble/secctrl"
	pathEnsembleRelay     = "/ivp/ensemble/relay"
	pathLiveData          = "/ivp/livedata/status"
	pathTariff            = "/admin/lib/tariff"
	contentTypeJSON       = "application/json"
	contentTypeXML        = "application/xml"
	headerAuthorize       = "Authorization"
	bearerPrefix          = "Bearer "
)

// routes maps a request path to its fixture file name.
var routes = map[string]string{
	pathProduction:    "production.json",
	pathSensors:       "sensors.json",
	pathAPIProduction: "api_production.json",
	pathInverters:     "inverters.json",
	pathMeters:        "meters.json",
	pathMeterReadings: "meter_readings.json",
	pathInfo:          "info.xml",

	pathEnsembleInventory: "ensemble_inventory.json",
	pathEnsemblePower:     "ensemble_power.json",
	pathEnsembleSecCtrl:   "ensemble_secctrl.json",
	pathEnsembleRelay:     "ensemble_relay.json",
	pathLiveData:          "livedata_status.json",
	pathTariff:            "tariff.json",
}

// sharedFixtures are not duplicated per firmware; they fall back to Metered.
var sharedFixtures = map[string]bool{
	"api_production.json": true,
	"inverters.json":      true,
}

// meterPaths are the endpoints that do not exist on NoMeters firmware.
var meterPaths = map[string]bool{pathMeters: true, pathMeterReadings: true}

type config struct {
	firmware Firmware
	interval time.Duration
	port     int
}

// Option configures a Server.
type Option func(*config)

// WithFirmware selects the fixture set (default Metered).
func WithFirmware(fw Firmware) Option { return func(c *config) { c.firmware = fw } }

// WithStreamInterval sets the SSE event cadence (default DefaultStreamInterval).
func WithStreamInterval(d time.Duration) Option { return func(c *config) { c.interval = d } }

// WithPort binds 127.0.0.1:port instead of a random free port.
func WithPort(port int) Option { return func(c *config) { c.port = port } }

// ParseFirmware validates a firmware name.
func ParseFirmware(name string) (Firmware, error) {
	fw := Firmware(name)
	if _, err := fixtures.ReadDir("testdata/" + name); err != nil || name == "" {
		return "", fmt.Errorf("unknown firmware %q (want %s, %s or %s)", name, Metered, NonMetered, NoMeters)
	}
	return fw, nil
}

// Endpoints returns a copy of the served path to fixture-file-name table.
// Record mode uses it to know which endpoints to capture.
func Endpoints() map[string]string {
	out := make(map[string]string, len(routes))
	for k, v := range routes {
		out[k] = v
	}
	// The tariff holds site and utility details that scrubbing cannot reliably
	// anonymize, so record mode never captures it.
	delete(out, pathTariff)
	return out
}

// Server is a fake Envoy gateway listening on a local TLS port.
type Server struct {
	// URL is the base URL including the https:// scheme.
	URL string

	srv *httptest.Server
	cfg config
}

// NewServer starts a mock Envoy and panics on misconfiguration (unknown
// firmware or unavailable port), which is a programming error in tests. Use
// Listen to get an error instead. Callers must call Close.
func NewServer(opts ...Option) *Server {
	s, err := Listen(opts...)
	if err != nil {
		panic("mockenvoy: " + err.Error())
	}
	return s
}

// Listen starts a mock Envoy, returning an error for an unknown firmware or a
// port that cannot be bound. Callers must call Close.
func Listen(opts ...Option) (*Server, error) {
	cfg := config{firmware: Metered, interval: DefaultStreamInterval}
	for _, o := range opts {
		o(&cfg)
	}
	if _, err := ParseFirmware(string(cfg.firmware)); err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg}
	s.srv = httptest.NewUnstartedServer(s.handler())
	if cfg.port != 0 {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.port))
		if err != nil {
			return nil, fmt.Errorf("listen on port %d: %w", cfg.port, err)
		}
		_ = s.srv.Listener.Close()
		s.srv.Listener = l
	}
	s.srv.StartTLS()
	s.URL = s.srv.URL
	return s, nil
}

// Host returns host:port without a scheme, suitable for an Envoy client's EnvoyIP.
func (s *Server) Host() string { return strings.TrimPrefix(s.URL, "https://") }

// HTTPClient returns a client that trusts the server's certificate.
func (s *Server) HTTPClient() *http.Client { return s.srv.Client() }

// Close shuts the server down, waiting for open requests (including SSE
// streams, which end when their client disconnects).
func (s *Server) Close() { s.srv.Close() }

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	for path := range routes {
		mux.HandleFunc(path, s.serveFixture)
	}
	mux.HandleFunc(pathStreamMeter, s.serveStream)
	return mux
}

// authorized reports whether the request carries a well-formed bearer JWT.
func authorized(r *http.Request) bool {
	h := r.Header.Get(headerAuthorize)
	if !strings.HasPrefix(h, bearerPrefix) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(h, bearerPrefix), ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
	}
	return true
}

func (s *Server) serveFixture(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != pathInfo && !authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.cfg.firmware == NoMeters && meterPaths[r.URL.Path] {
		http.NotFound(w, r)
		return
	}
	body, err := s.fixture(routes[r.URL.Path])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == pathInfo {
		w.Header().Set("Content-Type", contentTypeXML)
	} else {
		w.Header().Set("Content-Type", contentTypeJSON)
	}
	_, _ = w.Write(body)
}

// fixture loads a file for the configured firmware, falling back to the
// shared Metered copy for fixtures that do not vary.
func (s *Server) fixture(name string) ([]byte, error) {
	body, err := fixtures.ReadFile("testdata/" + string(s.cfg.firmware) + "/" + name)
	if err != nil && sharedFixtures[name] {
		return fixtures.ReadFile("testdata/" + string(Metered) + "/" + name)
	}
	return body, err
}

// serveStream emits an SSE meter event every interval until the client disconnects.
func (s *Server) serveStream(w http.ResponseWriter, r *http.Request) {
	if !authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ticker := time.NewTicker(s.cfg.interval)
	defer ticker.Stop()
	for n := 0; ; n++ {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			ev := map[string]any{
				"eid":           704643328,
				"timestamp":     time.Now().Unix(),
				"activePower":   735.5 + float64(n%10),
				"apparentPower": 748.9,
				"reactivePower": -120.4,
				"rmsCurrent":    3.1,
				"rmsVoltage":    241.2,
				"pwrFactor":     0.98,
				"frequency":     60.0,
			}
			b, _ := json.Marshal(ev)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ThrowawayJWT returns an unsigned, well-formed JWT with a far-future expiry.
// The mock accepts any well-formed token; this is a convenience for callers.
func ThrowawayJWT() string {
	enc := base64.RawURLEncoding.EncodeToString
	header := enc([]byte(`{"alg":"none","typ":"JWT"}`))
	exp := time.Now().Add(365 * 24 * time.Hour).Unix()
	claims := enc([]byte(fmt.Sprintf(`{"iss":"mockenvoy","exp":%d}`, exp)))
	return header + "." + claims + ".mock"
}
