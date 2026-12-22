package cmd

import (
	"fmt"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var (
	reportFormat string
	co2Factor    float64
	srecMonth    string
	taxYear      int
)

// emitReportFormat prints rows as csv, md or html and returns true when a
// --format was given. It is checked before the JSON and text paths.
func emitReportFormat(title string, rows []lib.DailyRow) (bool, error) {
	if reportFormat == "" {
		return false, nil
	}
	out, err := lib.RenderReport(reportFormat, lib.ReportDoc{Title: title, Rows: rows, RatePerKWh: ratePerKWh, CO2Factor: co2Factor})
	if err != nil {
		return true, err
	}
	fmt.Print(out)
	return true, nil
}

// checkReportFormat validates --format and rejects mixing it with --output json.
func checkReportFormat() error {
	if reportFormat == "" {
		return nil
	}
	if !lib.ValidFormat(reportFormat) {
		return fmt.Errorf("invalid --format %q (want csv, md or html)", reportFormat)
	}
	if isJSONOutput() {
		return fmt.Errorf("--format and --output json cannot be combined")
	}
	return nil
}

var reportSRECCmd = &cobra.Command{
	Use:   "srec",
	Short: "Monthly production meter readings for SREC programs",
	Long:  "Reports production at the start and end of a month and the month's total, derived from the cloud's daily totals (not the meter register). Defaults to the previous month. Use --month YYYY-MM.",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireSystemID(); err != nil {
			return err
		}
		client, err := getCloudClient()
		if err != nil {
			return err
		}
		month := srecMonth
		if month == "" {
			month = reportNow().AddDate(0, -1, 0).Format("2006-01")
		}
		prod, err := reportEnergy(client, systemID, "", "")
		if err != nil {
			return fmt.Errorf("error getting production: %w", err)
		}
		r, err := lib.ComputeSREC(prod, systemID, month, reportNow(), co2Factor)
		if err != nil {
			return err
		}
		if isJSONOutput() {
			printJSON(r)
			return nil
		}
		fmt.Print(lib.FormatSREC(r))
		return nil
	},
}

var reportTaxCmd = &cobra.Command{
	Use:   "tax",
	Short: "Annual production summary for tax and incentive paperwork",
	Long:  "Sums a calendar year of production by month, with value at --rate and an estimated CO2 avoided. It is a production summary, not tax advice. Defaults to the previous year. Use --year YYYY.",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireSystemID(); err != nil {
			return err
		}
		client, err := getCloudClient()
		if err != nil {
			return err
		}
		resolveRate()
		year := taxYear
		if year == 0 {
			year = reportNow().Year() - 1
		}
		prod, err := reportEnergy(client, systemID, "", "")
		if err != nil {
			return fmt.Errorf("error getting production: %w", err)
		}
		r, err := lib.ComputeTax(prod, systemID, year, reportNow(), ratePerKWh, co2Factor)
		if err != nil {
			return err
		}
		if isJSONOutput() {
			printJSON(r)
			return nil
		}
		fmt.Print(lib.FormatTax(r))
		return nil
	},
}

func init() {
	for _, c := range []*cobra.Command{reportWeekCmd, reportMonthCmd} {
		c.Flags().StringVar(&reportFormat, "format", "", "Render as csv, md or html instead of the default output")
	}
	reportCmd.PersistentFlags().Float64Var(&co2Factor, "co2-factor", lib.DefaultCO2KgPerKWh, "kg CO2 avoided per kWh produced, an estimate (0 hides it)")
	reportSRECCmd.Flags().StringVar(&srecMonth, "month", "", "Month as YYYY-MM (default: previous month)")
	reportTaxCmd.Flags().IntVar(&taxYear, "year", 0, "Calendar year (default: previous year)")
	reportSRECCmd.Flags().BoolVar(&fromStore, "from-store", false, "Read daily energy from the local store")
	reportTaxCmd.Flags().BoolVar(&fromStore, "from-store", false, "Read daily energy from the local store")
	reportCmd.AddCommand(reportSRECCmd, reportTaxCmd)
}
