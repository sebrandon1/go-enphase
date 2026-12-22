package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/notify"
	"github.com/spf13/cobra"
)

// Defaults keep cloud polling cheap: two calls per poll, every 15 minutes, is
// about 5,800 a month, so lengthen --interval on the free plan (see --help).
const (
	defaultWatchInterval = 15 * time.Minute
	defaultCooldown      = 6 * time.Hour
	catalogRefresh       = 24 * time.Hour
)

var (
	watchInterval   time.Duration
	watchCooldown   time.Duration
	watchNotify     []string
	watchRules      []string
	watchOnce       bool
	watchStaleAfter time.Duration
	watchDayStart   int
	watchDayEnd     int
)

var watchCmd = &cobra.Command{
	Use:   cmdWatch,
	Short: "Poll for problems and send notifications (Ctrl+C to stop)",
	Long: `Evaluate rules on an interval and notify when something is wrong, once per
condition (repeated after --cooldown) and again when it clears.

Rules (all on by default, choose with --rules): ` + "open-alarm, zero-production,\nenvoy-unreachable, stale-report, token-expiring" + `.

Each poll makes 2 cloud calls (open alarms, system summary), so the default
15 minute interval uses about 5,800 calls a month; on the free plan (1,000
per month) raise --interval to 1h or more. Destinations come from the config
file or environment, never flags (URLs can embed secrets):
  ENPHASE_NOTIFY_WEBHOOK_URL, ENPHASE_NOTIFY_NTFY_URL (+ ENPHASE_NOTIFY_NTFY_TOKEN),
  ENPHASE_NOTIFY_SLACK_URL`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireSystemID(); err != nil {
			return err
		}
		client, err := getCloudClient()
		if err != nil {
			return err
		}
		notifier, err := buildNotifier(watchNotify)
		if err != nil {
			return err
		}
		cfg := lib.DefaultRuleConfig()
		cfg.StaleAfter, cfg.DaylightStartHour, cfg.DaylightEndHour = watchStaleAfter, watchDayStart, watchDayEnd
		rules := lib.DefaultRules(cfg)
		if len(watchRules) > 0 {
			if rules, err = lib.RuleByName(cfg, watchRules); err != nil {
				return err
			}
		}
		var envoy *lib.Client
		if envoyIP != "" {
			if envoy, err = getEnvoyClient(); err != nil {
				return err
			}
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		w := &watcher{
			collect:  newCollector(client, envoy, systemID, envoyToken, time.Now),
			rules:    rules,
			tracker:  lib.NewTracker(watchCooldown),
			notifier: notifier,
			out:      os.Stderr,
			now:      time.Now,
		}
		return w.run(ctx, watchInterval, watchOnce)
	},
}

// buildNotifier assembles the requested destinations; an empty list logs to stderr only.
func buildNotifier(kinds []string) (notify.Notifier, error) {
	var multi notify.Multi
	for _, k := range kinds {
		url, token := notifyTarget(strings.TrimSpace(k))
		n, err := notify.New(strings.TrimSpace(k), url, token)
		if err != nil {
			return nil, err
		}
		multi = append(multi, n)
	}
	return multi, nil
}

// notifyTarget resolves a destination URL and token from config, then environment.
func notifyTarget(kind string) (url, token string) {
	pick := func(cfgVal, env string) string {
		if cfgVal != "" {
			return cfgVal
		}
		return os.Getenv(env)
	}
	cfg := loadedConfig
	if cfg == nil {
		cfg = &lib.Config{}
	}
	switch kind {
	case "webhook":
		return pick(cfg.NotifyWebhookURL, "ENPHASE_NOTIFY_WEBHOOK_URL"), ""
	case "ntfy":
		return pick(cfg.NotifyNtfyURL, "ENPHASE_NOTIFY_NTFY_URL"), pick(cfg.NotifyNtfyToken, "ENPHASE_NOTIFY_NTFY_TOKEN")
	case "slack":
		return pick(cfg.NotifySlackURL, "ENPHASE_NOTIFY_SLACK_URL"), ""
	}
	return "", ""
}

