package lib

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const tsLayout = "2006-01-02 15:04:05"

func formatLocation(city, state string) string {
	if city == "" {
		return state
	}
	if state == "" {
		return city
	}
	return city + ", " + state
}

// FormatSystems formats a list of systems as a human-readable table.
func FormatSystems(systems []System) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Systems (%d) ===\n\n", len(systems))

	if len(systems) == 0 {
		b.WriteString("  No systems found.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "  %-12s %-20s %-10s %8s  %s\n", "SYSTEM ID", "NAME", "STATUS", "MODULES", "LOCATION")
	for _, s := range systems {
		fmt.Fprintf(&b, "  %-12d %-20s %-10s %8d  %s\n", s.SystemID, s.Name, s.Status, s.Modules, formatLocation(s.City, s.State))
	}

	return b.String()
}

// FormatSystemSummary formats a system summary as human-readable key-value pairs.
func FormatSystemSummary(s *SystemSummary) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== System Summary (%d) ===\n\n", s.SystemID)
	fmt.Fprintf(&b, "  Status:          %s\n", s.Status)
	fmt.Fprintf(&b, "  Current Power:   %d W\n", s.CurrentPower)
	fmt.Fprintf(&b, "  Modules:         %d\n", s.Modules)
	fmt.Fprintf(&b, "  Size:            %d W\n", s.SizeW)
	fmt.Fprintf(&b, "  Energy Today:    %.2f kWh\n", float64(s.EnergyToday)/1000.0)
	fmt.Fprintf(&b, "  Energy Lifetime: %.1f kWh\n", float64(s.EnergyLifetime)/1000.0)

	if s.LastReportAt > 0 {
		t := time.Unix(s.LastReportAt, 0)
		fmt.Fprintf(&b, "  Last Report:     %s\n", t.Format(tsLayout))
	}

	return b.String()
}

