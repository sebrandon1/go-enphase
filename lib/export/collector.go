package export

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

// Collector polls the cloud and the local Envoy. Each source that fails keeps
// its previous values, and the cloud is only called every CloudEvery to spare
// the monthly API quota.
type Collector struct {
	Cloud      *lib.Client
	Envoy      *lib.Client
	SystemID   string
	RatePerKWh float64
	CloudEvery time.Duration
	Now        func() time.Time

	mu        sync.Mutex
	last      Snapshot
	lastCloud time.Time
}

type cloudResult struct {
	summary *lib.SystemSummary
	battery *lib.BatteryStatus
}

type envoyResult struct {
	prod      *lib.EnvoyProduction
	inverters []lib.InverterReading
}

// Collect gathers one snapshot. It returns the merged snapshot, plus a
// non-nil error describing sources that failed. The error is fatal (and the
// snapshot empty) only when no source was configured or every one failed.
func (c *Collector) Collect(ctx context.Context) (Snapshot, error) {
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	if c.Envoy == nil && (c.Cloud == nil || c.SystemID == "") {
		return Snapshot{}, errors.New("nothing to collect: configure the cloud API (api key, token, system id) and/or the Envoy (IP, token)")
	}

	var cr *cloudResult
	var er *envoyResult
	var cloudErr, envoyErr error
	var wg sync.WaitGroup
	if c.cloudDue(now) {
		wg.Add(1)
		go func() { defer wg.Done(); cr, cloudErr = c.pollCloud(ctx) }()
	}
	if c.Envoy != nil {
		wg.Add(1)
		go func() { defer wg.Done(); er, envoyErr = c.pollEnvoy(ctx) }()
	}
	wg.Wait()

	c.mu.Lock()
	defer c.mu.Unlock()
	next := c.last
	next.SystemID = c.SystemID
	got := false
	if cr != nil {
		got = true
		next.EnergyTodayWh = float64(cr.summary.EnergyToday)
		next.EnergyLifetimeWh = float64(cr.summary.EnergyLifetime)
		if er == nil { // the Envoy is more current, so cloud power is only a fallback
			next.ProductionW = float64(cr.summary.CurrentPower)
		}
		if cr.battery != nil {
			next.BatteryPercent = ptr(cr.battery.ChargePercent)
		}
	}
	if er != nil {
		got = true
		applyEnvoy(&next, er)
	}
	if got {
		next.Time = now
		if c.RatePerKWh > 0 {
			next.ValueUSD = ptr(next.EnergyTodayWh / 1000 * c.RatePerKWh)
		}
		c.last = next
	}
	err := errors.Join(cloudErr, envoyErr)
	if !got && err != nil {
		return c.last, err
	}
	return c.last, err
}

func applyEnvoy(s *Snapshot, er *envoyResult) {
	if er.prod != nil {
		var prod float64
		for _, p := range er.prod.Production {
			if p.Type == "inverters" || p.Type == "eim" {
				prod = p.WNow
				if p.Type == "eim" {
					break
				}
			}
		}
		s.ProductionW = prod
		s.ConsumptionW, s.NetW = nil, nil
		for _, c := range er.prod.Consumption {
			if c.MeasurementType == "total-consumption" {
				s.ConsumptionW = ptr(c.WNow)
				s.NetW = ptr(prod - c.WNow)
			}
		}
	}
	if er.inverters != nil {
		s.InverterWatts = make(map[string]float64, len(er.inverters))
		for _, inv := range er.inverters {
			s.InverterWatts[inv.SerialNumber] = float64(inv.LastReportWatts)
		}
	}
}

// cloudDue records and reports whether the cloud should be polled now. The
// attempt is recorded, not the success, so an outage is not hammered.
func (c *Collector) cloudDue(now time.Time) bool {
	if c.Cloud == nil || c.SystemID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.lastCloud.IsZero() && now.Sub(c.lastCloud) < c.CloudEvery {
		return false
	}
	c.lastCloud = now
	return true
}

func (c *Collector) pollCloud(ctx context.Context) (*cloudResult, error) {
	sum, err := c.Cloud.GetSystemSummaryCtx(ctx, c.SystemID)
	if err != nil {
		return nil, fmt.Errorf("cloud summary: %w", err)
	}
	res := &cloudResult{summary: sum}
	// Battery is optional: a system without one answers with an error we ignore.
	if b, err := c.Cloud.GetBatteryStatusCtx(ctx, c.SystemID); err == nil && b.BatteryCount > 0 {
		res.battery = b
	}
	return res, nil
}

func (c *Collector) pollEnvoy(ctx context.Context) (*envoyResult, error) {
	res := &envoyResult{}
	var errs []error
	prod, err := c.Envoy.GetEnvoyProductionCtx(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("envoy production: %w", err))
	} else {
		res.prod = prod
	}
	inv, err := c.Envoy.GetInverterReadingsCtx(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("envoy inverters: %w", err))
	} else {
		res.inverters = inv
	}
	if res.prod == nil && res.inverters == nil {
		return nil, errors.Join(errs...)
	}
	return res, errors.Join(errs...)
}
