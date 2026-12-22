package export

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Influx writes InfluxDB 2.x line protocol to /api/v2/write.
type Influx struct {
	URL, Token, Org, Bucket string
	HTTP                    *http.Client
	p                       *poster
}

// NewInflux validates the settings and returns the sink.
func NewInflux(baseURL, token, org, bucket string, c *http.Client) (*Influx, error) {
	if baseURL == "" || token == "" || org == "" || bucket == "" {
		return nil, errors.New("influx needs ENPHASE_INFLUX_URL, ENPHASE_INFLUX_TOKEN, ENPHASE_INFLUX_ORG and ENPHASE_INFLUX_BUCKET")
	}
	return &Influx{URL: strings.TrimRight(baseURL, "/"), Token: token, Org: org, Bucket: bucket, p: newPoster(c)}, nil
}

// Name implements Sink.
func (*Influx) Name() string { return "influx" }

// Close implements Sink.
func (*Influx) Close() error { return nil }

// Write sends one point.
func (i *Influx) Write(ctx context.Context, s Snapshot) error {
	q := url.Values{"org": {i.Org}, "bucket": {i.Bucket}, "precision": {"s"}}
	return i.p.do(ctx, i.URL+"/api/v2/write?"+q.Encode(), "text/plain; charset=utf-8", LineProtocol(s),
		map[string]string{"Authorization": "Token " + i.Token})
}

var tagEscaper = strings.NewReplacer(",", `\,`, " ", `\ `, "=", `\=`)

// LineProtocol renders a snapshot as line protocol: one "enphase" point, plus
// one "enphase_inverter" point per inverter. Absent values are omitted.
func LineProtocol(s Snapshot) string {
	tag := ""
	if s.SystemID != "" {
		tag = ",system=" + tagEscaper.Replace(s.SystemID)
	}
	ts := strconv.FormatInt(s.Time.Unix(), 10)
	fields := []string{
		field("production_w", s.ProductionW),
		field("energy_today_wh", s.EnergyTodayWh),
		field("energy_lifetime_wh", s.EnergyLifetimeWh),
	}
	for _, f := range []struct {
		name string
		v    *float64
	}{{"consumption_w", s.ConsumptionW}, {"net_w", s.NetW}, {"battery_charge_percent", s.BatteryPercent}, {"production_value_usd", s.ValueUSD}} {
		if f.v != nil {
			fields = append(fields, field(f.name, *f.v))
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "enphase%s %s %s\n", tag, strings.Join(fields, ","), ts)
	serials := make([]string, 0, len(s.InverterWatts))
	for k := range s.InverterWatts {
		serials = append(serials, k)
	}
	sort.Strings(serials)
	for _, k := range serials {
		fmt.Fprintf(&b, "enphase_inverter%s,serial=%s watts=%s %s\n", tag, tagEscaper.Replace(k), strconv.FormatFloat(s.InverterWatts[k], 'f', -1, 64), ts)
	}
	return b.String()
}

func field(name string, v float64) string {
	return name + "=" + strconv.FormatFloat(v, 'f', -1, 64)
}
