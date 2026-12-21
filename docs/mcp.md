# MCP server

`go-enphase mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io) server on
stdin/stdout so an assistant can answer questions such as "why was Tuesday low?" or "what did I
save this month?" from your real data. Every tool is **read-only**.

## Register it

Claude Code:

```bash
claude mcp add enphase -- go-enphase mcp
```

Claude Desktop (`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "enphase": {
      "command": "/usr/local/bin/go-enphase",
      "args": ["mcp"]
    }
  }
}
```

Credentials come from `~/.enphase/config`, environment variables or flags, the same as every
other command (see [configuration.md](configuration.md)). Use an absolute path to the binary in
Claude Desktop, which does not inherit your shell `PATH`. Pass `--rate 0.14` (or set
`ENPHASE_RATE_PER_KWH`) for dollar estimates.

Cloud tools are served when cloud credentials are configured, and `envoy_*` tools only when an
Envoy IP is configured, so the assistant never sees a tool that cannot work.

## Tools

All cloud tools accept an optional `system_id`; without one, the configured default is used, or
the first system on the account.

| Tool | Arguments | Returns |
|------|-----------|---------|
| `list_systems` | | Systems on the account |
| `get_summary` | `system_id` | Status, current power, energy today, lifetime energy |
| `get_devices` | `system_id` | Micro-inverters, meters, gateways, batteries |
| `energy_lifetime` | `system_id`, `start_date`, `end_date` (YYYY-MM-DD) | Daily production in Wh |
| `consumption_lifetime` | `system_id`, `start_date`, `end_date` | Daily consumption in Wh |
| `report_today` | `system_id` | Today's snapshot with consumption and value |
| `report_week` | `system_id`, `days` (1-31, default 7) | Complete days with totals and averages |
| `report_month` | `system_id`, `month` (YYYY-MM, default current) | Total, average, best and worst day |
| `alerts` | `system_id` | Open alarms and events with the recommended action for each |
| `report_compare` | `month_a`, `month_b` (both required), `system_id` | Two months side by side |
| `envoy_status` | | Live production and consumption from the local Envoy |
| `envoy_inverters` | | Per-inverter production |
| `envoy_meters` | | Meter configuration and latest readings |

Each result has a human-readable `text` content block (the same tables the CLI prints) and a
`structuredContent` JSON object. A failed call returns `isError: true` with the message rather
than a protocol error, so the assistant can read it and adjust.

Open alarms and events are not a tool yet; they land with `go-enphase alerts`.

## Safety

- **No secrets in results.** API keys, tokens and the client secret are scrubbed from every
  result and error message, any JSON key containing `token`, `secret`, `api_key`, `password` or
  `authorization` is replaced with `[redacted]`, and the config file path is never returned.
- **Serial numbers are masked** to their last four characters (`********1234`) in both the text
  and the structured data. Pass `--expose-serials` to disable that.
- **Stdout is the protocol channel.** Only JSON-RPC frames are written to it; logs and the
  startup banner go to stderr, and anything else in the process that prints to stdout is
  redirected to stderr while the server runs.
- Tools that would change anything (none today) must sit behind an explicit `--allow-writes`
  flag and say so in their description.
- Cloud tools spend your API quota: a report can make two calls. Free plans are limited, so
  avoid asking for long histories repeatedly.

## Protocol notes

Newline-delimited JSON-RPC 2.0 over stdio; implements `initialize`, `ping`, `tools/list` and
`tools/call` (protocol revision 2025-06-18). Requests are handled one at a time, and a request
line is limited to 1 MiB.
