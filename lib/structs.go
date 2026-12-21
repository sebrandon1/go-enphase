package lib

// System represents an Enphase solar system.
type System struct {
	SystemID    int    `json:"system_id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Modules     int    `json:"modules"`
	City        string `json:"city"`
	State       string `json:"state"`
	Country     string `json:"country"`
	TimeZone    string `json:"timezone"`
	PublicName  string `json:"public_name"`
	ReferenceID string `json:"reference"`
}

// systemsResponse wraps the API response for listing systems.
type systemsResponse struct {
	Systems []System `json:"systems"`
}

// SystemSummary represents a system's production summary.
type SystemSummary struct {
	SystemID       int    `json:"system_id"`
	Modules        int    `json:"modules"`
	Status         string `json:"status"`
	CurrentPower   int    `json:"current_power"`
	EnergyToday    int    `json:"energy_today"`
	EnergyLifetime int    `json:"energy_lifetime"`
	LastReportAt   int64  `json:"last_report_at"`
	SizeW          int    `json:"size_w"`
	SummaryDate    string `json:"summary_date"`
}

// Device represents a device (microinverter, battery, etc.) in a system.
type Device struct {
	ID           int    `json:"id"`
	SerialNumber string `json:"serial_number"`
	Model        string `json:"model"`
	PartNumber   string `json:"part_number"`
	Status       string `json:"status"`
	LastReportAt int64  `json:"last_report_at"`
	// Type is the device category (e.g. "micro_inverter", "ac_battery"), set by ListDevices.
	Type string `json:"type,omitempty"`
}

// Device category names reported in Device.Type.
const (
	DeviceTypeMicroInverter = "micro_inverter"
	DeviceTypeGateway       = "gateway"
	DeviceTypeMeter         = "meter"
	DeviceTypeQRelay        = "q_relay"
	DeviceTypeACBattery     = "ac_battery"
	DeviceTypeEncharge      = "encharge"
	DeviceTypeEnpower       = "enpower"
)

// devicesResponse wraps the API response for listing devices.
type devicesResponse struct {
	Micro       []Device `json:"micro_inverters"`
	Gateways    []Device `json:"gateways"`
	Meters      []Device `json:"meters"`
	QRelays     []Device `json:"q_relays"`
	ACBatteries []Device `json:"ac_batteries"`
	Encharges   []Device `json:"encharges"`
	Enpowers    []Device `json:"enpowers"`
}

// all flattens every device category into one slice, tagging each device with its Type.
func (r *devicesResponse) all() []Device {
	groups := []struct {
		typ     string
		devices []Device
	}{
		{DeviceTypeMicroInverter, r.Micro},
		{DeviceTypeGateway, r.Gateways},
		{DeviceTypeMeter, r.Meters},
		{DeviceTypeQRelay, r.QRelays},
		{DeviceTypeACBattery, r.ACBatteries},
		{DeviceTypeEncharge, r.Encharges},
		{DeviceTypeEnpower, r.Enpowers},
	}
	var out []Device
	for _, g := range groups {
		for _, d := range g.devices {
			d.Type = g.typ
			out = append(out, d)
		}
	}
	return out
}

// MeterReading represents a production meter reading.
type MeterReading struct {
	SerialNumber string `json:"serial_number"`
	Value        int    `json:"value"`
	ReadAt       int64  `json:"read_at"`
}

// meterReadingsResponse wraps the API response for production meter readings.
type meterReadingsResponse struct {
	MeterReadings []MeterReading `json:"meter_readings"`
}

// EnergyLifetime represents lifetime energy production data.
type EnergyLifetime struct {
	StartDate  string `json:"start_date"`
	SystemID   int    `json:"system_id"`
	Production []int  `json:"production"`
}

// ConsumptionLifetime represents lifetime energy consumption data.
type ConsumptionLifetime struct {
	StartDate   string `json:"start_date"`
	SystemID    int    `json:"system_id"`
	Consumption []int  `json:"consumption"`
}

// BatteryStatus represents battery storage status for a system.
type BatteryStatus struct {
	Status                 string  `json:"status"`
	BatteryCount           int     `json:"battery_count"`
	EnergyStoredLifetime   int     `json:"energy_stored_lifetime"`
	EnergyConsumedLifetime int     `json:"energy_consumed_lifetime"`
	ChargePercent          float64 `json:"charge_percent"`
}

// TokenInfo represents OAuth2 token information.
type TokenInfo struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

// EnlightenSession represents the response from Enlighten login.
type EnlightenSession struct {
	SessionID string `json:"session_id"`
	UserID    int    `json:"user_id"`
	UserName  string `json:"user_name"`
}

// EnvoyProduction represents local Envoy production data.
type EnvoyProduction struct {
	Production  []EnvoyProductionEntry  `json:"production"`
	Consumption []EnvoyConsumptionEntry `json:"consumption"`
}

// EnvoyProductionEntry represents a single production entry from the Envoy.
type EnvoyProductionEntry struct {
	Type             string  `json:"type"`
	ActiveCount      int     `json:"activeCount"`
	ReadingTime      int64   `json:"readingTime"`
	WNow             float64 `json:"wNow"`
	WhLifetime       float64 `json:"whLifetime"`
	WhLastSevenDays  float64 `json:"whLastSevenDays"`
	WhToday          float64 `json:"whToday"`
	VahLifetime      float64 `json:"vahLifetime"`
	RmsCurrent       float64 `json:"rmsCurrent"`
	RmsVoltage       float64 `json:"rmsVoltage"`
	ReactPower       float64 `json:"reactPwr"`
	ApprntPower      float64 `json:"apprntPwr"`
	PwrFactor        float64 `json:"pwrFactor"`
	WhLastSevenDaysR float64 `json:"whLastSevenDaysR,omitempty"`
	WhTodayR         float64 `json:"whTodayR,omitempty"`
	WhLifetimeR      float64 `json:"whLifetimeR,omitempty"`
}

// EnvoyConsumptionEntry represents a single consumption entry from the Envoy.
type EnvoyConsumptionEntry struct {
	Type             string  `json:"type"`
	MeasurementType  string  `json:"measurementType"`
	ActiveCount      int     `json:"activeCount"`
	ReadingTime      int64   `json:"readingTime"`
	WNow             float64 `json:"wNow"`
	WhLifetime       float64 `json:"whLifetime"`
	WhLastSevenDays  float64 `json:"whLastSevenDays"`
	WhToday          float64 `json:"whToday"`
	VahLifetime      float64 `json:"vahLifetime"`
	RmsCurrent       float64 `json:"rmsCurrent"`
	RmsVoltage       float64 `json:"rmsVoltage"`
	ReactPower       float64 `json:"reactPwr"`
	ApprntPower      float64 `json:"apprntPwr"`
	PwrFactor        float64 `json:"pwrFactor"`
	WhLastSevenDaysR float64 `json:"whLastSevenDaysR,omitempty"`
	WhTodayR         float64 `json:"whTodayR,omitempty"`
	WhLifetimeR      float64 `json:"whLifetimeR,omitempty"`
}

// SensorReading represents a sensor reading from the local Envoy.
type SensorReading struct {
	MeasurementType string  `json:"measurementType"`
	ActivePower     float64 `json:"activePower"`
	RmsVoltage      float64 `json:"rmsVoltage"`
	RmsCurrent      float64 `json:"rmsCurrent"`
	PowerFactor     float64 `json:"pwrFactor"`
	Frequency       float64 `json:"frequency"`
}

// sensorReadingsResponse wraps the Envoy sensor readings response.
type sensorReadingsResponse struct {
	Sensors []struct {
		Readings []SensorReading `json:"readings"`
	} `json:"sensors"`
}

// EnvoySimpleProduction represents the basic production summary from /api/v1/production.
type EnvoySimpleProduction struct {
	WattsNow        float64 `json:"wattsNow"`
	WhToday         float64 `json:"whToday"`
	WhLastSevenDays float64 `json:"whLastSevenDays"`
	WhLifetime      float64 `json:"whLifetime"`
}

// InverterReading represents a single inverter's latest report from
// /api/v1/production/inverters.
type InverterReading struct {
	SerialNumber    string `json:"serialNumber"`
	LastReportDate  int64  `json:"lastReportDate"`
	LastReportWatts int    `json:"lastReportWatts"`
	MaxReportWatts  int    `json:"maxReportWatts"`
	DevType         int    `json:"devType"`
}

// MeterConfig represents the configuration of a revenue-grade meter from /ivp/meters.
type MeterConfig struct {
	EID             int    `json:"eid"`
	State           string `json:"state"`
	MeasurementType string `json:"measurementType"`
	PhaseMode       string `json:"phaseMode"`
	PhaseCount      int    `json:"phaseCount"`
}

// MeterData represents a meter reading snapshot from /ivp/meters/readings.
type MeterData struct {
	EID        int     `json:"eid"`
	Timestamp  int64   `json:"timestamp"`
	ActPower   float64 `json:"activePower"`
	ApprntPwr  float64 `json:"apparentPower"`
	ReactPwr   float64 `json:"reactivePower"`
	WhDlvdCum  float64 `json:"whDlvdCum"`
	WhRcvdCum  float64 `json:"whRcvdCum"`
	RmsCurrent float64 `json:"rmsCurrent"`
	RmsVoltage float64 `json:"rmsVoltage"`
	PwrFactor  float64 `json:"pwrFactor"`
	Frequency  float64 `json:"frequency"`
}

// StreamMeterEvent represents a single real-time meter event from the SSE stream at
// /stream/meter.
type StreamMeterEvent struct {
	EID        int     `json:"eid"`
	Timestamp  int64   `json:"timestamp"`
	ActPower   float64 `json:"activePower"`
	ApprntPwr  float64 `json:"apparentPower"`
	ReactPwr   float64 `json:"reactivePower"`
	RmsCurrent float64 `json:"rmsCurrent"`
	RmsVoltage float64 `json:"rmsVoltage"`
	PwrFactor  float64 `json:"pwrFactor"`
	Frequency  float64 `json:"frequency"`
}

// LatestTelemetry is the response of the cloud latest_telemetry endpoint: the
// most recent reading of each device group (for example "meters",
// "encharges"). The exact device groups depend on the system and plan, so
// unknown groups and fields are tolerated.
type LatestTelemetry struct {
	SystemID int                          `json:"system_id"`
	Devices  map[string][]TelemetryDevice `json:"devices"`
}

// TelemetryDevice is one device's latest reading, as the v4 latest_telemetry
// endpoint reports it. Channel applies to meters; SerialNumber to EVSE and heat
// pump devices; OperationalMode to batteries, EVSEs and heat pumps.
type TelemetryDevice struct {
	ID              int     `json:"id"`
	SerialNumber    string  `json:"serial_number"`
	Name            string  `json:"name"`
	Channel         int     `json:"channel"`
	LastReportAt    int64   `json:"last_report_at"`
	Power           float64 `json:"power"`
	OperationalMode string  `json:"operational_mode"`
}

// AlarmDevice is one device affected by an alarm.
type AlarmDevice struct {
	SerialNumber string `json:"serial_number"`
	StartDate    int64  `json:"start_date"`
	EndDate      int64  `json:"end_date"`
}

// Alarm is an alarm as returned by the Enphase v4 open_alarms and alarms
// endpoints. Severity: 1 fatal, 2 error, 3 warning, 4 info, 5 debug, 6 none.
type Alarm struct {
	ID             string                   `json:"id"`
	EventTypeID    int                      `json:"event_type_id"`
	AlarmStartTime int64                    `json:"alarm_start_time"`
	Severity       int                      `json:"severity"`
	Events         map[string][]AlarmDevice `json:"events"`
}

// Event is an event as returned by the open_events and events endpoints.
// Status is Info (transient), Open or Closed; EventEndTime is nil while open.
type Event struct {
	Status         string `json:"status"`
	EventTypeID    int    `json:"event_type_id"`
	EventStartTime int64  `json:"event_start_time"`
	EventEndTime   *int64 `json:"event_end_time"`
	SerialNumber   string `json:"serial_number"`
}

// EventType describes a kind of alarm or event and Enphase's recommended action.
type EventType struct {
	EventTypeID       int    `json:"event_type_id"`
	EventTypeKey      int    `json:"event_type_key"`
	Stateful          bool   `json:"stateful"`
	EventName         string `json:"event_name"`
	EventDescription  string `json:"event_description"`
	RecommendedAction string `json:"recommended_action"`
}

// The v4 API groups list responses under a map key (for example "alarms":
// {"alarms": [...]}), so each wrapper flattens the groups.
type alarmsResponse struct {
	Alarms map[string][]Alarm `json:"alarms"`
}

type eventsResponse struct {
	Events map[string][]Event `json:"events"`
}

type eventTypesResponse struct {
	EventTypes map[string][]EventType `json:"event_types"`
}
