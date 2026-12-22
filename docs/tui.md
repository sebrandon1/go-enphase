# Terminal dashboard (`examples/tui`)

A live terminal dashboard for a local Envoy: power flow with sparklines and a per-inverter
bar grid, driven by the Envoy `/stream/meter` SSE feed.

```
go-enphase live  ● LIVE  192.0.2.10  last event 2s ago

POWER FLOW
  Solar    5.50 kW generating →   ▁▁▂▂▂▃▃▄▄▄▅▅▅▆▆▇▇▇██▁▁▂▂▂▃▃▄▄▄▅▅▅▆▆▇▇▇██
  Grid    -2.50 kW exporting →    ██▇▇▇▆▆▅▅▅▄▄▄▃▃▂▂▂▁▁██▇▇▇▆▆▅▅▅▄▄▄▃▃▂▂▂▁▁
  Home     3.00 kW (solar + grid)

INVERTERS (16)  2.98 kW total  updated 32s ago
  000001 ████░░░░░░  120W  000002 █████░░░░░  157W  000003 ███████░░░  194W
  ...
```

## Run

```bash
cd examples/tui
go run . --demo                      # built-in fake Envoy, no hardware needed
go run . --envoy-ip 192.168.1.50     # real Envoy; token from --envoy-token,
                                     # ENPHASE_ENVOY_TOKEN or ~/.enphase/config
go run . --ascii                     # plain ASCII, no color (also NO_COLOR=1 or TERM=dumb)
```

Keys: `q` / `Ctrl+C` quit (the terminal is restored), `r` refresh, `i` toggle the inverter pane,
`?` help.

## Why a separate module

bubbletea and lipgloss pull in a sizeable dependency tree. Like `examples/ha-exporter`, the TUI
is its own Go module (with a `replace` to the root library), so the `go-enphase` binary and its
`go.mod` gain nothing: the root `go.mod` is unchanged, and the CLI binary is not rebuilt with
the UI code. Building `examples/tui` produces a separate ~12.7 MB binary (the CLI is ~14.8 MB).
CI builds, tests and vulnerability-scans the module.

## What it shows

- **Header:** connection state (`LIVE`, `reconnecting in Ns` taken from the library's backoff,
  `UNAUTHORIZED`), the Envoy address and the age of the last event. After 10 seconds with no
  events it shows `STALE: no events for Ns`.
- **Power flow:** one row per meter, named from `/ivp/meters` (`production` is Solar,
  `net-consumption` is Grid, `total-consumption` is Home). Grid is positive when importing and
  negative when exporting. When there is no consumption meter, Home is derived as solar plus the
  net grid reading. Each row has a sparkline of the last samples.
- **Inverters:** a bar grid sorted by serial number (last six characters), refreshed every 45s
  or on `r`. Bars are scaled to each inverter's rated maximum, or the fleet maximum when that is
  unknown. If they do not fit, a `+N more` line says so.
- **Errors:** a stream authorization failure explains that newer firmware may need a
  higher-privileged token for `/stream/meter`; long messages wrap instead of being cut off.

Colors are the Okabe-Ito palette, which stays distinguishable under common color blindness, and
direction is also spelled out in words so color is never the only signal. The layout is designed
for 80x24 and was checked at 120x40.

## Limits

- **No battery row.** The local meter stream carries no battery data, so none is shown.
- `StreamMeterEvent` is a flat struct. Real Envoys may nest per-phase data; the dashboard uses
  only the top-level `activePower`, which was verified against the mock but not against real
  hardware.
- Only the meters that emit events appear. Meter names arrive from a separate request, so a
  meter shows as `Meter <eid>` until that lookup returns.

## Testing

`Update` is a pure function of the model and a message, so tests drive it with synthetic
messages (no terminal): ring buffer, connection state machine, stale warning, key handling, a
slow consumer being dropped instead of blocking the stream, and an end-to-end run against the
mock Envoy (`lib/mockenvoy`). `View` is checked against golden files at 80x24 and 120x40
(`testdata/*.golden`; refresh with `go test -update`).
