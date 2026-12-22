package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

// Snapshot holds a point-in-time view of all collected metrics.
type Snapshot struct {
	CurrentPowerW    float64
	EnergyTodayWh    float64
	EnergyLifetimeWh float64
	NetPowerW        float64
	InverterWatts    map[string]float64
	// BatterySOC is the aggregate battery state of charge in percent; valid only when HaveBattery.
	BatterySOC  float64
	HaveBattery bool
	// GridConnected is 1 when grid-tied and 0 when islanded; valid only when HaveGrid.
	GridConnected float64
	HaveGrid      bool
	UpdatedAt     time.Time
}

// collectResult holds the values polled from each source plus per-source success flags.
type collectResult struct {
	cloudPower     float64
	energyToday    float64
	energyLifetime float64
	envoyPower     float64
	netPower       float64
	inverters      map[string]float64
	batterySOC     float64
	gridConnected  float64
	cloudOK        bool
	envoyOK        bool
	invertersOK    bool
	batteryOK      bool
	gridOK         bool
}

// mergeSnapshot merges res into prev, copying each source's values only when that source
// succeeded. UpdatedAt advances only when at least one source succeeded.
func mergeSnapshot(prev Snapshot, res collectResult, now time.Time) Snapshot {
	next := prev
	if res.cloudOK {
		next.EnergyTodayWh = res.energyToday
		next.EnergyLifetimeWh = res.energyLifetime
		// Use cloud power only when Envoy data was not collected this round.
		if !res.envoyOK {
			next.CurrentPowerW = res.cloudPower
		}
	}
	if res.envoyOK {
		next.CurrentPowerW = res.envoyPower
		next.NetPowerW = res.netPower
	}
	if res.invertersOK {
		next.InverterWatts = res.inverters
	}
	if res.batteryOK {
		next.BatterySOC, next.HaveBattery = res.batterySOC, true
	}
	if res.gridOK {
		next.GridConnected, next.HaveGrid = res.gridConnected, true
	}
	if res.cloudOK || res.envoyOK || res.invertersOK || res.batteryOK || res.gridOK {
		next.UpdatedAt = now
	}
	return next
}

// Collector polls Enphase cloud and local Envoy APIs and maintains a Snapshot.
type Collector struct {
	cfg    *Config
	client *lib.Client
	envoy  *lib.Client
	mu     sync.RWMutex
	snap   Snapshot

	// cloudInterval is the minimum time between cloud API polls; zero means poll every cycle.
	cloudInterval time.Duration
	lastCloudPoll time.Time // time of the last cloud attempt (success or not); guarded by mu
}

// shouldPollCloud reports whether the cloud summary should be fetched this cycle.
func (c *Collector) shouldPollCloud(now time.Time) bool {
	return c.client != nil && c.cfg.SystemID != "" && c.cloudDue(now)
}

// cloudDue reports whether a cloud poll should run at now, and records the attempt when it
// should. The attempt is recorded rather than the success so an outage is not hammered with
// retries on every local poll.
func (c *Collector) cloudDue(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.lastCloudPoll.IsZero() && now.Sub(c.lastCloudPoll) < c.cloudInterval {
		return false
	}
	c.lastCloudPoll = now
	return true
}

// NewCollector creates a Collector from the given config.
func NewCollector(cfg *Config, configPath string) (*Collector, error) {
	var cloud *lib.Client
	var err error
	if cfg.APIKey != "" && cfg.AccessToken != "" {
		if cfg.RefreshToken != "" && cfg.ClientID != "" && cfg.ClientSecret != "" {
			cloud, err = lib.NewClientWithRefresh(cfg.APIKey, cfg.AccessToken, cfg.RefreshToken, cfg.ClientID, cfg.ClientSecret)
			if err != nil {
				return nil, err
			}
			cloud.OnTokenRefresh = func(accessToken, refreshToken string) {
				if saveErr := cfg.SaveTokens(configPath, accessToken, refreshToken); saveErr != nil {
					Warn("failed to persist refreshed tokens: %v", saveErr)
				}
			}
		} else {
			cloud, err = lib.NewClient(cfg.APIKey, cfg.AccessToken)
			if err != nil {
				return nil, err
			}
		}
	}

	cloudInterval, err := parseCloudPollInterval(cfg.CloudPollInterval)
	if err != nil {
		return nil, err
	}

	var envoy *lib.Client
	if cfg.EnvoyIP != "" {
		envoy, err = lib.NewEnvoyClient(cfg.EnvoyIP, cfg.EnvoyToken)
		if err != nil {
			return nil, err
		}
	}

	if cloud == nil {
		Warn("cloud client not configured: set api_key and access_token to enable cloud polling")
	} else if cfg.SystemID == "" {
		Warn("cloud client configured but system_id is not set: cloud summary metrics will be skipped")
	}
	if envoy == nil {
		Warn("Envoy client not configured: set envoy_ip to enable local Envoy polling")
	}

	return &Collector{cfg: cfg, client: cloud, envoy: envoy, cloudInterval: cloudInterval}, nil
}

