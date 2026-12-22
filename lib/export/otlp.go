package export

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// OTLP sends gauge metrics as OTLP/HTTP JSON to {url}/v1/metrics.
type OTLP struct {
	URL, Token string
	p          *poster
}

// NewOTLP validates the endpoint (for example http://collector:4318).
func NewOTLP(baseURL, token string, c *http.Client) (*OTLP, error) {
	if baseURL == "" {
		return nil, errors.New("otlp needs ENPHASE_OTLP_URL (for example http://localhost:4318)")
	}
	return &OTLP{URL: strings.TrimRight(baseURL, "/"), Token: token, p: newPoster(c)}, nil
}

// Name implements Sink.
func (*OTLP) Name() string { return "otlp" }

// Close implements Sink.
func (*OTLP) Close() error { return nil }

// Write sends one export request.
func (o *OTLP) Write(ctx context.Context, s Snapshot) error {
	body, err := OTLPPayload(s)
	if err != nil {
		return err
	}
	h := map[string]string{}
	if o.Token != "" {
		h["Authorization"] = "Bearer " + o.Token
	}
	return o.p.do(ctx, o.URL+"/v1/metrics", "application/json", body, h)
}

type kv struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

func strAttr(k, v string) kv { return kv{Key: k, Value: map[string]any{"stringValue": v}} }

// OTLPPayload builds the ExportMetricsServiceRequest JSON. Per the OTLP JSON
// mapping, 64-bit timestamps are strings.
func OTLPPayload(s Snapshot) (string, error) {
	ts := strconv.FormatInt(s.Time.UnixNano(), 10)
	var metrics []map[string]any
	gauge := func(name, unit string, v float64, attrs ...kv) {
		dp := map[string]any{"asDouble": v, "timeUnixNano": ts}
		if len(attrs) > 0 {
			dp["attributes"] = attrs
		}
		metrics = append(metrics, map[string]any{"name": name, "unit": unit, typeGauge: map[string]any{"dataPoints": []any{dp}}})
	}
	gauge("enphase.power.production", "W", s.ProductionW)
	gauge("enphase.energy.today", "Wh", s.EnergyTodayWh)
	gauge("enphase.energy.lifetime", "Wh", s.EnergyLifetimeWh)
	for _, o := range []struct {
		name, unit string
		v          *float64
	}{{"enphase.power.consumption", "W", s.ConsumptionW}, {"enphase.power.net", "W", s.NetW},
		{"enphase.battery.charge", "%", s.BatteryPercent}, {"enphase.production.value", "USD", s.ValueUSD}} {
		if o.v != nil {
			gauge(o.name, o.unit, *o.v)
		}
	}
	serials := make([]string, 0, len(s.InverterWatts))
	for k := range s.InverterWatts {
		serials = append(serials, k)
	}
	sort.Strings(serials)
	for _, k := range serials {
		gauge("enphase.inverter.power", "W", s.InverterWatts[k], strAttr("serial", k))
	}
	res := []kv{strAttr("service.name", "go-enphase")}
	if s.SystemID != "" {
		res = append(res, strAttr("enphase.system_id", s.SystemID))
	}
	doc := map[string]any{"resourceMetrics": []any{map[string]any{
		"resource":     map[string]any{"attributes": res},
		"scopeMetrics": []any{map[string]any{"scope": map[string]any{"name": "go-enphase"}, "metrics": metrics}},
	}}}
	b, err := json.Marshal(doc)
	return string(b), err
}
