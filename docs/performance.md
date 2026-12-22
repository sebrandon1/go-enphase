# Production vs expected output

`go-enphase report performance` compares each complete day's production with what the weather
should have produced, so "it was cloudy" can be told apart from "my system is degrading".

```bash
go-enphase report performance --lat 40.71 --lon -74.01 --kw-peak 8.4 --tilt 25 --azimuth 10
go-enphase report performance --days 30 --threshold 0.8 -o json
```

## Site settings

The Enphase API does not expose location, tilt or azimuth, so you supply them as flags or config
(`~/.enphase/config`) or environment variables. Precedence is flag, then config file, then environment.

| Flag | Config / env key | Meaning |
|------|------------------|---------|
| `--lat`, `--lon` | `ENPHASE_SITE_LAT`, `ENPHASE_SITE_LON` | Location |
| `--kw-peak` | `ENPHASE_SITE_KW_PEAK` | Installed capacity in kW (required) |
| `--tilt` | `ENPHASE_SITE_TILT` | Degrees from horizontal (default 30) |
| `--azimuth` | `ENPHASE_SITE_AZIMUTH` | 0 south, -90 east, 90 west (default 0) |
| `--loss` | `ENPHASE_SITE_LOSS` | System loss factor 0-1 (default 0.14, the PVWatts default) |

## How expected output is computed

Open-Meteo (default, no key) provides modeled hourly irradiance on the panel plane. Expected Wh for
a local day is the sum of the hourly W/m2 values times `kw_peak` times `(1 - loss)`: a 1 kWp array
at 1 kW/m2 yields 1 kW. Recent days (up to 90 days back) use the forecast endpoint's modeled past;
older days use the archive.

`--provider forecast-solar` uses forecast.solar's estimate API. It only forecasts today and later,
and its free tier is rate limited, so it cannot score past days; it is there for forecast-error
tracking and what-to-expect checks. Its response shape is taken from its documentation and has not
been checked against the live service.

## Reading the table

- **Ratio** is actual divided by expected. A steady ratio well under 100% is normal (the model is
  generic; shading and orientation errors are baked in). A ratio that falls over weeks is the signal.
- **low** marks days under `--threshold` (default 0.75).
- **low-forecast** marks days with under `--min-expected-wh` (default 2000 Wh) expected. Ratios on
  dim days are mostly noise, so they are shown but never scored or counted as low.
- Days with a zero expected value have no ratio (no divide by zero).
- Today is excluded because it is incomplete.

## Privacy

Only the latitude and longitude **rounded to 2 decimals** (about 1 km), the tilt, azimuth, and a
date range are sent to the provider. No serial numbers, system IDs, tokens or capacity-identifying
account data are sent (capacity is used locally; Open-Meteo never receives it). A test checks that
the request carries only these parameters.

## Offline and caching

If the provider is down or rate limiting, the report still prints actual production (the expected
and ratio columns are omitted, with the reason; `-o json` carries `provider_error`). Open-Meteo
results for completed days are cached in `forecast-cache.json` beside the config file (owner-only
permissions), keyed by provider, rounded site and date, so reruns make no request. Today and later
are never cached. `--no-cache` bypasses it.
