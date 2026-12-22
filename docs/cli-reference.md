# CLI Reference

## Cloud API commands

```bash
# List all systems
go-enphase get systems

# Get system summary
go-enphase get summary --system-id 12345

# List devices
go-enphase get devices --system-id 12345

# Get production meter readings
go-enphase get production --system-id 12345

# Get lifetime energy production
go-enphase get energy-lifetime --system-id 12345 --start-date 2024-01-01 --end-date 2024-12-31

# Get lifetime consumption
go-enphase get consumption --system-id 12345

# Get battery status
go-enphase get battery --system-id 12345
```

## Authentication commands

```bash
# Check token status
go-enphase auth status

# Refresh access token
go-enphase auth refresh --refresh-token $REFRESH --client-id $CID --client-secret $CS

# Get Envoy JWT token
go-enphase auth envoy-token --email user@example.com --password mypass --envoy-serial ABC123
```

## Report commands

```bash
# Today's production summary (live snapshot: current power, energy so far, lifetime total)
go-enphase report today --system-id 12345

# Day-over-day comparison: today vs yesterday, plus current month stats
go-enphase report summary --system-id 12345

# Daily report: today's live status + last 7 days production vs consumption
go-enphase report daily --system-id 12345

# Daily report with custom trailing days
go-enphase report daily --system-id 12345 --days 14

# Last N complete days with production, consumption, totals, and averages (default 7)
go-enphase report week --system-id 12345

# Last 14 complete days
go-enphase report week --system-id 12345 --days 14

# Aggregate stats for the current calendar month
go-enphase report month --system-id 12345

# Aggregate stats for a specific calendar month
go-enphase report month --system-id 12345 2025-06

# Compare two months of production
go-enphase report compare --system-id 12345 2025-01 2025-02

# Export full production/consumption history to JSON
go-enphase report history --system-id 12345 --file ~/solar/history.json
```

All report commands support `--rate 0.13` to include dollar estimates (also configurable via `ENPHASE_RATE_PER_KWH` in the config file).

All report commands also support `--timezone America/Chicago` (or any IANA zone) to compute "today" and "yesterday" in that zone instead of the host's local time. Also configurable via `ENPHASE_TIMEZONE`.

## Local Envoy commands

```bash
# Get production/consumption
go-enphase envoy status --envoy-ip 192.168.1.100

# Get sensor readings
go-enphase envoy sensors --envoy-ip 192.168.1.100 --envoy-token $JWT

# Get per-inverter production data
go-enphase envoy inverters --envoy-ip 192.168.1.100 --envoy-token $JWT

# Get meter configuration
go-enphase envoy meters --envoy-ip 192.168.1.100 --envoy-token $JWT

# Get latest meter readings
go-enphase envoy meter-readings --envoy-ip 192.168.1.100 --envoy-token $JWT

# Stream live meter events (press Ctrl+C to stop)
# Exits 1 with an error message if the token is expired or invalid.
go-enphase envoy stream --envoy-ip 192.168.1.100 --envoy-token $JWT

# Capture scrubbed fixtures from a real Envoy (serials, tokens, MAC and IP addresses
# are replaced; review the files before committing them)
go-enphase envoy record --envoy-ip 192.168.1.100 --envoy-token $JWT --out lib/mockenvoy/testdata/metered
```

## Current power and API quota

```bash
# Latest telemetry with ONE cloud API call (cached on disk for 60 s)
go-enphase now
go-enphase now --no-cache       # force a fresh call

# Show what a command would call, without calling it (nothing is sent or counted)
go-enphase --dry-run report summary

# Used and remaining quota appear in auth status
go-enphase auth status
```

Every cloud request is counted in `quota.json` next to the config file (month counter plus
the last minute; resets each calendar month). Usage over 80% of the monthly limit prints a
warning on stderr and the CLI refuses further cloud calls at 100% unless `--ignore-quota`
is passed. The limit defaults to 1000 (the free Watt plan) and is set with
`ENPHASE_MONTHLY_QUOTA`; confirm your plan on the Enphase developer portal. An HTTP 409
from Enphase is reported as a usage-limit error with the window and time to retry, and is
never retried automatically.
## Setup and diagnostics