// FormatDevices formats a list of devices as a human-readable table.
func FormatDevices(devices []Device) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Devices (%d) ===\n\n", len(devices))

	if len(devices) == 0 {
		b.WriteString("  No devices found.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "  %-10s %-14s %-14s %-12s %-10s %s\n", "ID", "TYPE", "SERIAL", "MODEL", "STATUS", "LAST REPORT")
	for _, d := range devices {
		lastReport := ""
		if d.LastReportAt > 0 {
			lastReport = time.Unix(d.LastReportAt, 0).Format(tsLayout)
		}
		fmt.Fprintf(&b, "  %-10d %-14s %-14s %-12s %-10s %s\n", d.ID, d.Type, d.SerialNumber, d.Model, d.Status, lastReport)
	}

	return b.String()
}

// FormatMeterReadings formats production meter readings as a human-readable table.
func FormatMeterReadings(readings []MeterReading) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Production Meter Readings (%d) ===\n\n", len(readings))

	if len(readings) == 0 {
		b.WriteString("  No readings found.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "  %-14s %12s  %s\n", "SERIAL", "VALUE (Wh)", "READ AT")
	for _, r := range readings {
		readAt := ""
		if r.ReadAt > 0 {
			readAt = time.Unix(r.ReadAt, 0).Format(tsLayout)
		}
		fmt.Fprintf(&b, "  %-14s %12d  %s\n", r.SerialNumber, r.Value, readAt)
	}

	return b.String()
}

// FormatEnergyLifetime formats energy lifetime data as a summary with recent days.
func FormatEnergyLifetime(e *EnergyLifetime) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Energy Lifetime (System %d) ===\n\n", e.SystemID)
	fmt.Fprintf(&b, "  Start Date:  %s\n", e.StartDate)
	fmt.Fprintf(&b, "  Days:        %d\n", len(e.Production))

	if len(e.Production) == 0 {
		return b.String()
	}

	var total int
	for _, v := range e.Production {
		total += v
	}
	totalKWh := float64(total) / 1000.0
	avgKWh := totalKWh / float64(len(e.Production))

	fmt.Fprintf(&b, "  Total:       %.1f kWh\n", totalKWh)
	fmt.Fprintf(&b, "  Daily Avg:   %.1f kWh\n", avgKWh)

	// Show last 7 days (or fewer if less data available).
	showDays := 7
	if len(e.Production) < showDays {
		showDays = len(e.Production)
	}

	b.WriteString("\n  Last Days:\n")
	fmt.Fprintf(&b, "  %-12s %10s\n", "DATE", "PRODUCTION")

	startTime, err := time.Parse("2006-01-02", e.StartDate)
	if err != nil {
		return b.String()
	}

	offset := len(e.Production) - showDays
	for i := offset; i < len(e.Production); i++ {
		date := startTime.AddDate(0, 0, i).Format("2006-01-02")
		fmt.Fprintf(&b, "  %-12s %8.1f kWh\n", date, float64(e.Production[i])/1000.0)
	}

	return b.String()
}

// FormatConsumptionLifetime formats consumption lifetime data as a summary with recent days.
func FormatConsumptionLifetime(c *ConsumptionLifetime) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Consumption Lifetime (System %d) ===\n\n", c.SystemID)
	fmt.Fprintf(&b, "  Start Date:  %s\n", c.StartDate)
	fmt.Fprintf(&b, "  Days:        %d\n", len(c.Consumption))

	if len(c.Consumption) == 0 {
		return b.String()
	}

	var total int
	for _, v := range c.Consumption {
		total += v
	}
	totalKWh := float64(total) / 1000.0
	avgKWh := totalKWh / float64(len(c.Consumption))

	fmt.Fprintf(&b, "  Total:       %.1f kWh\n", totalKWh)
	fmt.Fprintf(&b, "  Daily Avg:   %.1f kWh\n", avgKWh)

	showDays := 7
	if len(c.Consumption) < showDays {
		showDays = len(c.Consumption)
	}

	b.WriteString("\n  Last Days:\n")
	fmt.Fprintf(&b, "  %-12s %12s\n", "DATE", "CONSUMPTION")

	startTime, err := time.Parse("2006-01-02", c.StartDate)
	if err != nil {
		return b.String()
	}

	offset := len(c.Consumption) - showDays
	for i := offset; i < len(c.Consumption); i++ {
		date := startTime.AddDate(0, 0, i).Format("2006-01-02")
		fmt.Fprintf(&b, "  %-12s %10.1f kWh\n", date, float64(c.Consumption[i])/1000.0)
	}

	return b.String()
}

// FormatSystem formats a single system as human-readable key-value pairs.
func FormatSystem(s *System) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== System %d ===\n\n", s.SystemID)
	fmt.Fprintf(&b, "  Name:        %s\n", s.Name)
	fmt.Fprintf(&b, "  Status:      %s\n", s.Status)
	fmt.Fprintf(&b, "  Modules:     %d\n", s.Modules)

	if loc := formatLocation(s.City, s.State); loc != "" {
		fmt.Fprintf(&b, "  Location:    %s\n", loc)
	}
	if s.TimeZone != "" {
		fmt.Fprintf(&b, "  Time Zone:   %s\n", s.TimeZone)
	}

	return b.String()
}

