package lib

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// Doctor check statuses.
const (
	CheckPass = "PASS"
	CheckWarn = "WARN"
	CheckFail = "FAIL"
)

const (
	nameEnvoyReach = "envoy reachability"
	fixEnvoyToken  = "run: go-enphase auth envoy-token --email <you> --password-stdin"

	jwtWarnWindow       = 30 * 24 * time.Hour
	refreshTokenWarnAge = 25 * 24 * time.Hour
	refreshTokenMaxAge  = 30 * 24 * time.Hour
	maxClockSkew        = 5 * time.Minute
)

// Check is one doctor result. Detail and Fix never contain secrets.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// DoctorInput is everything the checks need; fields are injectable for tests.
type DoctorInput struct {
	ConfigPath   string
	APIKey       string
	AccessToken  string
	RefreshToken string
	ClientID     string
	ClientSecret string
	EnvoyIP      string
	EnvoyToken   string
	EnvoySerial  string
	Now          time.Time
	// Envoy is used for reachability checks; may be nil when no IP is set.
	Envoy *Client
	// Quota reports API usage; nil skips the quota check.
	Quota *QuotaTracker
}

// HasFailure reports whether any check failed.
func HasFailure(checks []Check) bool {
	for _, c := range checks {
		if c.Status == CheckFail {
			return true
		}
	}
	return false
}

// RunDoctor runs every check and returns the results in a stable order.
func RunDoctor(ctx context.Context, in DoctorInput) []Check {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	checks := []Check{checkConfigPerms(in), checkCloudCredentials(in), checkRefreshToken(in)}
	if in.Quota != nil {
		checks = append(checks, checkQuota(in.Quota))
	}
	return append(checks, checkEnvoy(ctx, in)...)
}

func checkConfigPerms(in DoctorInput) Check {
	c := Check{Name: "config file permissions"}
	info, err := os.Stat(in.ConfigPath)
	switch {
	case err != nil:
		c.Status, c.Detail = CheckWarn, "no config file found"
		c.Fix = "create ~/.enphase/config with chmod 600, or pass credentials via flags or environment"
	case info.Mode().Perm()&0o077 != 0:
		c.Status, c.Detail = CheckWarn, fmt.Sprintf("mode %o is readable by other users", info.Mode().Perm())
		c.Fix = "chmod 600 " + in.ConfigPath
	default:
		c.Status, c.Detail = CheckPass, fmt.Sprintf("mode %o", info.Mode().Perm())
	}
	return c
}

func checkCloudCredentials(in DoctorInput) Check {
	c := Check{Name: "cloud credentials"}
	var missing []string
	for _, f := range []struct{ name, val string }{{"API key", in.APIKey}, {"access token", in.AccessToken}} {
		if f.val == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		c.Status, c.Detail = CheckWarn, "missing "+strings.Join(missing, ", ")
		c.Fix = "set ENPHASE_API_KEY and ENPHASE_ACCESS_TOKEN (see docs/configuration.md); skip if you only use the local Envoy"
		return c
	}
	c.Status, c.Detail = CheckPass, "API key and access token are set"
	return c
}

// checkRefreshToken estimates refresh-token age from the config file's mtime,
// which tokens saves update. Enphase refresh tokens last about a month.
// quotaWarnPercent matches the 80% warning the quota tracker itself uses.
const quotaWarnPercent = 80

func checkQuota(q *QuotaTracker) Check {
	c := Check{Name: "cloud API quota"}
	used := q.UsedThisMonth()
	c.Detail = fmt.Sprintf("%d of %d calls used this month (counted by this tool only)", used, q.Limit)
	switch {
	case q.Limit <= 0:
		c.Status, c.Detail = CheckPass, fmt.Sprintf("%d calls used this month (no limit configured)", used)
	case used >= q.Limit:
		c.Status = CheckFail
		c.Fix = "wait for the monthly reset, raise ENPHASE_MONTHLY_QUOTA if your plan allows more, or use the local Envoy"
	case used*100 >= q.Limit*quotaWarnPercent:
		c.Status = CheckWarn
		c.Fix = "use `now` (cached) or the local Envoy for frequent checks"
	default:
		c.Status = CheckPass
	}
	return c
}

func checkRefreshToken(in DoctorInput) Check {
	c := Check{Name: "cloud token refresh"}
	if in.RefreshToken == "" || in.ClientID == "" || in.ClientSecret == "" {
		c.Status, c.Detail = CheckWarn, "refresh token, client ID or client secret missing: access tokens (1 day) cannot auto-refresh"
		c.Fix = "set ENPHASE_REFRESH_TOKEN, ENPHASE_CLIENT_ID and ENPHASE_CLIENT_SECRET, or run: go-enphase auth login"
		return c
	}
	info, err := os.Stat(in.ConfigPath)
	if err != nil {
		c.Status, c.Detail = CheckPass, "refreshable (age unknown without a config file)"
		return c
	}
	age := in.Now.Sub(info.ModTime())
	switch {
	case age > refreshTokenMaxAge:
		c.Status, c.Detail = CheckFail, fmt.Sprintf("config last updated %d days ago; the refresh token has likely expired (about 30 days)", int(age.Hours()/24))
		c.Fix = "run: go-enphase auth login"
	case age > refreshTokenWarnAge:
		c.Status, c.Detail = CheckWarn, fmt.Sprintf("config last updated %d days ago; the refresh token expires after about 30 days", int(age.Hours()/24))
		c.Fix = "run any cloud command to refresh it, or: go-enphase auth login"
	default:
		c.Status, c.Detail = CheckPass, fmt.Sprintf("refreshable; tokens last saved %d days ago", int(age.Hours()/24))
	}
	return c
}

