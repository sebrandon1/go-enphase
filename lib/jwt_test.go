package lib

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func makeJWT(payload string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(payload)) + ".sig"
}

func TestParseJWTClaims(t *testing.T) {
	exp := time.Unix(1811721600, 0)
	tests := []struct {
		name    string
		token   string
		want    JWTClaims
		wantErr bool
	}{
		{"owner", makeJWT(`{"exp":1811721600,"enphaseUser":"owner","aud":"SN000000"}`), JWTClaims{Role: "owner", Expiry: exp, Serial: "SN000000"}, false},
		{"installer", makeJWT(`{"exp":1811721600,"enphaseUser":"installer"}`), JWTClaims{Role: "installer", Expiry: exp}, false},
		{"missing exp", makeJWT(`{"enphaseUser":"owner"}`), JWTClaims{Role: "owner"}, false},
		{"not three parts", "abc.def", JWTClaims{}, true},
		{"bad base64", "a.!!!.c", JWTClaims{}, true},
		{"bad json", makeJWT(`{`), JWTClaims{}, true},
		{"empty", "", JWTClaims{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseJWTClaims(tt.token)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && (got.Role != tt.want.Role || got.Serial != tt.want.Serial || !got.Expiry.Equal(tt.want.Expiry)) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if err != nil && tt.token != "" && strings.Contains(err.Error(), tt.token) {
				t.Error("error must not echo the token")
			}
		})
	}
}

func TestJWTClaimsExpired(t *testing.T) {
	now := time.Unix(1000, 0)
	tests := []struct {
		name string
		exp  time.Time
		want bool
	}{
		{"past", time.Unix(999, 0), true},
		{"exactly now", time.Unix(1000, 0), true},
		{"future", time.Unix(1001, 0), false},
		{"no expiry never expires", time.Time{}, false},
	}
	for _, tt := range tests {
		if got := (JWTClaims{Expiry: tt.exp}).Expired(now); got != tt.want {
			t.Errorf("%s: Expired = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestParseJWTExpiryRejectsMissingExp(t *testing.T) {
	if _, err := parseJWTExpiry(makeJWT(`{"enphaseUser":"owner"}`)); err == nil {
		t.Error("expected error for a token without exp")
	}
}
