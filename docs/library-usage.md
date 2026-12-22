# Library Usage

## Basic cloud access

```go
client, err := lib.NewClient("api-key", "access-token")
systems, err := client.ListSystems()
summary, err := client.GetSystemSummary("12345")
```

## Context-aware calls

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

summary, err := client.GetSystemSummaryCtx(ctx, "12345")
inverters, err := envoy.GetInverterReadingsCtx(ctx)
```

## Functional options

```go
client, err := lib.NewClientWithOptions("api-key", "access-token",
    lib.WithTimeout(15*time.Second),
    lib.WithInsecureSkipVerify(false),
)
```

## Local Envoy

```go
envoy, err := lib.NewEnvoyClient("192.168.1.100", jwtToken)

// Basic production
prod, err := envoy.GetEnvoyProduction()

// Per-inverter readings
inverters, err := envoy.GetInverterReadings()

// Revenue-grade meters
meters, err := envoy.GetMeterConfig()
readings, err := envoy.GetMeterReadings()
```

## SSE real-time streaming

```go
import "errors"

ctx, cancel := context.WithCancel(context.Background())
defer cancel()

envoy.StreamMeter(ctx, func(ev *lib.StreamMeterEvent, err error) {
    if err != nil {
        if errors.Is(err, lib.ErrStreamUnauthorized) {
            log.Fatal("envoy token expired or invalid")
        }
        log.Printf("stream error: %v", err)
        return
    }
    fmt.Printf("EID %d: %.1f W at %d\n", ev.EID, ev.ActPower, ev.Timestamp)
})
```

`StreamMeter` reconnects automatically with exponential backoff (1 s → 60 s). The backoff
resets to 1 s after any connection that delivers at least one event. On HTTP 401 or 403 the
handler receives `lib.ErrStreamUnauthorized` and the loop stops; no further reconnects are
attempted.

## Envoy JWT caching

```go
// EnsureEnvoyToken fetches or reuses a cached JWT, refreshing 5 min before expiry.
err := client.EnsureEnvoyToken(ctx, "user@example.com", "password", "SERIAL123")
```

## Quota, cache and dry run

```go
q := lib.NewQuotaTracker("/path/quota.json", 1000) // counts calls across runs
client, _ := lib.NewClientWithOptions(key, token,
    lib.WithQuotaTracker(q),                                  // ErrQuotaExceeded at 100%
    lib.WithCache("/path/cache", lib.DefaultTelemetryCacheTTL), // latest_telemetry only
)
var rle *lib.RateLimitError // HTTP 409; errors.As to read Period and RetryAfter
```

`lib.WithDryRun(&lib.DryRun{})` records endpoints and sends nothing.

## Local store

```go
st, _ := store.Open("/home/me/.enphase/data.db") // lib/store; 0600 file, 0700 dir
defer st.Close()
res, _ := store.Sync(ctx, client, st, "1234567", store.SyncOptions{}) // only missing days
prod, _ := st.EnergyLifetime(ctx, 1234567, "2026-01-01", "2026-01-31") // cloud-shaped, feeds BuildDailyRows
```
## Discovery, probing and tokens

```go
envoys, _ := lib.Discover(ctx, 3*time.Second)   // mDNS, then the local /24
info, _ := client.GetEnvoyInfoCtx(ctx)           // serial, firmware, metered (no token needed)
report, _ := client.Probe(ctx)                   // per-endpoint ok/401/404/timeout
claims, _ := lib.ParseJWTClaims(envoyToken)      // role + expiry; signature NOT verified
checks := lib.RunDoctor(ctx, lib.DoctorInput{...})
```

`lib.AuthorizeURL`, `lib.NewOAuthState` and `lib.NewCallbackServer` implement the loopback
OAuth flow used by `auth login`.

## Testing without hardware

`lib/mockenvoy` and `lib/mockcloud` are fixture-driven fakes. They do not import `lib`, so
`lib`'s own tests can use them.

```go
srv := mockenvoy.NewServer(mockenvoy.WithFirmware(mockenvoy.NonMetered))
defer srv.Close()
client := &lib.Client{EnvoyIP: srv.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: srv.HTTPClient()}
production, err := client.GetEnvoyProduction()

cloud := mockcloud.NewServer()
defer cloud.Close()
lib.CloudBaseURL = cloud.URL // restore it afterwards; the mock knows system mockcloud.SystemID
```

`Client.GetEnvoyRaw(path)` returns an undecoded body (including XML from `/info`) and powers
`envoy record`. `mockenvoy.NewScrubber()` scrubs JSON and XML with stable `SN000001`-style
serial placeholders.

### Reconnect notifications

When a stream connection ends, the `StreamMeter` handler receives a `*lib.ReconnectError`
carrying the backoff `Delay` and the underlying error (use `errors.As`). `lib.ErrStreamUnauthorized`
is delivered once and stops the loop. See `examples/tui` for a consumer.

## Battery, grid and EV

```go
inv, err := envoy.GetEnsembleInventoryCtx(ctx)
if errors.Is(err, lib.ErrUnsupportedFirmware) {
    // no battery system, or firmware without this endpoint
}
sec, _ := envoy.GetEnsembleSecCtrlCtx(ctx)       // aggregate state of charge
relay, _ := envoy.GetEnsembleRelayCtx(ctx)
live, _ := envoy.GetLiveDataStatusCtx(ctx)
grid := lib.DeriveGridStatus(relay, live)        // grid-tied or islanded

chargers, _ := cloud.ListEVChargersCtx(ctx, "1234567")
sessions, _ := cloud.GetEVSessionsCtx(ctx, "1234567", chargers[0].SerialNumber,
    lib.EVSessionOptions{StartDate: "2026-01-01", Limit: 50})
```