func checkEnvoy(ctx context.Context, in DoctorInput) []Check {
	if in.EnvoyIP == "" || in.Envoy == nil {
		return []Check{{Name: nameEnvoyReach, Status: CheckWarn, Detail: "no Envoy IP configured",
			Fix: "run: go-enphase envoy discover --save"}}
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info, err := in.Envoy.GetEnvoyInfoCtx(rctx)
	if err != nil {
		return []Check{{Name: nameEnvoyReach, Status: CheckFail, Detail: fmt.Sprintf("cannot read /info from %s: %v", in.EnvoyIP, err),
			Fix: "check the IP, that the Envoy is powered and on this network, or run: go-enphase envoy discover"}}
	}
	checks := []Check{
		{Name: nameEnvoyReach, Status: CheckPass, Detail: fmt.Sprintf("serial %s, firmware %s", info.Serial, info.Software)},
		checkSerial(in, info),
		checkClockSkew(in, info),
		checkEnvoyJWT(in),
	}
	return checks
}

func checkSerial(in DoctorInput, info *EnvoyInfo) Check {
	c := Check{Name: "envoy serial"}
	switch {
	case in.EnvoySerial == "":
		c.Status, c.Detail = CheckWarn, "no serial configured (needed for token generation)"
		c.Fix = "set ENPHASE_ENVOY_SERIAL=" + info.Serial
	case in.EnvoySerial != info.Serial:
		c.Status, c.Detail = CheckFail, "configured serial does not match the Envoy at this address"
		c.Fix = "set ENPHASE_ENVOY_SERIAL=" + info.Serial + " or fix ENPHASE_ENVOY_IP"
	default:
		c.Status, c.Detail = CheckPass, "matches"
	}
	return c
}

func checkClockSkew(in DoctorInput, info *EnvoyInfo) Check {
	c := Check{Name: "envoy clock"}
	if info.Time == 0 {
		c.Status, c.Detail = CheckWarn, "Envoy did not report its time"
		return c
	}
	skew := in.Now.Sub(time.Unix(info.Time, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > maxClockSkew {
		c.Status, c.Detail = CheckWarn, fmt.Sprintf("clock differs from this machine by %s", skew.Round(time.Second))
		c.Fix = "token expiry checks and timestamps may be off; check NTP on this machine and the Envoy"
		return c
	}
	c.Status, c.Detail = CheckPass, fmt.Sprintf("within %s", skew.Round(time.Second))
	return c
}

func checkEnvoyJWT(in DoctorInput) Check {
	c := Check{Name: "envoy token"}
	if in.EnvoyToken == "" {
		c.Status, c.Detail = CheckWarn, "no Envoy token configured; most local endpoints will return 401"
		c.Fix = fixEnvoyToken
		return c
	}
	claims, err := ParseJWTClaims(in.EnvoyToken)
	if err != nil {
		c.Status, c.Detail = CheckFail, "token is not a valid JWT"
		c.Fix = fixEnvoyToken
		return c
	}
	role := claims.Role
	if role == "" {
		role = "unknown"
	}
	switch {
	case claims.Expiry.IsZero():
		c.Status, c.Detail = CheckWarn, fmt.Sprintf("role %s; token has no expiry", role)
	case claims.Expired(in.Now):
		c.Status, c.Detail = CheckFail, fmt.Sprintf("role %s; expired %s", role, claims.Expiry.Format("2006-01-02"))
		c.Fix = fixEnvoyToken
	case claims.Expiry.Sub(in.Now) < jwtWarnWindow:
		c.Status, c.Detail = CheckWarn, fmt.Sprintf("role %s; expires %s (%d days)", role, claims.Expiry.Format("2006-01-02"), int(claims.Expiry.Sub(in.Now).Hours()/24))
		c.Fix = "renew soon: " + strings.TrimPrefix(fixEnvoyToken, "run: ")
	default:
		c.Status, c.Detail = CheckPass, fmt.Sprintf("role %s; expires %s", role, claims.Expiry.Format("2006-01-02"))
	}
	return c
}

// FormatChecks renders doctor results, one block per check.
func FormatChecks(checks []Check) string {
	var b strings.Builder
	b.WriteString("=== Doctor ===\n\n")
	for _, c := range checks {
		fmt.Fprintf(&b, "  [%s] %s: %s\n", c.Status, c.Name, c.Detail)
		if c.Fix != "" {
			fmt.Fprintf(&b, "         fix: %s\n", c.Fix)
		}
	}
	return b.String()
}