// newCollector gathers a State. Failures are recorded as missing data (the
// affected rules stay quiet) and reported through the returned warnings.
func newCollector(client, envoy *lib.Client, sysID, envoyTok string, now func() time.Time) func(context.Context) (lib.State, []string) {
	var catalog map[int]lib.EventType
	var catalogAt time.Time
	return func(ctx context.Context) (lib.State, []string) {
		st := lib.State{Now: now()}
		var warns []string
		var err error
		if st.Alarms, err = client.ListOpenAlarmsCtx(ctx, sysID); err != nil {
			warns = append(warns, fmt.Sprintf("open alarms: %v", err))
		}
		if len(st.Alarms) > 0 && (catalog == nil || st.Now.Sub(catalogAt) > catalogRefresh) {
			if types, err := client.ListEventTypesCtx(ctx); err != nil {
				warns = append(warns, fmt.Sprintf("event types: %v", err))
			} else {
				catalog = lib.EventTypeIndex(types)
				catalogAt = st.Now
			}
		}
		st.EventTypes = catalog
		if st.Summary, err = client.GetSystemSummaryCtx(ctx, sysID); err != nil {
			warns = append(warns, fmt.Sprintf("system summary: %v", err))
		}
		if envoy != nil {
			st.EnvoyChecked = true
			_, st.EnvoyErr = envoy.GetEnvoyRawCtx(ctx, "/info")
		}
		if exp, err := lib.JWTExpiry(envoyTok); err == nil {
			st.EnvoyTokenExpiry = exp
		}
		return st, warns
	}
}

// watcher is the poll loop with its collaborators injected for testing.
type watcher struct {
	collect  func(context.Context) (lib.State, []string)
	rules    []lib.Rule
	tracker  *lib.Tracker
	notifier notify.Notifier
	out      io.Writer
	now      func() time.Time
}

// run polls until ctx is canceled (or once when once is set).
func (w *watcher) run(ctx context.Context, interval time.Duration, once bool) error {
	for {
		w.poll(ctx)
		if once {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// poll collects state, evaluates rules and sends what the tracker releases.
// A failed delivery is retried on the next poll.
func (w *watcher) poll(ctx context.Context) {
	st, warns := w.collect(ctx)
	for _, msg := range warns {
		fmt.Fprintf(w.out, "Warning: %s\n", msg)
	}
	for _, a := range w.tracker.Update(w.now(), lib.Evaluate(w.rules, st)) {
		fmt.Fprintf(w.out, "[%s] %s: %s\n", a.Severity, a.Title, a.Message)
		if w.notifier == nil {
			continue
		}
		if err := w.notifier.Notify(ctx, a); err != nil {
			fmt.Fprintf(w.out, "Warning: notification failed: %v\n", err)
			w.tracker.MarkUnsent(a.Key)
		}
	}
}

func init() {
	def := lib.DefaultRuleConfig()
	watchCmd.Flags().DurationVar(&watchInterval, "interval", defaultWatchInterval, "Time between polls")
	watchCmd.Flags().DurationVar(&watchCooldown, "cooldown", defaultCooldown, "Minimum time before re-notifying an unchanged alert")
	watchCmd.Flags().StringSliceVar(&watchNotify, "notify", nil, "Destinations: webhook, ntfy, slack (comma separated; default: print only)")
	watchCmd.Flags().StringSliceVar(&watchRules, "rules", nil, "Rules to enable (default: all)")
	watchCmd.Flags().BoolVar(&watchOnce, "once", false, "Evaluate once and exit (for cron)")
	watchCmd.Flags().DurationVar(&watchStaleAfter, "stale-after", def.StaleAfter, "stale-report: maximum age of the last report")
	watchCmd.Flags().IntVar(&watchDayStart, "daylight-start", def.DaylightStartHour, "zero-production: first local hour to expect power")
	watchCmd.Flags().IntVar(&watchDayEnd, "daylight-end", def.DaylightEndHour, "zero-production: local hour at which to stop expecting power")
	rootCmd.AddCommand(watchCmd)
}
