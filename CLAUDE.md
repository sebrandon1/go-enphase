# CLAUDE.md

## Project Overview

go-enphase is a Go CLI tool and library for interacting with the Enphase cloud API (v4) and local Envoy gateway. It provides commands for querying solar system data, managing authentication (OAuth2 token refresh with automatic token persistence, Envoy JWT), generating reports (daily summaries, day-over-day comparisons, month stats, month-over-month comparisons, week summaries, history export), and SSE real-time meter streaming from the local Envoy.

## Go Version

Go 1.27 (specified in `go.mod`, toolchain go1.27.5)

## Dependencies

- `github.com/spf13/cobra` - CLI framework

## Build, Test, and Lint

```bash
make build    # Build binary (outputs ./go-enphase), embeds version via ldflags
make install  # Install to $GOPATH/bin or $HOME/go/bin
make test     # Run tests with verbose output
make lint     # Run golangci-lint
make vet      # Run go vet
make clean    # Remove built binary
```

Always run `make lint` before committing and fix any issues.

Run a specific test:
```bash
go test -v ./lib -run TestRefreshAccessToken
go test -v ./cmd -run TestRootCommand
```

## Project Structure

```
main.go              # Entry point, calls cmd.Execute()
cmd/                 # CLI commands (cobra)
  root.go            # Root command, flag definitions, client constructors, config loading
  constants.go       # Command name constants
  auth.go            # auth subcommand (status, refresh, envoy-token)
  system.go          # get systems/system/summary/devices subcommands
  production.go      # get production/energy-lifetime/consumption/battery subcommands
  envoy.go           # envoy status/sensors/inverters/meters/meter-readings/stream subcommands
  report.go          # report today/summary/daily/week/month/compare/history subcommands
  helpers.go         # Shared CLI helpers (JSON output, unit conversion)
  helpers_test.go    # Tests for helpers
  root_test.go       # Tests for root command
lib/                 # Library (API client, types, business logic)
  client.go          # HTTP client (cloud + envoy), request helpers, functional options
  auth.go            # OAuth2 token refresh, auth code exchange, Envoy JWT
  system.go          # Cloud API: list systems, get system, get summary, list devices
  production.go      # Cloud API: production meter readings, energy lifetime, consumption
  battery.go         # Cloud API: battery status
  envoy.go           # Local Envoy: production, sensor readings, inverters, meters
  config.go          # Config file loading/saving (~/.enphase/config), atomic writes
  format.go          # Human-readable table/summary formatters for all data types
  tariff.go          # Tariff file schema and bill engine (flat/net billing/net metering, tiers, periods)

  forecast.go        # Expected-output providers (Open-Meteo, forecast.solar), site model, disk cache
  performance.go     # Production vs expected ratios, flags, summary
  report.go          # Report formatting and statistics (daily, week, month, compare, history)
  retry.go           # HTTP retry transport with exponential backoff for GET requests
  stream.go          # SSE real-time meter streaming from local Envoy with auto-reconnect
  structs.go         # API response types and data structures
  store/             # Local SQLite store (modernc.org/sqlite) and cloud sync
  notify/            # Webhook / ntfy / Slack notifiers (retry on 5xx, not 4xx)
  mcp/               # MCP server (stdio JSON-RPC), read-only tools, secret/serial redaction
  mockenvoy/         # Fixture-driven fake Envoy (TLS, SSE) and fixture scrubber
  mockcloud/         # Fixture-driven fake cloud API v4
  export/            # Export hub: collector, Prometheus/Influx/OTLP/PVOutput sinks
  render.go          # csv/md/html report renderers (SVG chart)
  summaries.go       # SREC and annual production summaries
  *_test.go          # Unit tests for each module
docs/                # Detailed documentation
  cli-reference.md   # All CLI commands with examples
  configuration.md   # Config file, env vars, CLI flags, cloud and Envoy setup
  library-usage.md   # Go library examples, context-aware calls, SSE streaming
  api-coverage.md    # Endpoint-to-method mapping for cloud, Envoy, and auth APIs
  mcp.md             # MCP server: registration, tools, redaction

  tui.md             # Terminal dashboard (examples/tui)
  ha-exporter.md     # Prometheus + Home Assistant MQTT exporter
  export.md          # `enphase export`, report formats, SREC/tax/CO2, Grafana, Docker, systemd
examples/
  tui/               # Separate module: bubbletea live dashboard (go run . --demo)
  ha-exporter/       # Standalone Prometheus + Home Assistant MQTT exporter
```

## CLI Command Tree

