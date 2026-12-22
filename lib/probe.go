package lib

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/sebrandon1/go-toolbox/httpx"
)

// Probe result statuses.
const (
	ProbeOK      = "ok"
	ProbeTimeout = "timeout"
	ProbeError   = "error"
)

const probeTimeout = 5 * time.Second

// probePaths are the Envoy endpoints checked, in report order.
var probePaths = []string{
	"/info",
	"/production.json",
	"/api/v1/production",
	"/api/v1/production/inverters",
	"/ivp/meters",
	"/ivp/meters/readings",
	"/ivp/sensors/readings_object",
}

const streamPath = "/stream/meter"

// EndpointResult is the outcome of probing one endpoint. Status is "ok",
// "timeout", "error" or an HTTP status such as "401", "403" or "404".
type EndpointResult struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// ProbeReport describes what an Envoy supports.
type ProbeReport struct {
	Endpoints []EndpointResult `json:"endpoints"`
	// Metered is true when /ivp/meters lists at least one meter.
	Metered bool `json:"metered"`
	// InverterCount is the number of inverters reported (-1 if unavailable).
	InverterCount int `json:"inverter_count"`
}

// Probe tries each known endpoint once and reports which work on this firmware.
func (c *Client) Probe(ctx context.Context) (*ProbeReport, error) {
	if err := c.checkEnvoyIP(); err != nil {
		return nil, err
	}
	report := &ProbeReport{InverterCount: -1}
	for _, p := range probePaths {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		_, err := c.envoyGetBytesCtx(pctx, "https://"+c.EnvoyIP+p)
		cancel()
		report.Endpoints = append(report.Endpoints, EndpointResult{Path: p, Status: probeStatus(err)})
	}
	report.Endpoints = append(report.Endpoints, EndpointResult{Path: streamPath, Status: c.probeStream(ctx)})

	// The gateway is only worth interrogating further if the probes ran at all.
	if ctx.Err() != nil {
		return report, ctx.Err()
	}
	if meters, err := c.GetMeterConfigCtx(ctx); err == nil {
		report.Metered = len(meters) > 0
	}
	if inv, err := c.GetInverterReadingsCtx(ctx); err == nil {
		report.InverterCount = len(inv)
	}
	return report, nil
}

// probeStream opens the SSE stream just long enough to read the status line.
func (c *Client) probeStream(ctx context.Context) string {
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, "https://"+c.EnvoyIP+streamPath, nil)
	if err != nil {
		return ProbeError
	}
	req.Header.Set("Accept", "text/event-stream")
	c.setEnvoyHeaders(req)
	resp, err := c.newStreamClient().Do(req)
	if err != nil {
		return probeStatus(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return ProbeOK
	}
	return fmt.Sprint(resp.StatusCode)
}

// probeStatus maps a request error to a probe status.
func probeStatus(err error) string {
	if err == nil {
		return ProbeOK
	}
	var auth *httpx.AuthError
	var notFound *httpx.NotFoundError
	var httpErr *httpx.HTTPError
	var netErr net.Error
	switch {
	case errors.As(err, &auth):
		return "401"
	case errors.As(err, &notFound):
		return "404"
	case errors.As(err, &httpErr):
		return fmt.Sprint(httpErr.StatusCode)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return ProbeTimeout
	}
	return ProbeError
}

// FormatProbeReport renders the report as a compatibility table.
func FormatProbeReport(r *ProbeReport) string {
	var b strings.Builder
	b.WriteString("=== Envoy Endpoint Probe ===\n\n")
	for _, e := range r.Endpoints {
		fmt.Fprintf(&b, "  %-32s %s\n", e.Path, e.Status)
	}
	kind := "non-metered (no meters configured)"
	if r.Metered {
		kind = "metered"
	}
	fmt.Fprintf(&b, "\n  Metering:  %s\n", kind)
	if r.InverterCount >= 0 {
		fmt.Fprintf(&b, "  Inverters: %d\n", r.InverterCount)
	} else {
		b.WriteString("  Inverters: unavailable\n")
	}
	return b.String()
}
