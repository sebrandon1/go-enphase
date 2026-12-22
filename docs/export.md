# Export hub and shareable reports

`enphase export` polls your system and writes each snapshot to one or more sinks.
Reports can also be rendered as CSV, Markdown or HTML.

## Live export

```bash
enphase export --sink prometheus                       # serve /metrics on 127.0.0.1:9090
enphase export --sink prometheus --sink influx         # several sinks at once
enphase export --sink influx --once                    # one snapshot, for cron
```

The local Envoy is polled every `--interval` (default 1m, minimum 10s). The cloud is
polled every `--cloud-interval` (default 30m, minimum 1m) because each cloud poll
counts against the monthly quota. Between cloud polls the last cloud values are reused.
If one source fails, its last good values are kept and a warning is printed. Sinks are
independent: one failing never blocks the others.

Sink credentials are read from the config file (`~/.enphase/config`) first, then from the
environment. They are never accepted as flags, so they stay out of shell history and `ps`.

| Sink | Settings | Notes |
|------|----------|-------|
| `prometheus` | `--listen` (default `127.0.0.1:9090`) | `/metrics` and `/healthz` (503 once data is older than 3 intervals) |
| `influx` | `ENPHASE_INFLUX_URL`, `_TOKEN`, `_ORG`, `_BUCKET` | InfluxDB 2.x line protocol, retried on 429/5xx |
| `otlp` | `ENPHASE_OTLP_URL`, optional `ENPHASE_OTLP_TOKEN` | OTLP/HTTP JSON gauges sent to `{url}/v1/metrics` |
| `pvoutput` | `ENPHASE_PVOUTPUT_API_KEY`, `ENPHASE_PVOUTPUT_SYSTEM_ID` | at most one upload per 5 minutes |

`--listen` defaults to loopback. Bind it to another address only on a network you trust:
the endpoint has no authentication.

### Metrics

Metrics for sources you do not have (consumption without a consumption meter, battery
without a battery) are omitted, never reported as zero.

| Prometheus | Meaning |
|------------|---------|
| `enphase_current_power_watts` | Production now |
| `enphase_energy_today_wh`, `enphase_energy_lifetime_wh` | Energy produced |
| `enphase_consumption_watts`, `enphase_net_power_watts` | Metered gateways only |
| `enphase_battery_charge_percent` | Systems with a battery |
| `enphase_production_value_usd` | Today's energy at `--rate` |
| `enphase_inverter_watts{serial}` | Per-inverter production (Envoy) |
| `enphase_last_collection_timestamp_seconds` | When the snapshot was taken |

`--output json` with `--once` prints the snapshot with `"schema_version": 1`.

## Dashboards and deployment

- `docs/grafana/enphase-dashboard.json`: import into Grafana with a Prometheus data source.
- `docs/deploy/Dockerfile`: a small image running `export --sink prometheus`.
- `docs/deploy/enphase-export.service`: a systemd unit.

## Report formats

```bash
enphase report week --days 14 --format csv  > week.csv
enphase report month 2026-05 --format md    > may.md
enphase report month 2026-05 --format html  > may.html   # inline SVG chart, no external assets
```

`--format` applies to `report week` and `report month` and cannot be combined with
`--output json`. HTML output escapes all values.

### SREC and annual summaries

```bash
enphase report srec --month 2026-05      # meter-style start/end readings and the month's total
enphase report tax --year 2025 --rate 0.14
```

Both are derived from the cloud's daily production totals (not read from the meter
register); if a program requires the revenue-grade meter display, use that reading.
`report tax` is a production summary, not tax advice.

### CO2 avoided

Reports include an estimated CO2 avoided, `production x factor`, with a default factor of
0.386 kg per kWh (an approximate US grid average). Grid emissions vary by region and year,
so set your own with `--co2-factor`, or `--co2-factor 0` to hide it.