// FormatInverterReadings formats per-inverter readings as a human-readable table.
func FormatInverterReadings(readings []InverterReading) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Inverter Readings (%d) ===\n\n", len(readings))

	if len(readings) == 0 {
		b.WriteString("  No readings found.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "  %-16s %8s %8s  %s\n", "SERIAL", "NOW (W)", "MAX (W)", "LAST REPORT")
	for _, r := range readings {
		lastReport := ""
		if r.LastReportDate > 0 {
			lastReport = time.Unix(r.LastReportDate, 0).Format(tsLayout)
		}
		fmt.Fprintf(&b, "  %-16s %8d %8d  %s\n", r.SerialNumber, r.LastReportWatts, r.MaxReportWatts, lastReport)
	}

	return b.String()
}

// FormatMeterConfig formats meter configuration as a human-readable table.
func FormatMeterConfig(configs []MeterConfig) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Meter Configuration (%d) ===\n\n", len(configs))

	if len(configs) == 0 {
		b.WriteString("  No meters found.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "  %-12s %-10s %-16s %-10s %s\n", "EID", "STATE", "TYPE", "PHASE MODE", "PHASES")
	for _, m := range configs {
		fmt.Fprintf(&b, "  %-12d %-10s %-16s %-10s %d\n", m.EID, m.State, m.MeasurementType, m.PhaseMode, m.PhaseCount)
	}

	return b.String()
}

// FormatMeterData formats meter readings as a human-readable table.
func FormatMeterData(data []MeterData) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Meter Readings (%d) ===\n\n", len(data))

	if len(data) == 0 {
		b.WriteString("  No readings found.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "  %-12s %10s %10s %8s %8s  %s\n", "EID", "ACT (W)", "APPR (W)", "VOLTS", "AMPS", "TIMESTAMP")
	for _, m := range data {
		ts := ""
		if m.Timestamp > 0 {
			ts = time.Unix(m.Timestamp, 0).Format(tsLayout)
		}
		fmt.Fprintf(&b, "  %-12d %10.1f %10.1f %8.1f %8.3f  %s\n", m.EID, m.ActPower, m.ApprntPwr, m.RmsVoltage, m.RmsCurrent, ts)
	}

	return b.String()
}

// FormatEnvoyProduction formats local Envoy production and consumption data as a text table.
func FormatEnvoyProduction(p *EnvoyProduction) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Envoy Production (%d sources) ===\n\n", len(p.Production))
	fmt.Fprintf(&b, "  %-12s %6s %10s %12s %14s\n", "TYPE", "COUNT", "NOW (W)", "TODAY (Wh)", "LIFETIME (Wh)")
	fmt.Fprintf(&b, "  %-12s %6s %10s %12s %14s\n", "------------", "------", "----------", "------------", "--------------")
	for _, e := range p.Production {
		fmt.Fprintf(&b, "  %-12s %6d %10.1f %12.1f %14.1f\n", e.Type, e.ActiveCount, e.WNow, e.WhToday, e.WhLifetime)
	}

	if len(p.Consumption) > 0 {
		fmt.Fprintf(&b, "\n=== Envoy Consumption (%d sources) ===\n\n", len(p.Consumption))
		fmt.Fprintf(&b, "  %-12s %-22s %6s %10s %12s\n", "TYPE", "MEASUREMENT", "COUNT", "NOW (W)", "TODAY (Wh)")
		fmt.Fprintf(&b, "  %-12s %-22s %6s %10s %12s\n", "------------", "----------------------", "------", "----------", "------------")
		for _, e := range p.Consumption {
			fmt.Fprintf(&b, "  %-12s %-22s %6d %10.1f %12.1f\n", e.Type, e.MeasurementType, e.ActiveCount, e.WNow, e.WhToday)
		}
	}

	return b.String()
}

// FormatEnvoySensors formats local Envoy sensor readings as a text table.
func FormatEnvoySensors(readings []SensorReading) string {
	var b strings.Builder

	fmt.Fprintf(&b, "=== Envoy Sensor Readings (%d) ===\n\n", len(readings))
	if len(readings) == 0 {
		b.WriteString("  No sensor readings found.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "  %-22s %10s %11s %11s %10s %6s\n", "MEASUREMENT", "ACTIVE (W)", "VOLTAGE (V)", "CURRENT (A)", "FREQ (Hz)", "PF")
	fmt.Fprintf(&b, "  %-22s %10s %11s %11s %10s %6s\n", "----------------------", "----------", "-----------", "-----------", "----------", "------")
	for _, r := range readings {
		fmt.Fprintf(&b, "  %-22s %10.1f %11.1f %11.3f %10.2f %6.3f\n", r.MeasurementType, r.ActivePower, r.RmsVoltage, r.RmsCurrent, r.Frequency, r.PowerFactor)
	}

	return b.String()
}

// FormatBatteryStatus formats battery status as human-readable key-value pairs.
func FormatBatteryStatus(b2 *BatteryStatus) string {
	var b strings.Builder

	b.WriteString("=== Battery Status ===\n\n")
	fmt.Fprintf(&b, "  Status:          %s\n", b2.Status)
	fmt.Fprintf(&b, "  Battery Count:   %d\n", b2.BatteryCount)
	fmt.Fprintf(&b, "  Charge:          %.1f%%\n", b2.ChargePercent)
	fmt.Fprintf(&b, "  Stored Lifetime: %.1f kWh\n", float64(b2.EnergyStoredLifetime)/1000.0)
	fmt.Fprintf(&b, "  Used Lifetime:   %.1f kWh\n", float64(b2.EnergyConsumedLifetime)/1000.0)

	return b.String()
}

// FormatStreamMeterEvent formats a single real-time SSE meter event as one text line.
func FormatStreamMeterEvent(e *StreamMeterEvent) string {
	ts := time.Unix(e.Timestamp, 0).Format(tsLayout)
	return fmt.Sprintf("%s  eid=%-12d  act=%8.1f W  app=%8.1f VA  react=%8.1f var  %6.1f V  %7.3f A  pf=%5.2f  %5.2f Hz",
		ts, e.EID, e.ActPower, e.ApprntPwr, e.ReactPwr, e.RmsVoltage, e.RmsCurrent, e.PwrFactor, e.Frequency)
}

// FormatLatestTelemetry formats the latest telemetry readings, one line per
// channel, grouped by device type with groups in alphabetical order.
func FormatLatestTelemetry(t *LatestTelemetry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== Latest Telemetry (%d) ===\n", t.SystemID)
	if len(t.Devices) == 0 {
		b.WriteString("\n  No telemetry reported.\n")
		return b.String()
	}
	groups := make([]string, 0, len(t.Devices))
	for g := range t.Devices {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	for _, g := range groups {
		fmt.Fprintf(&b, "\n  %s\n", g)
		for _, d := range t.Devices[g] {
			name := d.Name
			if name == "" {
				name = fmt.Sprintf("#%d", d.ID)
			}
			fmt.Fprintf(&b, "    %-20s %9.1f W", name, d.Power)
			if d.OperationalMode != "" {
				fmt.Fprintf(&b, "  %s", d.OperationalMode)
			}
			if d.LastReportAt > 0 {
				fmt.Fprintf(&b, "  %s", time.Unix(d.LastReportAt, 0).Format(tsLayout))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// severityNames maps the v4 alarm severity codes.
var severityNames = map[int]string{1: "fatal", 2: "error", 3: "warning", 4: "info", 5: "debug", 6: "none"}

// SeverityName returns a lowercase name for a v4 alarm severity code.
func SeverityName(sev int) string {
	if n, ok := severityNames[sev]; ok {
		return n
	}
	return "unknown"
}

// describeType returns the display name and recommended action for an event type.
func describeType(id int, types map[int]EventType) (name, action string) {
	if t, ok := types[id]; ok {
		name = t.EventName
		if name == "" {
			name = t.EventDescription
		}
		return name, t.RecommendedAction
	}
	return fmt.Sprintf("type %d", id), ""
}

// FormatAlarms formats alarms with catalog descriptions and recommended actions.
// title names the section, e.g. "Open Alarms".
func FormatAlarms(title string, alarms []Alarm, types map[int]EventType) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== %s (%d) ===\n", title, len(alarms))
	if len(alarms) == 0 {
		b.WriteString("\n  None.\n")
		return b.String()
	}
	for _, a := range alarms {
		name, action := describeType(a.EventTypeID, types)
		fmt.Fprintf(&b, "\n  %s  [%s]\n", name, SeverityName(a.Severity))
		if a.AlarmStartTime > 0 {
			fmt.Fprintf(&b, "    Since:   %s\n", time.Unix(a.AlarmStartTime, 0).Format(tsLayout))
		}
		if serials := AlarmSerials(a); len(serials) > 0 {
			fmt.Fprintf(&b, "    Devices: %s\n", strings.Join(serials, ", "))
		}
		if action != "" {
			fmt.Fprintf(&b, "    Action:  %s\n", action)
		}
	}
	return b.String()
}

// AlarmSerials returns the sorted, de-duplicated serial numbers an alarm affects.
func AlarmSerials(a Alarm) []string {
	seen := map[string]bool{}
	var out []string
	for _, devs := range a.Events {
		for _, d := range devs {
			if d.SerialNumber != "" && !seen[d.SerialNumber] {
				seen[d.SerialNumber] = true
				out = append(out, d.SerialNumber)
			}
		}
	}
	sort.Strings(out)
	return out
}

// FormatEvents formats events with catalog descriptions and recommended actions.
func FormatEvents(title string, events []Event, types map[int]EventType) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== %s (%d) ===\n", title, len(events))
	if len(events) == 0 {
		b.WriteString("\n  None.\n")
		return b.String()
	}
	for _, e := range events {
		name, action := describeType(e.EventTypeID, types)
		fmt.Fprintf(&b, "\n  %s  [%s]\n", name, e.Status)
		if e.EventStartTime > 0 {
			fmt.Fprintf(&b, "    Since:   %s\n", time.Unix(e.EventStartTime, 0).Format(tsLayout))
		}
		if e.SerialNumber != "" {
			fmt.Fprintf(&b, "    Device:  %s\n", e.SerialNumber)
		}
		if action != "" {
			fmt.Fprintf(&b, "    Action:  %s\n", action)
		}
	}
	return b.String()
}

func pctOrDash(p *int) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprintf("%d%%", *p)
}

func boolOrDash(b *bool) string {
	switch {
	case b == nil:
		return "-"
	case *b:
		return "yes"
	}
	return "no"
}

// FormatBattery formats the Ensemble inventory with per-battery power and the
// aggregate state. power and sec may be nil when those endpoints are unavailable.
func FormatBattery(inv []EnsembleInventoryGroup, power *EnsemblePower, sec *EnsembleSecCtrl) string {
	var b strings.Builder
	b.WriteString("=== Battery ===\n")
	watts := map[string]int{}
	if power != nil {
		for _, d := range power.Devices {
			if d.RealPowerMW != nil {
				watts[d.SerialNum] = *d.RealPowerMW / 1000
			}
		}
	}
	count := 0
	for _, g := range inv {
		if len(g.Devices) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n  %s\n", g.Type)
		for _, d := range g.Devices {
			count++
			fmt.Fprintf(&b, "    %-14s %-18s charge %-4s comm %-3s operating %-3s", d.SerialNum, d.AdminState, pctOrDash(d.PercentFull), boolOrDash(d.Communicating), boolOrDash(d.Operating))
			if w, ok := watts[d.SerialNum]; ok {
				fmt.Fprintf(&b, "  %6d W", w)
			}
			b.WriteString("\n")
		}
	}
	if count == 0 {
		b.WriteString("\n  No batteries installed.\n")
	}
	if sec != nil {
		b.WriteString("\n  Aggregate\n")
		if sec.AggSOC != nil {
			fmt.Fprintf(&b, "    State of charge   %.0f%%\n", *sec.AggSOC)
		}
		if sec.ConfiguredBackup != nil {
			fmt.Fprintf(&b, "    Backup reserve    %d%%\n", *sec.ConfiguredBackup)
		}
		if sec.EncAggAvailEnergy != nil {
			fmt.Fprintf(&b, "    Available energy  %.0f Wh\n", *sec.EncAggAvailEnergy)
		}
		fmt.Fprintf(&b, "    Shutdown          %t\n", sec.Shutdown)
	}
	return b.String()
}

// mw converts milliwatts to watts.
func mw(v float64) float64 { return v / 1000 }

// FormatGrid formats grid connection state, relay state, live flows and storage settings.
// Any argument except status may be nil.
func FormatGrid(status GridStatus, relay *EnsembleRelay, live *LiveDataStatus, settings *StorageSettings) string {
	var b strings.Builder
	b.WriteString("=== Grid ===\n\n")
	fmt.Fprintf(&b, "  Connection:   %s", status.State)
	if status.Source != "" {
		fmt.Fprintf(&b, "  (from %s)", status.Source)
	}
	b.WriteString("\n")
	if relay != nil {
		fmt.Fprintf(&b, "  Mains relay:  admin %s, oper %s\n", dashIfEmpty(relay.MainsAdminState), dashIfEmpty(relay.MainsOperState))
		if relay.GridMode != "" {
			fmt.Fprintf(&b, "  Grid mode:    %s\n", relay.GridMode)
		}
	}
	if live != nil {
		m := live.Meters
		b.WriteString("\n  Live flows\n")
		fmt.Fprintf(&b, "    Solar     %9.0f W\n    Grid      %9.0f W\n    Load      %9.0f W\n    Storage   %9.0f W\n", mw(m.PV.AggPMW), mw(m.Grid.AggPMW), mw(m.Load.AggPMW), mw(m.Storage.AggPMW))
		if m.SOC != nil {
			fmt.Fprintf(&b, "    Battery state of charge  %d%%\n", *m.SOC)
		}
	}
	if settings != nil {
		b.WriteString("\n  Storage settings\n")
		fmt.Fprintf(&b, "    Mode              %s\n    Reserved charge   %.0f%%\n    Charge from grid  %t\n", dashIfEmpty(settings.Mode), settings.ReservedSOC, settings.ChargeFromGrid)
	}
	return b.String()
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// FormatEVChargers formats the EV charger list.
func FormatEVChargers(chargers []EVCharger) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== EV Chargers (%d) ===\n", len(chargers))
	if len(chargers) == 0 {
		b.WriteString("\n  None.\n")
	}
	for _, c := range chargers {
		fmt.Fprintf(&b, "\n  %s  (%s)\n    Serial: %s  Status: %s  Firmware: %s\n", dashIfEmpty(c.Name), dashIfEmpty(c.Model), c.SerialNumber, dashIfEmpty(c.Status), dashIfEmpty(c.Firmware))
		if c.LastReportAt > 0 {
			fmt.Fprintf(&b, "    Last report: %s\n", time.Unix(c.LastReportAt, 0).Format(tsLayout))
		}
	}
	return b.String()
}

// FormatEVSessions formats charging sessions with totals.
func FormatEVSessions(sessions []EVSession) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== EV Sessions (%d) ===\n", len(sessions))
	if len(sessions) == 0 {
		b.WriteString("\n  None.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "\n  %-17s %9s %10s %8s %8s\n", "Start", "Energy", "Duration", "Miles", "Cost")
	var wh, cost float64
	for _, s := range sessions {
		wh += s.EnergyAdded
		cost += s.Cost
		fmt.Fprintf(&b, "  %-17s %6.2f kWh %10s %8.1f %8.2f\n", time.Unix(s.StartTime, 0).Format("2006-01-02 15:04"), s.EnergyAdded/1000, (time.Duration(s.Duration) * time.Second).String(), s.MilesAdded, s.Cost)
	}
	fmt.Fprintf(&b, "\n  Total: %.2f kWh, cost %.2f\n", wh/1000, cost)
	return b.String()
}

// FormatEVSchedules formats charging schedules.
func FormatEVSchedules(schedules []EVSchedule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== EV Schedules (%d) ===\n", len(schedules))
	if len(schedules) == 0 {
		b.WriteString("\n  None.\n")
	}
	for _, s := range schedules {
		fmt.Fprintf(&b, "\n  %s  active: %t\n", dashIfEmpty(s.Type), s.IsActive)
		for _, w := range s.Schedules {
			fmt.Fprintf(&b, "    days %v  %s-%s  level %d\n", w.Days, w.StartTime, w.EndTime, w.ChargingLevel)
		}
	}
	return b.String()
}

// FormatEVLifetime formats daily EV charging energy starting at StartDate.
func FormatEVLifetime(l *EVLifetime) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== EV Charging Energy (system %d) ===\n", l.SystemID)
	start, err := time.Parse("2006-01-02", l.StartDate)
	if err != nil || len(l.Consumption) == 0 {
		b.WriteString("\n  No data.\n")
		return b.String()
	}
	total := 0
	fmt.Fprintf(&b, "\n  %-12s %10s\n", "Date", "Energy")
	for i, wh := range l.Consumption {
		total += wh
		fmt.Fprintf(&b, "  %-12s %7.2f kWh\n", start.AddDate(0, 0, i).Format("2006-01-02"), float64(wh)/1000)
	}
	fmt.Fprintf(&b, "\n  Total: %.2f kWh\n", float64(total)/1000)
	return b.String()
}
