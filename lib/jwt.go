package lib

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// JWTClaims holds the Envoy JWT claims worth displaying.
type JWTClaims struct {
	// Role is the enphaseUser claim, e.g. "owner" or "installer".
	Role string
	// Expiry is the exp claim; zero when the token has none.
	Expiry time.Time
	// Serial is the aud claim, which Entrez sets to the gateway serial.
	Serial string
}

// Expired reports whether the token has an expiry that is not after now.
func (c JWTClaims) Expired(now time.Time) bool {
	return !c.Expiry.IsZero() && !c.Expiry.After(now)
}

// ParseJWTClaims decodes the claims of a JWT WITHOUT verifying its signature.
// The result is for display and expiry warnings only and must never be used
// to make a trust decision. The token is never logged or included in errors.
func ParseJWTClaims(token string) (JWTClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return JWTClaims{}, fmt.Errorf("invalid JWT format")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return JWTClaims{}, fmt.Errorf("failed to decode JWT payload: %w", err)
	}
	var raw struct {
		Exp  int64  `json:"exp"`
		Role string `json:"enphaseUser"`
		Aud  string `json:"aud"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		return JWTClaims{}, fmt.Errorf("failed to parse JWT claims: %w", err)
	}
	claims := JWTClaims{Role: raw.Role, Serial: raw.Aud}
	if raw.Exp != 0 {
		claims.Expiry = time.Unix(raw.Exp, 0)
	}
	return claims, nil
}

// parseJWTExpiry extracts the exp claim; it errors when the token has none.
func parseJWTExpiry(token string) (time.Time, error) {
	claims, err := ParseJWTClaims(token)
	if err != nil {
		return time.Time{}, err
	}
	if claims.Expiry.IsZero() {
		return time.Time{}, fmt.Errorf("JWT has no exp claim")
	}
	return claims.Expiry, nil
}
