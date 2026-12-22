package export

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Prometheus serves the latest snapshot in the Prometheus text exposition
// format. It writes the format by hand so the root module needs no extra
// dependency. Metrics for sources that do not exist are omitted.
type Prometheus struct {
	mu   sync.RWMutex
	snap Snapshot
	have bool
}

// NewPrometheus returns a Prometheus sink.
func NewPrometheus() *Prometheus { return &Prometheus{} }

// Name implements Sink.
func (*Prometheus) Name() string { return "prometheus" }

// Write stores the snapshot for the next scrape.
func (p *Prometheus) Write(_ context.Context, s Snapshot) error {
	p.mu.Lock()
	p.snap, p.have = s, true
	p.mu.Unlock()
	return nil
}

// Close implements Sink.
func (*Prometheus) Close() error { return nil }

// Handler serves /metrics.
func (p *Prometheus) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_ = p.WriteText(w)
	})
}

type metric struct {
	name, help, typ string
	value           float64
}

// WriteText writes the exposition text.
func (p *Prometheus) WriteText(w io.Writer) error {
	p.mu.RLock()
	s, have := p.snap, p.have
	p.mu.RUnlock()
	var b strings.Builder
	if !have {
		_, err := io.WriteString(w, "# no data collected yet\n")
		return err
	}
	ms := []metric{
		{"enphase_current_power_watts", "Current production in watts.", typeGauge, s.ProductionW},
		{"enphase_energy_today_wh", "Energy produced today in watt-hours.", typeGauge, s.EnergyTodayWh},
		{"enphase_energy_lifetime_wh", "Lifetime energy production in watt-hours.", "counter", s.EnergyLifetimeWh},
		{"enphase_last_collection_timestamp_seconds", "Unix time of the last successful collection.", typeGauge, float64(s.Time.Unix())},
	}
	opt := func(name, help string, v *float64) {
		if v != nil {
			ms = append(ms, metric{name, help, typeGauge, *v})
		}
	}
	opt("enphase_consumption_watts", "Current consumption in watts.", s.ConsumptionW)
	opt("enphase_net_power_watts", "Production minus consumption in watts.", s.NetW)
	opt("enphase_battery_charge_percent", "Battery state of charge in percent.", s.BatteryPercent)
	opt("enphase_production_value_usd", "Value of today's production at the configured rate.", s.ValueUSD)
	for _, m := range ms {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n%s %s\n", m.name, m.help, m.name, m.typ, m.name, fmtFloat(m.value))
	}
	if len(s.InverterWatts) > 0 {
		b.WriteString("# HELP enphase_inverter_watts Per-inverter production in watts.\n# TYPE enphase_inverter_watts gauge\n")
		serials := make([]string, 0, len(s.InverterWatts))
		for k := range s.InverterWatts {
			serials = append(serials, k)
		}
		sort.Strings(serials)
		for _, k := range serials {
			fmt.Fprintf(&b, "enphase_inverter_watts{serial=%q} %s\n", k, fmtFloat(s.InverterWatts[k]))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func fmtFloat(v float64) string { return fmt.Sprintf("%g", v) }

// Staleness returns how old the last snapshot is (for health checks).
func (p *Prometheus) Staleness(now time.Time) (time.Duration, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if !p.have {
		return 0, false
	}
	return now.Sub(p.snap.Time), true
}
