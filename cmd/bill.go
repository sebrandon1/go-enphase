package cmd

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

var (
	billTariff     string
	billSystemCost float64
	compareTariffs []string
)

var reportBillCmd = &cobra.Command{
	Use:   "bill [YYYY-MM]",
	Short: "Estimate a month's electricity bill with and without solar",
	Long: `Price a calendar month under a tariff file (--tariff) or the flat --rate.
Defaults to the last complete month. Shows import cost, export credit, fixed
charge, the bill without solar, savings, self-sufficiency metrics and, with
--system-cost, payback progress. Grid import/export come from the cloud; when
the system has no consumption meter they are estimated and the output says so.
Time-of-use tariffs need interval data and are rejected on daily totals.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		tariff, err := resolveTariff(billTariff)
		if err != nil {
			return err
		}
		usage, err := loadBillUsage(args, tariff)
		if err != nil {
			return err
		}
		bill, err := lib.ComputeBill(usage.samples, tariff)
		if err != nil {
			return err
		}
		if isJSONOutput() {
			out := map[string]any{"month": usage.month, "bill": bill, "metrics": bill.ComputeMetrics(), "estimated_grid_flows": usage.estimated}
			if billSystemCost > 0 {
				out["payback_progress_pct"] = lib.PaybackProgressPct(bill.Savings, billSystemCost)
			}
			printJSON(out)
			return nil
		}
		fmt.Print(lib.FormatBill(bill, billSystemCost, usage.estimated))
		return nil
	},
}

var reportCompareTariffsCmd = &cobra.Command{
	Use:   "compare-tariffs [YYYY-MM]",
	Short: "Price one month under several tariffs side by side",
	Long:  "Repeat --tariff at least twice to compare what the same month would cost under each plan, for example your current plan against a proposed one.",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(compareTariffs) < 2 {
			return fmt.Errorf("--tariff must be given at least twice to compare")
		}
		var bills []*lib.Bill
		var usage *billUsage
		estimated := false
		for _, path := range compareTariffs {
			tariff, err := resolveTariff(path)
			if err != nil {
				return err
			}
			if usage == nil {
				if usage, err = loadBillUsage(args, tariff); err != nil {
					return err
				}
				estimated = usage.estimated
			}
			bill, err := lib.ComputeBill(usage.samples, tariff)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			bills = append(bills, bill)
		}
		if isJSONOutput() {
			printJSON(map[string]any{"month": usage.month, "bills": bills, "estimated_grid_flows": estimated})
			return nil
		}
		printTariffComparison(usage.month, bills, estimated)
		return nil
	},
}

func printTariffComparison(month string, bills []*lib.Bill, estimated bool) {
	fmt.Printf("Tariff comparison for %s\n\n", month)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "TARIFF\tMODE\tWITH SOLAR $\tWITHOUT $\tSAVINGS $")
	best := 0
	for i, b := range bills {
		fmt.Fprintf(w, "%s\t%s\t%.2f\t%.2f\t%.2f\n", b.Tariff, b.Mode, b.Total, b.WithoutSolar, b.Savings)
		if b.Total < bills[best].Total {
			best = i
		}
	}
	_ = w.Flush()
	fmt.Printf("\nLowest bill with solar: %s\n", bills[best].Tariff)
	if estimated {
		fmt.Println("Note: import and export were estimated from daily production and consumption; real grid data would change the result.")
	}
}

// billUsage is a month of priced-ready samples.
type billUsage struct {
	month     string
	samples   []lib.UsageSample
	estimated bool
}

// resolveTariff loads a tariff file, or builds the flat tariff from --rate.
func resolveTariff(path string) (*lib.Tariff, error) {
	if path != "" {
		return lib.LoadTariffFile(path)
	}
	resolveRate()
	if ratePerKWh <= 0 {
		return nil, fmt.Errorf("provide --tariff FILE or --rate PER_KWH to price the month")
	}
	return lib.FlatTariff(ratePerKWh, reportNow().Location()), nil
}

func loadBillUsage(args []string, tariff *lib.Tariff) (*billUsage, error) {
	month, err := billMonth(args)
	if err != nil {
		return nil, err
	}
	start, end, err := lib.MonthDateRangeIn(month, reportNow())
	if err != nil {
		return nil, err
	}
	if end < start {
		return nil, fmt.Errorf("%s has no complete days yet", month)
	}
	if err := requireSystemID(); err != nil {
		return nil, err
	}
	var client *lib.Client
	if !fromStore {
		if client, err = getCloudClient(); err != nil {
			return nil, err
		}
	}
	prod, err := reportEnergy(client, systemID, start, end)
	if err != nil {
		return nil, fmt.Errorf("error fetching production: %w", err)
	}
	cons, err := reportConsumption(client, systemID, start, end)
	if err != nil {
		return nil, fmt.Errorf("error fetching consumption (a bill needs a consumption meter): %w", err)
	}
	rows := lib.BuildDailyRows(prod, cons, 0)

	var imp *lib.EnergyImportLifetime
	var exp *lib.EnergyExportLifetime
	if client != nil {
		imp, exp = fetchGridFlows(client, systemID, start, end)
	}
	samples, estimated := lib.UsageFromDaily(rows, imp, exp, tariffLocation(tariff))
	return &billUsage{month: month, samples: samples, estimated: estimated}, nil
}

// fetchGridFlows returns the import and export series, or nil for both when
// either is unavailable so the caller falls back to an estimate.
func fetchGridFlows(client *lib.Client, sysID, start, end string) (*lib.EnergyImportLifetime, *lib.EnergyExportLifetime) {
	imp, err := client.GetEnergyImportLifetime(sysID, start, end)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: grid import unavailable (%v); estimating\n", err)
		return nil, nil
	}
	exp, err := client.GetEnergyExportLifetime(sysID, start, end)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: grid export unavailable (%v); estimating\n", err)
		return nil, nil
	}
	return imp, exp
}

func tariffLocation(t *lib.Tariff) *time.Location {
	if t.Timezone != "" {
		if loc, err := time.LoadLocation(t.Timezone); err == nil {
			return loc
		}
	}
	return reportNow().Location()
}

func billMonth(args []string) (string, error) {
	if len(args) == 1 {
		month := strings.TrimSpace(args[0])
		if _, err := time.Parse("2006-01", month); err != nil {
			return "", fmt.Errorf("invalid month %q, expected YYYY-MM", month)
		}
		return month, nil
	}
	_, last := lib.LastTwoMonthsIn(reportNow())
	return last, nil
}

func init() {
	reportBillCmd.Flags().StringVar(&billTariff, "tariff", "", "Tariff JSON file (default: flat --rate)")
	reportBillCmd.Flags().Float64Var(&billSystemCost, "system-cost", 0, "System cost, to show payback progress")
	reportCompareTariffsCmd.Flags().StringArrayVar(&compareTariffs, "tariff", nil, "Tariff JSON file (repeat at least twice)")
	reportCmd.AddCommand(reportBillCmd)
	reportCmd.AddCommand(reportCompareTariffsCmd)
}
