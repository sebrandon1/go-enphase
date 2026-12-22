package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var (
	alertsHistory bool
	alertsDays    int
)

// maxAlertHistoryDays is a sanity bound; the API does not document a limit.
const maxAlertHistoryDays = 31

var alertsCmd = &cobra.Command{
	Use:   cmdAlerts,
	Short: "Show open alarms and events with Enphase's recommended actions",
	Long: `List open alarms and events, joined with the event catalog for a description
and recommended action. With --history, list those that started in the last
--days days (at most 31).

Exit codes: 0 when nothing is open (or with --history), 2 when any alarm or
event is open, 1 when the command itself failed.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if alertsHistory && (alertsDays < 1 || alertsDays > maxAlertHistoryDays) {
			return fmt.Errorf("--days must be between 1 and %d", maxAlertHistoryDays)
		}
		if err := requireSystemID(); err != nil {
			return err
		}
		client, err := getCloudClient()
		if err != nil {
			return err
		}
		return runAlerts(context.Background(), client, systemID, alertsHistory, alertsDays, time.Now())
	},
}

func runAlerts(ctx context.Context, client *lib.Client, sysID string, history bool, days int, now time.Time) error {
	var alarms []lib.Alarm
	var events []lib.Event
	var err error
	title := "Open"
	if history {
		title = fmt.Sprintf("Last %d day(s)", days)
		start, end := now.AddDate(0, 0, -days).Unix(), now.Unix()
		if alarms, err = client.ListAlarmHistoryCtx(ctx, sysID, start, end, true); err != nil {
			return fmt.Errorf("error getting alarm history: %w", err)
		}
		if events, err = client.ListEventHistoryCtx(ctx, sysID, start, end); err != nil {
			return fmt.Errorf("error getting event history: %w", err)
		}
	} else {
		if alarms, err = client.ListOpenAlarmsCtx(ctx, sysID); err != nil {
			return fmt.Errorf("error getting open alarms: %w", err)
		}
		if events, err = client.ListOpenEventsCtx(ctx, sysID); err != nil {
			return fmt.Errorf("error getting open events: %w", err)
		}
	}

	types := map[int]lib.EventType{}
	if len(alarms)+len(events) > 0 { // skip the catalog call when there is nothing to describe
		catalog, err := client.ListEventTypesCtx(ctx)
		if err != nil {
			return fmt.Errorf("error getting event types: %w", err)
		}
		types = lib.EventTypeIndex(catalog)
	}

	if isJSONOutput() {
		printJSON(map[string]any{"alarms": alarms, "events": events})
	} else {
		fmt.Print(lib.FormatAlarms(title+" Alarms", alarms, types))
		fmt.Println()
		fmt.Print(lib.FormatEvents(title+" Events", events, types))
	}
	if !history && len(alarms)+len(events) > 0 {
		return &ExitError{Code: ExitOpenAlerts}
	}
	return nil
}

func init() {
	alertsCmd.Flags().BoolVar(&alertsHistory, "history", false, "List past alarms and events instead of open ones")
	alertsCmd.Flags().IntVar(&alertsDays, "days", 1, "With --history, how many days back (1-31)")
	rootCmd.AddCommand(alertsCmd)
}
