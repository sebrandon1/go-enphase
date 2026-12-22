# Tariffs and bill estimates

`report bill` and `report compare-tariffs` price a month of usage under a tariff file instead of
the single `--rate`. The existing `--rate` flag on the other report commands is unchanged; on
`report bill` it acts as an implicit flat tariff with no export credit and no fixed charge.

```bash
go-enphase report bill 2026-05 --tariff plan.json --system-cost 22000
go-enphase report bill --rate 0.18                      # last complete month, flat rate
go-enphase report compare-tariffs 2026-05 --tariff current.json --tariff proposed.json
```

## File format

JSON only (no new dependency). Unknown fields are errors, so a typo such as `import_rte` is
reported instead of silently pricing energy at zero. Every validation problem is listed at once.

```json
{
  "name": "Example net billing",
  "timezone": "America/Chicago",
  "mode": "net_billing",
  "fixed_monthly": 12.50,
  "import_rate": 0.15,
  "export_rate": 0.04,
  "periods": [
    {"name": "summer peak", "months": [6, 7, 8, 9], "days": ["mon", "tue", "wed", "thu", "fri"],
     "start_hour": 16, "end_hour": 21, "import_rate": 0.40, "export_rate": 0.09}
  ]
}
```

| Field | Meaning |
|-------|---------|
| `mode` | `flat`: exports earn nothing. `net_billing`: exports are credited at the export rate. `net_metering`: exports offset imports at the retail rate within the month; any surplus earns `export_rate`. |
| `timezone` | IANA zone used for hours, days and month boundaries (default: the machine's zone). |
| `fixed_monthly` | Charged once for every calendar month that has data. |
| `import_rate`, `export_rate` | Used when no period or tier overrides them. |
| `periods[]` | First match wins, so list specific periods first. Optional `days` (`mon`..`sun`), `months` (1-12), `start_hour` (0-23, inclusive) and `end_hour` (1-24, exclusive; a start above the end wraps midnight, for example 22 to 6). A period may override only `import_rate`, only `export_rate`, or both. |
| `tiers[]` | Monthly import blocks: `{"up_to_kwh": 500, "import_rate": 0.12}`, the last tier with no limit. Cannot be combined with `periods`. |

## Assumptions

These are printed under every bill too, because tariff math is easy to get subtly wrong.

- **Daily data cannot price time-of-day periods.** A tariff whose periods depend on the hour or
  weekday is rejected with an "interval data required" error when only daily totals are
  available, which is all the cloud and `sync` provide today. Seasonal-only periods (just
  `months`) and tiers work on daily data. The engine itself prices hourly samples correctly
  (including daylight saving changes, which use local time), so interval data would unlock these
  tariffs without changing the format.
- **Net metering is settled monthly.** Many real programs settle annually or carry credits
  forward, so a surplus month can differ from your actual bill.
- **Tiers reset each calendar month** and apply to total import kWh (net import under net
  metering).
- **Fixed charges** are applied in full to a partial month.
- **Grid import and export** come from the cloud (`energy_import_lifetime` and
  `energy_export_lifetime`, which need a consumption meter). If they are unavailable, or with
  `--from-store` (the store does not hold them yet), they are estimated by netting each day's
  production against consumption. Daily netting understates both flows, so treat the result as a
  lower bound on both the cost and the savings, and the output says so.
- **Without solar** prices all consumption as imports under the same tariff.
- Currency is not converted or labeled; amounts are in whatever unit your rates use.

## Metrics

- Self-consumption: share of production used on site, `(production - export) / production`.
- Self-sufficiency (grid independence): share of consumption not imported, `(consumption - import) / consumption`.
- Solar offset: production divided by consumption; it can exceed 100%.
- Payback progress (with `--system-cost`): the savings of the priced period as a share of the system cost.
  It covers only the months you priced, not the system's whole life.
