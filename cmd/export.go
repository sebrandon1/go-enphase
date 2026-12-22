package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sebrandon1/go-enphase/lib/export"
	"github.com/spf13/cobra"
)

var (
	exportSinks         []string
	exportOnce          bool
	exportInterval      time.Duration
	exportCloudInterval time.Duration
	exportListen        string
)

const (
	minExportInterval      = 10 * time.Second
	minExportCloudInterval = time.Minute
	healthStaleFactor      = 3
)

var exportCmd = &cobra.Command{
	Use:   cmdExport,
	Short: "Export live metrics to Prometheus, InfluxDB, OTLP and/or PVOutput",
	Long: `Polls the local Envoy every --interval and the cloud every --cloud-interval
(the cloud counts against the monthly quota), and writes each snapshot to every
--sink. Sinks are independent: one failing never blocks the others.

Sinks and their settings (config file or environment, never flags):
  prometheus  serves /metrics and /healthz on --listen
  influx      ENPHASE_INFLUX_URL, _TOKEN, _ORG, _BUCKET   (InfluxDB 2.x line protocol)
  otlp        ENPHASE_OTLP_URL [, ENPHASE_OTLP_TOKEN]     (OTLP/HTTP JSON metrics)
  pvoutput    ENPHASE_PVOUTPUT_API_KEY, _SYSTEM_ID        (uploads at most every 5 minutes)

--once collects and writes a single snapshot and exits, for cron.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runExport(ctx)
	},
}

func runExport(ctx context.Context) error {
	if exportInterval < minExportInterval {
		return fmt.Errorf("--interval must be at least %s", minExportInterval)
	}
	if exportCloudInterval < minExportCloudInterval {
		return fmt.Errorf("--cloud-interval must be at least %s", minExportCloudInterval)
	}
	fan, prom, err := buildSinks(exportSinks)
	if err != nil {
		return err
	}
	defer fan.Close()
	col, err := newExportCollector()
	if err != nil {
		return err
	}
	if exportOnce {
		return exportOnceRun(ctx, col, fan, prom)
	}
	return exportLoop(ctx, col, fan, prom)
}

// exportSetting reads a sink setting: config file first, then the environment.
func exportSetting(key string) string {
	if loadedConfig != nil {
		if v := loadedConfig.Vars[key]; v != "" {
			return v
		}
	}
	return os.Getenv(key)
}

func buildSinks(names []string) (export.Fanout, *export.Prometheus, error) {
	if len(names) == 0 {
		return nil, nil, errors.New("at least one --sink is required (prometheus, influx, otlp, pvoutput)")
	}
	var fan export.Fanout
	var prom *export.Prometheus
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if seen[n] {
			continue
		}
		seen[n] = true
		var sink export.Sink
		var err error
		switch n {
		case "prometheus":
			prom = export.NewPrometheus()
			sink = prom
		case "influx":
			sink, err = export.NewInflux(exportSetting("ENPHASE_INFLUX_URL"), exportSetting("ENPHASE_INFLUX_TOKEN"),
				exportSetting("ENPHASE_INFLUX_ORG"), exportSetting("ENPHASE_INFLUX_BUCKET"), nil)
		case "otlp":
			sink, err = export.NewOTLP(exportSetting("ENPHASE_OTLP_URL"), exportSetting("ENPHASE_OTLP_TOKEN"), nil)
		case "pvoutput":
			sink, err = export.NewPVOutput(exportSetting("ENPHASE_PVOUTPUT_API_KEY"), exportSetting("ENPHASE_PVOUTPUT_SYSTEM_ID"), nil)
		default:
			return nil, nil, fmt.Errorf("unknown sink %q (want prometheus, influx, otlp or pvoutput)", n)
		}
		if err != nil {
			return nil, nil, err
		}
		fan = append(fan, sink)
	}
	return fan, prom, nil
}

func newExportCollector() (*export.Collector, error) {
	col := &export.Collector{SystemID: systemID, CloudEvery: exportCloudInterval, Now: reportNow}
	resolveRate()
	col.RatePerKWh = ratePerKWh
	if apiKey != "" && accessToken != "" {
		if err := requireSystemID(); err != nil {
			return nil, err
		}
		client, err := getCloudClient()
		if err != nil {
			return nil, err
		}
		col.Cloud, col.SystemID = client, systemID
	}
	if envoyIP != "" {
		client, err := getEnvoyClient()
		if err != nil {
			return nil, err
		}
		col.Envoy = client
	}
	if col.Cloud == nil && col.Envoy == nil {
		return nil, errors.New("nothing to export from: set the cloud API (--api-key, --access-token) and/or the Envoy (--envoy-ip, --envoy-token)")
	}
	return col, nil
}

func exportOnceRun(ctx context.Context, col *export.Collector, fan export.Fanout, prom *export.Prometheus) error {
	snap, collectErr := col.Collect(ctx)
	if snap.Time.IsZero() {
		return fmt.Errorf("collecting: %w", collectErr)
	}
	if collectErr != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", collectErr)
	}
	if err := fan.Write(ctx, snap); err != nil {
		return err
	}
	if isJSONOutput() {
		printJSON(map[string]any{"schema_version": export.SchemaVersion, "sinks": strings.Split(fan.Names(), ", "), "snapshot": snap})
		return nil
	}
	if prom != nil {
		return prom.WriteText(os.Stdout)
	}
	fmt.Printf("Wrote 1 snapshot to %s\n", fan.Names())
	return nil
}

func exportLoop(ctx context.Context, col *export.Collector, fan export.Fanout, prom *export.Prometheus) error {
	if prom != nil {
		srv, addr, err := startMetricsServer(exportListen, prom, exportInterval*healthStaleFactor)
		if err != nil {
			return err
		}
		defer srv.Close()
		fmt.Fprintf(os.Stderr, "serving metrics on http://%s/metrics\n", addr)
	}
	fmt.Fprintf(os.Stderr, "exporting to %s every %s (cloud every %s); Ctrl+C to stop\n", fan.Names(), exportInterval, exportCloudInterval)
	tick := time.NewTicker(exportInterval)
	defer tick.Stop()
	for {
		exportCycle(ctx, col, fan)
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// exportCycle runs one collect-and-write round, logging (not returning)
// failures so one bad poll never stops the daemon.
func exportCycle(ctx context.Context, col *export.Collector, fan export.Fanout) {
	snap, err := col.Collect(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	if snap.Time.IsZero() {
		return
	}
	if err := fan.Write(ctx, snap); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
}

// startMetricsServer serves /metrics and /healthz (503 once data is older than maxAge).
func startMetricsServer(addr string, prom *export.Prometheus, maxAge time.Duration) (*http.Server, net.Addr, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("listening on %s: %w", addr, err)
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", prom.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		age, ok := prom.Staleness(time.Now())
		if !ok || age > maxAge {
			http.Error(w, "stale: no recent successful collection", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return srv, ln.Addr(), nil
}

func init() {
	f := exportCmd.Flags()
	f.StringArrayVar(&exportSinks, "sink", nil, "Sink to write to (repeatable): prometheus, influx, otlp, pvoutput")
	f.BoolVar(&exportOnce, "once", false, "Collect and write one snapshot, then exit (for cron)")
	f.DurationVar(&exportInterval, "interval", time.Minute, "How often to poll the local Envoy")
	f.DurationVar(&exportCloudInterval, "cloud-interval", 30*time.Minute, "How often to poll the cloud (counts against the monthly quota)")
	f.StringVar(&exportListen, "listen", "127.0.0.1:9090", "Address for the prometheus sink's /metrics and /healthz")
	rootCmd.AddCommand(exportCmd)
}
