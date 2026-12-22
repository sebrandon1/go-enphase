// Package mockcloud provides a fixture-driven fake of the Enphase cloud API v4
// for tests and offline development. Point lib.CloudBaseURL at Server.URL.
//
// The package does not import go-enphase/lib so lib's own tests can use it.
package mockcloud

import (
	"embed"
	"net/http"
	"net/http/httptest"
)

//go:embed testdata
var fixtures embed.FS

// SystemID is the only system the mock knows; other IDs return 404.
const SystemID = "1234567"

const systemPrefix = "/api/v4/systems/{id}"

// endpoints maps a route pattern to its fixture file.
var endpoints = map[string]string{
	"/api/v4/systems":                           "systems.json",
	systemPrefix:                                "system.json",
	systemPrefix + "/summary":                   "summary.json",
	systemPrefix + "/devices":                   "devices.json",
	systemPrefix + "/energy_lifetime":           "energy_lifetime.json",
	systemPrefix + "/consumption_lifetime":      "consumption_lifetime.json",
	systemPrefix + "/energy_import_lifetime":    "energy_import_lifetime.json",
	systemPrefix + "/energy_export_lifetime":    "energy_export_lifetime.json",
	systemPrefix + "/battery_lifetime":          "battery_lifetime.json",
	systemPrefix + "/production_meter_readings": "production_meter_readings.json",
	systemPrefix + "/latest_telemetry":          "latest_telemetry.json",
	systemPrefix + "/open_alarms":               "open_alarms.json",
	systemPrefix + "/open_events":               "open_events.json",
	"/api/v4/systems/event_types":               "event_types.json",
}

// Server is a fake Enphase cloud API.
type Server struct {
	// URL is the base URL; assign it to lib.CloudBaseURL.
	URL string

	srv *httptest.Server
}

// NewServer starts a mock cloud API. Callers must call Close.
func NewServer() *Server {
	mux := http.NewServeMux()
	for pattern, file := range endpoints {
		mux.HandleFunc("GET "+pattern, serve(file))
	}
	s := &Server{srv: httptest.NewServer(mux)}
	s.URL = s.srv.URL
	return s
}

// Close shuts the server down.
func (s *Server) Close() { s.srv.Close() }

// serve returns a handler requiring the API key and bearer token headers.
func serve(file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("key") == "" || r.Header.Get("Authorization") == "" {
			http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if id := r.PathValue("id"); id != "" && id != SystemID {
			http.NotFound(w, r)
			return
		}
		body, err := fixtures.ReadFile("testdata/" + file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}
