# API Coverage

## Cloud API (v4)

| Endpoint | Method |
|---|---|
| `GET /api/v4/systems` | `ListSystems[Ctx]()` |
| `GET /api/v4/systems/{id}` | `GetSystem[Ctx]()` |
| `GET /api/v4/systems/{id}/summary` | `GetSystemSummary[Ctx]()` |
| `GET /api/v4/systems/{id}/devices` | `ListDevices[Ctx]()` (all device types, each tagged with `Type`) |
| `GET /api/v4/systems/{id}/production_meter_readings` | `GetProductionMeterReadings[Ctx]()` |
| `GET /api/v4/systems/{id}/energy_lifetime` | `GetEnergyLifetime[Ctx]()` |
| `GET /api/v4/systems/{id}/consumption_lifetime` | `GetConsumptionLifetime[Ctx]()` |
| `GET /api/v4/systems/{id}/battery_lifetime` | `GetBatteryStatus[Ctx]()` |

Also: `latest_telemetry` (`GetLatestTelemetry[Ctx]`, `enphase now`). The response shape is
modeled from the Enphase v4 docs and tolerates unknown fields; verify against a live system.
Alarms and events (`ListOpenAlarms`, `ListOpenEvents`, `ListEventTypes`, `ListAlarmHistory`,
`ListEventHistory`; `alerts`, `watch`): `open_alarms`, `open_events`, `alarms`,
`events`, plus the account-wide `/api/v4/systems/event_types`. Response shapes follow
Enphase's published v4 swagger spec (lists are grouped under a map key and flattened by the
client); they were not checked against a live system.

## Local Envoy

| Endpoint | Method |
|---|---|
| `GET /production.json` | `GetEnvoyProduction[Ctx]()` |
| `GET /ivp/sensors/readings_object` | `GetEnvoySensors[Ctx]()` |
| `GET /api/v1/production` | `GetEnvoySimpleProduction[Ctx]()` |
| `GET /api/v1/production/inverters` | `GetInverterReadings[Ctx]()` |
| `GET /ivp/meters` | `GetMeterConfig[Ctx]()` |
| `GET /ivp/meters/readings` | `GetMeterReadings[Ctx]()` |
| `GET /stream/meter` (SSE) | `StreamMeter(ctx, handler)` |

- `/info` (unauthenticated XML): `GetEnvoyInfo[Ctx]()`, `ParseEnvoyInfo` (serial, firmware, metered, gateway clock)
- Discovery and probing: `Discover()`, `ScanHosts()`, `Client.Probe()` (see `envoy discover` / `envoy probe`)

## Authentication

| Flow | Method |
|---|---|
| Token refresh | `RefreshAccessToken[Ctx]()` |
| Auth code exchange | `ExchangeAuthCode[Ctx]()` |
| Envoy JWT acquisition | `GetEnvoyToken[Ctx]()` |
| Envoy JWT caching | `EnsureEnvoyToken(ctx, ...)` |

## Test doubles

`lib/mockenvoy` serves `/info`, `/production.json`, `/ivp/sensors/readings_object`,
`/api/v1/production`, `/api/v1/production/inverters`, `/ivp/meters`, `/ivp/meters/readings`
and the `/stream/meter` SSE feed. `lib/mockcloud` serves the eight cloud v4 endpoints the
client calls (systems, system, summary, devices, energy/consumption/battery lifetime and
production meter readings) for system `1234567`.

## Battery, grid and EV

Local Envoy (community-documented, firmware dependent; a 404 maps to `ErrUnsupportedFirmware`):
`/ivp/ensemble/inventory`, `/ivp/ensemble/power`, `/ivp/ensemble/secctrl`,
`/ivp/ensemble/relay`, `/ivp/livedata/status`, and the `storage_settings` section of
`/admin/lib/tariff`. The shapes were written from community documentation and not checked
against real hardware.

Cloud v4 (shapes from Enphase's swagger spec): `ev_charger/devices`,
`ev_charger/{serial}/sessions`, `/schedules` and `/lifetime`.

## Grid import and export

`energy_import_lifetime` and `energy_export_lifetime` (cloud v4, need a consumption meter) are
available as `GetEnergyImportLifetimeCtx` and `GetEnergyExportLifetimeCtx` and used by `report bill`.