```bash
# Find Envoys on the LAN (mDNS first, then a scan of your local /24 only)
go-enphase envoy discover
go-enphase envoy discover --save       # write ENPHASE_ENVOY_IP / ENPHASE_ENVOY_SERIAL to the config

# Which endpoints work on this firmware, and is it metered?
go-enphase envoy probe --envoy-ip 192.168.1.100 --envoy-token $JWT

# One-shot health check: config permissions, cloud credentials, refresh-token age,
# cloud API quota used this month (warns at 80%, fails at the limit), Envoy reachability, serial match, clock skew and Envoy JWT role/expiry.
# Prints PASS/WARN/FAIL with a fix for each; exits 1 if anything FAILs. No secrets are printed.
go-enphase doctor

# Authorize in a browser and save the tokens (loopback callback, state-checked)
go-enphase auth login --redirect-uri http://127.0.0.1:8123/callback
```

Notes:
- `auth login` needs `--client-id` / `--client-secret` and a redirect URI registered on your
  Enphase developer app. A non-loopback redirect URI switches to manual mode (paste the `code`).
- The refresh-token age check estimates from the config file's modification time, which token
  saves update; refresh tokens last about a month.
- JWT claims (role, expiry) are decoded for display only; the signature is not verified.

## Mock Envoy

```bash
# Serve a fake Envoy over TLS (no hardware needed); prints --envoy-ip and --envoy-token
go-enphase mock
go-enphase mock --port 8443 --firmware non-metered --stream-interval 250ms
```

Firmware sets: `metered` (production and net-consumption meters), `non-metered`
(inverters only, empty meter lists) and `no-meters` (older firmware: `/ivp/meters*` return 404).
Every endpoint except `/info` requires a well-formed `Authorization: Bearer <jwt>` (any
signature is accepted) and returns 401 otherwise.

## Local store

```bash
# Backfill daily history into ~/.enphase/data.db (pure-Go SQLite, mode 0600, dir 0700)
go-enphase sync
go-enphase sync --dry-run           # print the range and API call count, call nothing
go-enphase sync --since 2025-01-01  # refetch from a date instead of resuming
go-enphase sync --inverters         # also snapshot per-inverter output from the local Envoy

# Reports from the store, no network needed (month, week, compare, history, daily)
go-enphase report month 2026-01 --from-store
go-enphase store stats
go-enphase store vacuum
```

`sync` resumes after the last stored day and stops at yesterday (today is incomplete), so
re-running when up to date costs nothing; the cursor only moves in the same transaction that
writes the rows. Consumption is optional: systems without a meter keep production only, with
a warning. `--db PATH` overrides the database location (default `data.db` beside the config
file). `report daily --from-store` still fetches the live summary for today's line.
`interval` telemetry tables exist for upcoming features but are not populated yet.
## Alerts and watch

```bash
go-enphase alerts                    # open alarms and events with Enphase's recommended action
go-enphase alerts --history --days 3 # what started in the last 3 days (max 31)

# Poll every 15 minutes and notify once per problem (and again when it clears)
go-enphase watch --notify ntfy
go-enphase watch --once --notify slack,webhook   # single evaluation, for cron
go-enphase watch --rules open-alarm,stale-report --interval 1h --cooldown 12h
```

**`alerts` exit codes:** `0` nothing open (or `--history`), `2` at least one alarm or event
is open, `1` the command failed (bad flags, API or network error). Errors are printed to
stderr as `Error: ...`; exit code 2 prints nothing extra.

**Watch rules** (all on by default, choose with `--rules`):

| Rule | Fires when | Tuning |
|------|-----------|--------|
| `open-alarm` | an alarm is open (description and recommended action from the event catalog) | |
| `zero-production` | system reports 0 W inside the daylight window (local time) | `--daylight-start` (10), `--daylight-end` (15) |
| `envoy-unreachable` | the local Envoy (`--envoy-ip`) does not answer `/info` | |
| `stale-report` | the last report is older than the limit | `--stale-after` (1h) |
| `token-expiring` | the Envoy JWT expires within 14 days, or already has | |

Notification destinations come from the config file or environment (never flags, since the
URLs can embed secrets): `ENPHASE_NOTIFY_WEBHOOK_URL`, `ENPHASE_NOTIFY_NTFY_URL` (optional
`ENPHASE_NOTIFY_NTFY_TOKEN`), `ENPHASE_NOTIFY_SLACK_URL`. Deliveries are retried on 5xx and
429 but not on other 4xx; a failed delivery is retried on the next poll.

