package mcp

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
)

const dateLayout = "2006-01-02"

// Argument and result key names.
const (
	argSystemID = "system_id"
	argMonth    = "month"
	argMonthA   = "month_a"
	argMonthB   = "month_b"
	keyRate     = "rate_per_kwh"
)

// maxWeekDays bounds report_week so one call cannot request years of history.
const maxWeekDays = 31

// Options configure the tool set.
type Options struct {
	// Cloud is the cloud API client; nil disables the cloud tools.
	Cloud *lib.Client
	// Envoy is the local gateway client; nil disables the envoy_* tools.
	Envoy *lib.Client
	// SystemID is the default system for cloud tools; each call may override it.
	SystemID string
	// Rate is the electricity rate per kWh for dollar estimates (0 = none).
	Rate float64
	// Now returns the current time in the user's timezone (default time.Now).
	Now func() time.Time
}

// RegisterTools registers every tool the options can support. Cloud tools need
// Options.Cloud and envoy_* tools need Options.Envoy, so a server without an
// Envoy never advertises tools that cannot work.
func RegisterTools(s *Server, o Options) {
	if o.Now == nil {
		o.Now = time.Now
	}
	t := &tools{Options: o}
	if o.Cloud != nil {
		for _, tool := range t.cloudTools() {
			s.Register(tool)
		}
	}
	if o.Envoy != nil {
		for _, tool := range t.envoyTools() {
			s.Register(tool)
		}
	}
}

type tools struct {
	Options
	mu       sync.Mutex
	resolved string // default system found by listing, cached for the session
}

func prop(typ, desc string) map[string]any { return map[string]any{keyType: typ, "description": desc} }

func schema(required []string, props map[string]any) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{keyType: typeObject, "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var systemIDProp = prop("string", "Enphase system ID. Optional when a default system is configured.")

func (t *tools) cloudTools() []Tool {
	dates := map[string]any{
		argSystemID:  systemIDProp,
		"start_date": prop("string", "First day, YYYY-MM-DD. Optional; omit for the full history."),
		"end_date":   prop("string", "Last day, YYYY-MM-DD. Optional."),
	}
	return []Tool{
		{Name: "list_systems", Description: "List the solar systems on the Enphase account.", Schema: schema(nil, nil), Handler: t.listSystems},
		{Name: "get_summary", Description: "Current summary of a system: status, current power, energy today, lifetime energy.", Schema: schema(nil, map[string]any{argSystemID: systemIDProp}), Handler: t.getSummary},
		{Name: "get_devices", Description: "List the devices (micro-inverters, meters, gateways, batteries) in a system.", Schema: schema(nil, map[string]any{argSystemID: systemIDProp}), Handler: t.getDevices},
		{Name: "energy_lifetime", Description: "Daily energy production in Wh over a date range.", Schema: schema(nil, dates), Handler: t.energyLifetime},
		{Name: "consumption_lifetime", Description: "Daily energy consumption in Wh over a date range (needs consumption metering).", Schema: schema(nil, dates), Handler: t.consumptionLifetime},
		{Name: "alerts", Description: "Open alarms and events on a system, each with its name and the recommended action. Read-only.", Schema: schema(nil, map[string]any{argSystemID: systemIDProp}), Handler: t.alerts},
		{Name: "report_today", Description: "Today's production snapshot with consumption and value estimate.", Schema: schema(nil, map[string]any{argSystemID: systemIDProp}), Handler: t.reportToday},
		{Name: "report_week", Description: "Last N complete days of production, consumption and net, with totals and averages.", Schema: schema(nil, map[string]any{argSystemID: systemIDProp, "days": prop("integer", fmt.Sprintf("Number of complete days, 1-%d (default 7).", maxWeekDays))}), Handler: t.reportWeek},
		{Name: "report_month", Description: "Aggregate statistics for a calendar month: total, daily average, best and worst day.", Schema: schema(nil, map[string]any{argSystemID: systemIDProp, argMonth: prop("string", "Month as YYYY-MM (default: the current month).")}), Handler: t.reportMonth},
		{Name: "report_compare", Description: "Side-by-side comparison of two calendar months.", Schema: schema([]string{argMonthA, argMonthB}, map[string]any{argSystemID: systemIDProp, argMonthA: prop("string", "First month, YYYY-MM."), argMonthB: prop("string", "Second month, YYYY-MM.")}), Handler: t.reportCompare},
	}
}

func (t *tools) envoyTools() []Tool {
	return []Tool{
		{Name: "envoy_status", Description: "Live production and consumption from the local Envoy gateway.", Schema: schema(nil, nil), Handler: t.envoyStatus},
		{Name: "envoy_inverters", Description: "Per-inverter production from the local Envoy gateway.", Schema: schema(nil, nil), Handler: t.envoyInverters},
		{Name: "envoy_meters", Description: "Meter configuration and latest readings from the local Envoy gateway.", Schema: schema(nil, nil), Handler: t.envoyMeters},
	}
}

// system resolves the system ID from the call, the configured default, or (once
// per session) the first system on the account.
func (t *tools) system(ctx context.Context, a Args) (string, error) {
	id, err := a.String(argSystemID, t.SystemID)
	if err != nil || id != "" {
		return id, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.resolved != "" {
		return t.resolved, nil
	}
	systems, err := t.Cloud.ListSystemsCtx(ctx)
	if err != nil {
		return "", fmt.Errorf("no system_id given and listing systems failed: %w", err)
	}
	if len(systems) == 0 {
		return "", errors.New("no system_id given and the account has no systems")
	}
	t.resolved = strconv.Itoa(systems[0].SystemID)
	return t.resolved, nil
}

func parseDate(a Args, name string) (string, error) {
	v, err := a.String(name, "")
	if err != nil || v == "" {
		return "", err
	}
	if _, err := time.Parse(dateLayout, v); err != nil {
		return "", fmt.Errorf("%s must be YYYY-MM-DD, got %q", name, v)
	}
	return v, nil
}

func (t *tools) listSystems(ctx context.Context, _ Args) (Result, error) {
	v, err := t.Cloud.ListSystemsCtx(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: lib.FormatSystems(v), Data: v}, nil
}

func (t *tools) getSummary(ctx context.Context, a Args) (Result, error) {
	id, err := t.system(ctx, a)
	if err != nil {
		return Result{}, err
	}
	v, err := t.Cloud.GetSystemSummaryCtx(ctx, id)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: lib.FormatSystemSummary(v), Data: v}, nil
}

func (t *tools) getDevices(ctx context.Context, a Args) (Result, error) {
	id, err := t.system(ctx, a)
	if err != nil {
		return Result{}, err
	}
	v, err := t.Cloud.ListDevicesCtx(ctx, id)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: lib.FormatDevices(v), Data: v}, nil
}