// Snapshot returns the most recently collected metrics.
func (c *Collector) Snapshot() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snap
}

// Run starts the polling loop, blocking until ctx is canceled.
func (c *Collector) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	c.collect(ctx)
	for {
		select {
		case <-ticker.C:
			c.collect(ctx)
		case <-ctx.Done():
			return
		}
	}
}

func (c *Collector) collect(ctx context.Context) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var res collectResult

	run := func(fn func(context.Context, *collectResult, *sync.Mutex)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(ctx, &res, &mu)
		}()
	}
	if c.shouldPollCloud(time.Now()) {
		run(c.pollCloud)
	}
	if c.envoy != nil {
		run(c.pollEnvoyProduction)
		run(c.pollInverters)
		run(c.pollBatteryAndGrid)
	}
	wg.Wait()

	c.mu.Lock()
	prev := c.snap
	c.snap = mergeSnapshot(prev, res, time.Now())
	c.mu.Unlock()

	if res.cloudOK || res.envoyOK || res.invertersOK || res.batteryOK || res.gridOK {
		Info("collected: %.0f W current, %.0f Wh today", c.snap.CurrentPowerW, c.snap.EnergyTodayWh)
	} else {
		Warn("all sources failed; retaining last known values")
	}
}

// collectBatteryAndGrid reads battery state of charge and grid state from the
// local Envoy. A gateway without a battery system answers 404, which is normal
// and yields nil values without a warning; other failures are logged.
func (c *Collector) collectBatteryAndGrid(ctx context.Context) (soc, grid *float64) {
	var sec *lib.EnsembleSecCtrl
	var relay *lib.EnsembleRelay
	var live *lib.LiveDataStatus
	fetch := func(name string, err error) bool {
		switch {
		case err == nil:
			return true
		case errors.Is(err, lib.ErrUnsupportedFirmware):
		default:
			Warn("envoy %s error: %v", name, err)
		}
		return false
	}
	var err error
	if sec, err = c.envoy.GetEnsembleSecCtrlCtx(ctx); !fetch("battery state", err) {
		sec = nil
	}
	if relay, err = c.envoy.GetEnsembleRelayCtx(ctx); !fetch("grid relay", err) {
		relay = nil
	}
	if live, err = c.envoy.GetLiveDataStatusCtx(ctx); !fetch("live data", err) {
		live = nil
	}
	switch {
	case sec != nil && sec.AggSOC != nil:
		v := *sec.AggSOC
		soc = &v
	case live != nil && live.Meters.SOC != nil:
		v := float64(*live.Meters.SOC)
		soc = &v
	}
	switch lib.DeriveGridStatus(relay, live).State {
	case lib.GridTied:
		v := 1.0
		grid = &v
	case lib.Islanded:
		v := 0.0
		grid = &v
	}
	return soc, grid
}

func (c *Collector) pollCloud(ctx context.Context, res *collectResult, mu *sync.Mutex) {
	summary, err := c.client.GetSystemSummaryCtx(ctx, c.cfg.SystemID)
	if err != nil {
		Warn("cloud summary error: %v", err)
		return
	}
	mu.Lock()
	defer mu.Unlock()
	res.cloudPower = float64(summary.CurrentPower)
	res.energyToday = float64(summary.EnergyToday)
	res.energyLifetime = float64(summary.EnergyLifetime)
	res.cloudOK = true
}

func (c *Collector) pollEnvoyProduction(ctx context.Context, res *collectResult, mu *sync.Mutex) {
	prod, err := c.envoy.GetEnvoyProductionCtx(ctx)
	if err != nil {
		Warn("envoy production error: %v", err)
		return
	}
	var envoyPower, netPower float64
	for _, p := range prod.Production {
		if p.Type == "inverters" {
			envoyPower = p.WNow
		}
	}
	for _, cons := range prod.Consumption {
		if cons.MeasurementType == "total-consumption" {
			netPower = envoyPower - cons.WNow
		}
	}
	mu.Lock()
	defer mu.Unlock()
	res.envoyPower = envoyPower
	res.netPower = netPower
	res.envoyOK = true
}

func (c *Collector) pollInverters(ctx context.Context, res *collectResult, mu *sync.Mutex) {
	readings, err := c.envoy.GetInverterReadingsCtx(ctx)
	if err != nil {
		Warn("inverter readings error: %v", err)
		return
	}
	m := make(map[string]float64, len(readings))
	for _, inv := range readings {
		m[inv.SerialNumber] = float64(inv.LastReportWatts)
	}
	mu.Lock()
	defer mu.Unlock()
	res.inverters = m
	res.invertersOK = true
}

func (c *Collector) pollBatteryAndGrid(ctx context.Context, res *collectResult, mu *sync.Mutex) {
	soc, grid := c.collectBatteryAndGrid(ctx)
	mu.Lock()
	defer mu.Unlock()
	if soc != nil {
		res.batterySOC, res.batteryOK = *soc, true
	}
	if grid != nil {
		res.gridConnected, res.gridOK = *grid, true
	}
}
