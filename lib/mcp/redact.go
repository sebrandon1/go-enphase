package mcp

import (
	"encoding/json"
	"strings"
)

// minSecretLen avoids scrubbing short strings that would mangle ordinary text.
const minSecretLen = 6

const redacted = "[redacted]"

// secretKeys are JSON keys whose values are never returned.
var secretKeys = []string{"token", "api_key", "apikey", "secret", "password", "authorization"}

// Redactor strips secrets and masks serial numbers in tool output.
type Redactor struct {
	// ExposeSerials returns serial numbers unmasked.
	ExposeSerials bool
	secrets       []string
}

// NewRedactor returns a Redactor that also scrubs the given literal secrets
// (API key, tokens, client secret) wherever they appear in text.
func NewRedactor(exposeSerials bool, secrets ...string) *Redactor {
	r := &Redactor{ExposeSerials: exposeSerials}
	for _, s := range secrets {
		if len(s) >= minSecretLen {
			r.secrets = append(r.secrets, s)
		}
	}
	return r
}

// MaskSerial keeps only the last four characters of a serial number.
func MaskSerial(s string) string {
	if len(s) <= 4 {
		return strings.Repeat("*", len(s))
	}
	return strings.Repeat("*", len(s)-4) + s[len(s)-4:]
}

// Text scrubs literal secrets from free text such as an error message.
func (r *Redactor) Text(s string) string {
	for _, secret := range r.secrets {
		s = strings.ReplaceAll(s, secret, redacted)
	}
	return s
}

// Apply redacts a tool result: it normalizes data through JSON, drops values of
// secret-looking keys, masks serials, then applies the same substitutions to the
// text so the two views agree.
func (r *Redactor) Apply(text string, data any) (string, any) {
	masked := map[string]string{} // original serial -> masked
	if data != nil {
		// Anything that cannot round-trip through JSON cannot be redacted, so it is dropped
		// rather than returned unchecked (and would fail to encode anyway).
		var generic any
		if b, err := json.Marshal(data); err == nil && json.Unmarshal(b, &generic) == nil {
			data = r.walk(generic, masked)
		} else {
			data = nil
		}
	}
	for orig, m := range masked {
		text = strings.ReplaceAll(text, orig, m)
	}
	return r.Text(text), data
}

func (r *Redactor) walk(v any, masked map[string]string) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			lk := strings.ToLower(k)
			switch {
			case isSecretKey(lk):
				x[k] = redacted
			case strings.Contains(lk, "serial"):
				if s, ok := val.(string); ok && s != "" && !r.ExposeSerials {
					m := MaskSerial(s)
					masked[s] = m
					x[k] = m
				} else {
					x[k] = r.walk(val, masked)
				}
			default:
				x[k] = r.walk(val, masked)
			}
		}
		return x
	case []any:
		for i := range x {
			x[i] = r.walk(x[i], masked)
		}
		return x
	}
	return v
}

func isSecretKey(lowerKey string) bool {
	for _, s := range secretKeys {
		if strings.Contains(lowerKey, s) {
			return true
		}
	}
	return false
}