// alerts lists open alarms and events with the catalog's description and
// recommended action. The catalog is only fetched when something is open.
func (t *tools) alerts(ctx context.Context, a Args) (Result, error) {
	id, err := t.system(ctx, a)
	if err != nil {
		return Result{}, err
	}
	alarms, err := t.Cloud.ListOpenAlarmsCtx(ctx, id)
	if err != nil {
		return Result{}, err
	}
	events, err := t.Cloud.ListOpenEventsCtx(ctx, id)
	if err != nil {
		return Result{}, err
	}
	types := map[int]lib.EventType{}
	if len(alarms)+len(events) > 0 {
		catalog, err := t.Cloud.ListEventTypesCtx(ctx)
		if err != nil {
			return Result{}, err
		}
		types = lib.EventTypeIndex(catalog)
	}
	text := lib.FormatAlarms("Open Alarms", alarms, types) + "\n" + lib.FormatEvents("Open Events", events, types)
	return Result{Text: text, Data: map[string]any{"alarms": alarms, "events": events}}, nil
}

// dateRange validates the shared system_id/start_date/end_date arguments.
func (t *tools) dateRange(ctx context.Context, a Args) (id, start, end string, err error) {
	if id, err = t.system(ctx, a); err != nil {
		return
	}
	if start, err = parseDate(a, "start_date"); err != nil {
		return
	}
	if end, err = parseDate(a, "end_date"); err != nil {
		return
	}
	if start != "" && end != "" && end < start {
		err = errors.New("end_date must not be before start_date")
	}
	return
}

func (t *tools) energyLifetime(ctx context.Context, a Args) (Result, error) {
	id, start, end, err := t.dateRange(ctx, a)
	if err != nil {
		return Result{}, err
	}
	v, err := t.Cloud.GetEnergyLifetimeCtx(ctx, id, start, end)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: lib.FormatEnergyLifetime(v), Data: v}, nil
}

func (t *tools) consumptionLifetime(ctx context.Context, a Args) (Result, error) {
	id, start, end, err := t.dateRange(ctx, a)
	if err != nil {
		return Result{}, err
	}
	v, err := t.Cloud.GetConsumptionLifetimeCtx(ctx, id, start, end)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: lib.FormatConsumptionLifetime(v), Data: v}, nil
}

func (t *tools) reportToday(ctx context.Context, a Args) (Result, error) {
	id, err := t.system(ctx, a)
	if err != nil {
		return Result{}, err
	}
	summary, err := t.Cloud.GetSystemSummaryCtx(ctx, id)
	if err != nil {
		return Result{}, err
	}
	consWh := 0
	today := t.Now().Format(dateLayout)
	// Consumption is optional (no consumption meter), so a failure only drops that line.
	if cons, cerr := t.Cloud.GetConsumptionLifetimeCtx(ctx, id, today, today); cerr == nil && cons != nil && len(cons.Consumption) > 0 {
		consWh = cons.Consumption[0]
	}
	return Result{
		Text: lib.FormatTodaySummary(summary, consWh, t.Rate),
		Data: map[string]any{"summary": summary, "consumption_wh": consWh, keyRate: t.Rate},
	}, nil
}