```
enphase
  get
    systems              # List all systems
    system               # Get details for a specific system
    summary              # Get system summary
    devices              # List devices in a system
    production           # Get production meter readings
    energy-lifetime      # Get lifetime energy production history
    consumption          # Get lifetime consumption history
    battery              # Get battery status
    ev                   # devices | sessions | schedules | lifetime (IQ EV Charger)
  auth
    status               # Show token status (no secrets displayed)
    refresh              # Refresh access token (--save to persist)
    envoy-token          # Get Envoy JWT via Enlighten login
    login                # Browser OAuth login with loopback callback; saves tokens
  envoy
    status               # Get local Envoy production and consumption
    sensors              # Get local Envoy sensor readings
    inverters            # Get per-inverter production data
      health             # Flag dead/underperforming/shaded panels (--days, --threshold, --layout, --svg)
    meters               # Get meter configuration
    meter-readings       # Get latest meter readings
    battery              # Local battery inventory, power and state of charge
    grid                 # Grid-tied or islanded, relay state, live flows
    stream               # Stream live meter events (SSE, Ctrl+C to stop)
    discover             # Find Envoys on the LAN (mDNS + local /24 scan), --save to config
    probe                # Which endpoints this firmware supports
    record               # Capture scrubbed fixtures from a real Envoy (--out DIR)
  report
    today                # Today's production snapshot
    summary              # Day-over-day comparison + current month stats
    daily                # Daily report with trailing history table (--days N)
    week                 # Last N complete days with totals/averages (--days N)
    month [YYYY-MM]      # Aggregate stats for a calendar month
    compare [M1] [M2]    # Side-by-side month comparison
    bill [YYYY-MM]       # Bill estimate with/without solar (--tariff FILE or --rate, --system-cost)
    compare-tariffs [M]  # Price a month under several --tariff files

    performance          # Production vs expected output from weather (--lat/--lon/--kw-peak)
    history              # Export full production/consumption history to JSON
  now                    # Latest telemetry in one cloud call (cached 60s)
  sync                   # Backfill daily history into the local SQLite store
  store                  # stats | vacuum for the local store
  doctor                 # Diagnose config, tokens, Envoy reachability (exit 1 on FAIL)
  alerts                 # Open alarms/events + recommended action (exit 2 if any open)
  watch                  # Rule-based polling with de-duplicated notifications
  mcp                    # MCP server over stdio (Claude Desktop / Claude Code), read-only
  export                 # Live export to prometheus/influx/otlp/pvoutput sinks (--once for cron)
  mock                   # Serve a fake Envoy (--port, --firmware, --stream-interval)
  version                # Print version
```

Global flags: `--output json` (`-o json`), `--system-id`, `--api-key`, `--access-token`, `--refresh-token`, `--client-id`, `--client-secret`, `--envoy-ip`, `--envoy-token`, `--envoy-serial`, `--config`, `--rate` (on report commands), `--db`, `--from-store` (report daily/week/month/compare/history), `--dry-run`, `--no-cache`, `--ignore-quota`.

## Configuration

Credentials can be provided via CLI flags, environment variables, or a config file at `~/.enphase/config` (KEY=VALUE format). Precedence: CLI flags > config file > environment variables.

All environment variables / config keys:
- `ENPHASE_API_KEY` - Enphase Developer API key
- `ENPHASE_ACCESS_TOKEN` - OAuth2 access token
- `ENPHASE_REFRESH_TOKEN` - OAuth2 refresh token (for automatic token refresh)
- `ENPHASE_CLIENT_ID` - OAuth2 client ID
- `ENPHASE_CLIENT_SECRET` - OAuth2 client secret
- `ENPHASE_SYSTEM_ID` - Default system ID (auto-detected from first system if omitted)
- `ENPHASE_REDIRECT_URI` - OAuth2 redirect URI
- `ENPHASE_RATE_PER_KWH` - Electricity rate for dollar estimates in reports
- `ENPHASE_ENVOY_IP` - Local Envoy gateway IP address (config file also accepts `ENVOY_IP`)
- `ENPHASE_ENVOY_TOKEN` - Local Envoy JWT token (config file also accepts `ENVOY_TOKEN`)
- `ENPHASE_ENVOY_SERIAL` - Envoy serial number (config file also accepts `ENVOY_SERIAL`)
- `ENPHASE_SITE_LAT`, `ENPHASE_SITE_LON`, `ENPHASE_SITE_KW_PEAK`, `ENPHASE_SITE_TILT`, `ENPHASE_SITE_AZIMUTH`, `ENPHASE_SITE_LOSS` - Site description for `report performance`
- `ENPHASE_MONTHLY_QUOTA` - Monthly cloud call budget for the quota guard (env only, default 1000)
- `ENPHASE_NOTIFY_WEBHOOK_URL`, `ENPHASE_NOTIFY_NTFY_URL`, `ENPHASE_NOTIFY_NTFY_TOKEN`, `ENPHASE_NOTIFY_SLACK_URL` - `watch` notification destinations

Token auto-refresh: when a refresh token, client ID, and client secret are configured, the client automatically refreshes expired access tokens and persists them back to the config file.

## ha-exporter (examples/)

Standalone binary that polls Enphase APIs and exports metrics to Prometheus and Home Assistant via MQTT.

```bash
cd examples/ha-exporter
go build .
./ha-exporter --config config.json
```

See `examples/ha-exporter/README.md` for full configuration and MQTT details.

## CI

GitHub Actions workflows run on push/PR to main:
- **Lint** - golangci-lint with goconst, gocritic, gocyclo, misspell, unparam enabled
- **Test** - `go test -v -race -coverprofile` with Codecov upload
- **Build** - Compile binary and verify `--help` runs
- **macOS** - Separate macOS build/test workflow
- **Release** - Cross-compile linux/darwin (amd64/arm64) binaries on tag publish

## Linter Configuration

golangci-lint v2 config in `.golangci.yml`. Enabled linters: goconst, gocritic, gocyclo (min complexity 15), misspell (US locale), unparam. Formatters: gofmt, goimports. errcheck and goconst are excluded in test files.

## Git Conventions

- Do not add "Co-Authored-By" lines to commit messages.
- Run `make lint` before committing and fix any issues.