An unchanged alert is sent once and repeated only after `--cooldown` (default 6h); when the
condition clears a "Resolved" notification is sent. **Quota:** each poll makes 2 cloud calls
(open alarms, summary), so the 15 minute default is about 5,800 calls a month. On the free
plan (about 1,000 a month, confirm on the developer portal) use `--interval 1h` or more, or
disable `zero-production` and `stale-report`, which are the ones needing the summary call.


## Battery, grid and EV (read-only)

```bash
# Local Envoy (Ensemble gateways)
go-enphase envoy battery     # batteries, per-battery power and charge, aggregate state of charge
go-enphase envoy grid        # grid-tied or islanded, relay state, live flows, storage settings

# Cloud (IQ EV Charger); the charger defaults to the only one on the system
go-enphase get ev devices
go-enphase get ev sessions --start-date 2026-01-01 --end-date 2026-01-31 --limit 50
go-enphase get ev schedules --serial 202320010308
go-enphase get ev lifetime --start-date 2026-01-01
```

On a gateway with no battery system, or older firmware, the local commands say so
("not available on this gateway") instead of printing an HTTP error. `envoy grid` still prints
when the tariff (storage settings) is refused, which can need an installer-level token. These
commands never change anything; see [ensemble-writes.md](ensemble-writes.md) for why writes are
out of scope.


## Panel health

```bash
go-enphase sync --inverters                 # record a snapshot (run every few minutes from cron)
go-enphase envoy inverters health           # last 7 days, from the local store
go-enphase envoy inverters health --days 14 --threshold 0.85
go-enphase envoy inverters health --samples-file samples.json   # offline analysis
go-enphase envoy inverters health --layout layout.csv --svg roof.svg
```

Each inverter is divided by the median of all reporting inverters **at the same poll**, so
clouds, haze and dawn/dusk lower every panel together and flag nothing. Polls where the fleet
median is below 20 W, or fewer than 3 inverters reported, are ignored.

| Finding | Meaning (defaults) |
|---------|--------------------|
| `dead` | no report for 6 hours while the rest of the fleet was producing, or 0 W in every daylight poll of the latest day |
| `underperforming` | daily median below the threshold (0.8) on at least 3 of the last 7 days |
| `shade-pattern` | below the threshold in the same local hour on at least 3 days, and on 70% or more of the days that hour was observed |
| `intermittent` | variation (std dev / mean) of the ratio above 0.5 over at least 20 polls |

Rationale: healthy panels differ by 5-10% from orientation and soiling, so 0.8 is clearly
outside that; requiring several days avoids flagging one bad-weather day; 6 hours is longer
than any normal daytime communication gap. When `--days` is smaller than 3 the day minimums
shrink to match.

The Envoy only returns the latest reading per inverter, so continuous polling is needed:
without history the command has nothing to compare. `--samples-file` takes
`[{"ts":"2026-06-01T12:00:00Z","serial":"...","watts":240}, ...]`.

**Layout file.** The API does not expose where a panel sits on the roof, so write a CSV with
zero-based positions (header optional):

```csv
serial,row,col
121912345678,0,0
121912345679,0,1
121912345680,1,0
```

Duplicate serials, two panels in one cell, unknown serials and non-numeric or negative
positions are all rejected with line numbers. `--layout` prints a shaded grid
(`██` at least 95% of the fleet median, `▓▓` 80-95%, `▒▒` 50-80%, `░░` below 50%, `??` no
data); `--svg` writes the same grid as a standalone SVG with the percentage in each cell.


## Bill estimates

```bash
go-enphase report bill 2026-05 --tariff plan.json --system-cost 22000
go-enphase report bill --rate 0.18
go-enphase report compare-tariffs 2026-05 --tariff current.json --tariff proposed.json
```

Prices a month with and without solar under a tariff file (net metering, net billing, flat,
tiers, seasonal periods) and reports self-sufficiency and payback progress. See
[tariffs.md](tariffs.md) for the file format and assumptions.

## Expected output

```bash
go-enphase report performance --lat 40.71 --lon -74.01 --kw-peak 8.4
```

Compares production with weather-based expected output and flags underperforming days. See
[performance.md](performance.md) for site settings, the formula, privacy and caching.
