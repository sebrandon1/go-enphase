// Package export collects solar metrics and writes them to pluggable sinks
// (Prometheus, InfluxDB, OTLP, PVOutput). One failing sink never blocks the
// others, and a failing data source keeps its last known values.
package export

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SchemaVersion identifies the structure of JSON the exporter prints.
const SchemaVersion = 1

// typeGauge is the metric type name shared by the sinks.
const typeGauge = "gauge"

// Snapshot is a point-in-time view of the system. Pointer fields are nil when
// the source does not exist (no battery, no consumption meter), so sinks omit
// them instead of reporting a misleading zero.
type Snapshot struct {
	Time             time.Time          `json:"time"`
	SystemID         string             `json:"system_id,omitempty"`
	ProductionW      float64            `json:"production_w"`
	ConsumptionW     *float64           `json:"consumption_w,omitempty"`
	NetW             *float64           `json:"net_w,omitempty"`
	EnergyTodayWh    float64            `json:"energy_today_wh"`
	EnergyLifetimeWh float64            `json:"energy_lifetime_wh"`
	BatteryPercent   *float64           `json:"battery_charge_percent,omitempty"`
	ValueUSD         *float64           `json:"production_value_usd,omitempty"`
	InverterWatts    map[string]float64 `json:"inverter_watts,omitempty"`
}

// Sink receives each snapshot.
type Sink interface {
	Name() string
	Write(ctx context.Context, s Snapshot) error
	Close() error
}

// Fanout writes to every sink independently.
type Fanout []Sink

// Write sends s to all sinks and returns every failure, each prefixed with the
// sink's name. A failure never stops the remaining sinks.
func (f Fanout) Write(ctx context.Context, s Snapshot) error {
	var errs []error
	for _, sink := range f {
		if err := sink.Write(ctx, s); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sink.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// Close closes every sink.
func (f Fanout) Close() error {
	var errs []error
	for _, sink := range f {
		if err := sink.Close(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sink.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// Names lists the sink names.
func (f Fanout) Names() string {
	n := make([]string, len(f))
	for i, s := range f {
		n[i] = s.Name()
	}
	return strings.Join(n, ", ")
}

func ptr(v float64) *float64 { return &v }