func (t *tools) reportWeek(ctx context.Context, a Args) (Result, error) {
	id, err := t.system(ctx, a)
	if err != nil {
		return Result{}, err
	}
	days, err := a.Int("days", 7)
	if err != nil {
		return Result{}, err
	}
	if days < 1 || days > maxWeekDays {
		return Result{}, fmt.Errorf("days must be between 1 and %d", maxWeekDays)
	}
	yesterday := t.Now().AddDate(0, 0, -1)
	start := yesterday.AddDate(0, 0, -(days - 1)).Format(dateLayout)
	end := yesterday.Format(dateLayout)
	prod, err := t.Cloud.GetEnergyLifetimeCtx(ctx, id, start, end)
	if err != nil {
		return Result{}, err
	}
	cons, cerr := t.Cloud.GetConsumptionLifetimeCtx(ctx, id, start, end)
	if cerr != nil {
		cons = nil
	}
	rows := lib.BuildDailyRows(prod, cons, days)
	return Result{Text: lib.FormatWeekReport(rows, t.Rate), Data: map[string]any{"days": len(rows), "rows": rows, keyRate: t.Rate}}, nil
}

func (t *tools) monthData(ctx context.Context, id, month string) (*lib.EnergyLifetime, *lib.ConsumptionLifetime, error) {
	start, end, err := lib.MonthDateRangeIn(month, t.Now())
	if err != nil {
		return nil, nil, err
	}
	prod, err := t.Cloud.GetEnergyLifetimeCtx(ctx, id, start, end)
	if err != nil {
		return nil, nil, err
	}
	cons, cerr := t.Cloud.GetConsumptionLifetimeCtx(ctx, id, start, end)
	if cerr != nil {
		cons = nil
	}
	return prod, cons, nil
}

func (t *tools) reportMonth(ctx context.Context, a Args) (Result, error) {
	id, err := t.system(ctx, a)
	if err != nil {
		return Result{}, err
	}
	month, err := a.String(argMonth, t.Now().Format("2006-01"))
	if err != nil {
		return Result{}, err
	}
	prod, cons, err := t.monthData(ctx, id, month)
	if err != nil {
		return Result{}, err
	}
	data := map[string]any{argMonth: month, keyRate: t.Rate}
	if len(prod.Production) > 0 {
		data["production"] = lib.ComputeMonthStats(prod.Production)
	}
	if cons != nil && len(cons.Consumption) > 0 {
		data["consumption"] = lib.ComputeMonthStats(cons.Consumption)
	}
	return Result{Text: lib.FormatMonthReport(id, month, prod, cons, t.Rate), Data: data}, nil
}

func (t *tools) reportCompare(ctx context.Context, a Args) (Result, error) {
	id, err := t.system(ctx, a)
	if err != nil {
		return Result{}, err
	}
	monthA, err := a.String(argMonthA, "")
	if err != nil {
		return Result{}, err
	}
	monthB, err := a.String(argMonthB, "")
	if err != nil {
		return Result{}, err
	}
	if monthA == "" || monthB == "" {
		return Result{}, errors.New("month_a and month_b are required (YYYY-MM)")
	}
	prodA, _, err := t.monthData(ctx, id, monthA)
	if err != nil {
		return Result{}, err
	}
	prodB, _, err := t.monthData(ctx, id, monthB)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Text: lib.FormatMonthComparison(id, monthA, monthB, prodA, prodB, t.Rate),
		Data: map[string]any{
			argMonthA: map[string]any{argMonth: monthA, "stats": lib.ComputeMonthStats(prodA.Production)},
			argMonthB: map[string]any{argMonth: monthB, "stats": lib.ComputeMonthStats(prodB.Production)},
			keyRate:   t.Rate,
		},
	}, nil
}

func (t *tools) envoyStatus(ctx context.Context, _ Args) (Result, error) {
	v, err := t.Envoy.GetEnvoyProductionCtx(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: lib.FormatEnvoyProduction(v), Data: v}, nil
}

func (t *tools) envoyInverters(ctx context.Context, _ Args) (Result, error) {
	v, err := t.Envoy.GetInverterReadingsCtx(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{Text: lib.FormatInverterReadings(v), Data: v}, nil
}

func (t *tools) envoyMeters(ctx context.Context, _ Args) (Result, error) {
	cfg, err := t.Envoy.GetMeterConfigCtx(ctx)
	if err != nil {
		return Result{}, err
	}
	readings, err := t.Envoy.GetMeterReadingsCtx(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Text: lib.FormatMeterConfig(cfg) + "\n" + lib.FormatMeterData(readings),
		Data: map[string]any{"config": cfg, "readings": readings},
	}, nil
}
