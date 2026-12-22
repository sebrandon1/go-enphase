# Design note: battery and grid writes (not implemented)

go-enphase is read-only for batteries and the grid. This note records the write paths found
while building `envoy battery`, `envoy grid` and `get ev`, and why they were left out, for a
follow-up issue.

## Write endpoints found

| Endpoint | What it does |
|----------|--------------|
| `PUT /admin/lib/tariff` | Replaces the Envoy tariff, including `storage_settings` (mode, reserved charge, charge from grid). The community route for changing battery behavior locally. |
| `POST /ivp/ensemble/relay` | Opens or closes the grid relay (go on or off grid). |
| Cloud: `systems/config/{id}/battery_settings`, `storm_guard`, `load_control` | Documented in Enphase's v4 swagger spec. Needs the Megawatt plan. |
| Cloud: `ev_charger/{serial}/start_charging`, `stop_charging` | In the spec, but not available to non-partner developers. |

## Risks

- **Cloud overwrites local changes.** On firmware 8.2.4225 and later the Enphase cloud reverts
  battery-mode changes made through the local API, so a local write can appear to work and then
  silently undo itself.
- **Hardware and warranty.** Opening the grid relay islands the house; an incorrect tariff can
  stop a battery from charging or protecting the backup reserve. Neither is covered by Enphase
  support for third-party tools.
- **Whole-tariff replacement.** `PUT /admin/lib/tariff` replaces the full document, so a client
  must read, modify and write back everything, including utility rate structures it does not
  understand.
- **Authentication.** The tariff endpoint can require an installer-level token; using one blurs
  what the user has authorized.

## If writes are added later

1. A separate command group behind an explicit `--apply` (dry run by default) and, for the MCP
   server, `--allow-writes` with a destructive-marked description.
2. Read-modify-write with a diff shown before sending, a read-after-write verification, and a
   second read a few minutes later to detect the cloud reverting the change.
3. Never write the relay without an extra confirmation naming what will happen.
4. Test against the mock Envoy only; do not automate writes against real hardware in CI.
