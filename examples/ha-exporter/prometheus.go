package main

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	currentPowerDesc = prometheus.NewDesc("enphase_current_power_watts", "Current production in watts.", nil, nil)
	energyTodayDesc  = prometheus.NewDesc("enphase_energy_today_wh", "Energy produced today in watt-hours.", nil, nil)
	energyLifeDesc   = prometheus.NewDesc("enphase_energy_lifetime_wh", "Lifetime energy production in watt-hours.", nil, nil)
	netPowerDesc     = prometheus.NewDesc("enphase_net_power_watts", "Net power (production minus consumption) in watts.", nil, nil)
	batterySOCDesc   = prometheus.NewDesc("enphase_battery_soc_percent", "Aggregate battery state of charge in percent (only when a battery is present).", nil, nil)
	gridConnDesc     = prometheus.NewDesc("enphase_grid_connected", "1 when the site is grid-tied, 0 when islanded (only when known).", nil, nil)
	inverterDesc     = prometheus.NewDesc("enphase_inverter_watts", "Per-inverter current production in watts.", []string{"serial"}, nil)
)

// snapshotCollector exposes the collector's latest Snapshot as Prometheus metrics. Values are
// read at scrape time, so per-inverter series disappear as soon as an inverter stops reporting.
type snapshotCollector struct {
	col *Collector
}

func (s *snapshotCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- currentPowerDesc
	ch <- energyTodayDesc
	ch <- energyLifeDesc
	ch <- netPowerDesc
	ch <- batterySOCDesc
	ch <- gridConnDesc
	ch <- inverterDesc
}

func (s *snapshotCollector) Collect(ch chan<- prometheus.Metric) {
	snap := s.col.Snapshot()
	ch <- prometheus.MustNewConstMetric(currentPowerDesc, prometheus.GaugeValue, snap.CurrentPowerW)
	ch <- prometheus.MustNewConstMetric(energyTodayDesc, prometheus.GaugeValue, snap.EnergyTodayWh)
	ch <- prometheus.MustNewConstMetric(energyLifeDesc, prometheus.CounterValue, snap.EnergyLifetimeWh)
	ch <- prometheus.MustNewConstMetric(netPowerDesc, prometheus.GaugeValue, snap.NetPowerW)
	if snap.HaveBattery {
		ch <- prometheus.MustNewConstMetric(batterySOCDesc, prometheus.GaugeValue, snap.BatterySOC)
	}
	if snap.HaveGrid {
		ch <- prometheus.MustNewConstMetric(gridConnDesc, prometheus.GaugeValue, snap.GridConnected)
	}
	for serial, watts := range snap.InverterWatts {
		ch <- prometheus.MustNewConstMetric(inverterDesc, prometheus.GaugeValue, watts, serial)
	}
}

// NewMetricsRegistry returns a registry holding the snapshot metrics plus Go runtime and
// process metrics.
func NewMetricsRegistry(col *Collector) *prometheus.Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		&snapshotCollector{col: col},
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return reg
}

// ServeMetrics returns the /metrics handler backed by the collector's latest snapshot.
func ServeMetrics(col *Collector) http.Handler {
	return promhttp.HandlerFor(NewMetricsRegistry(col), promhttp.HandlerOpts{})
}
