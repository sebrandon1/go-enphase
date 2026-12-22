package mockenvoy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const redacted = "REDACTED"

var (
	// serialValue matches a bare Envoy/inverter serial: 12 digits.
	serialValue = regexp.MustCompile(`\b\d{12}\b`)
	macValue    = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(:[0-9a-f]{2}){5}\b`)
	ipv4Value   = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`)
	jwtValue    = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`)
	// xmlSecret matches XML elements that carry identifying values.
	xmlSecret = regexp.MustCompile(`(?i)<(sn|serial|mac|ip|token)>[^<]*</`)
)

// Scrubber replaces identifying values with stable placeholders so recorded
// fixtures are safe to commit. The same serial always maps to the same
// placeholder within one Scrubber, preserving cross-endpoint references.
type Scrubber struct {
	serials map[string]string
}

// NewScrubber returns an empty Scrubber.
func NewScrubber() *Scrubber { return &Scrubber{serials: map[string]string{}} }

func (s *Scrubber) serial(v string) string {
	if p, ok := s.serials[v]; ok {
		return p
	}
	p := fmt.Sprintf("SN%06d", len(s.serials)+1)
	s.serials[v] = p
	return p
}

// isSerialKey reports whether a JSON key holds a serial number.
func isSerialKey(k string) bool {
	k = strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(k))
	return k == "serialnumber" || k == "serial" || k == "sn" || k == "serialnum"
}

// isSecretKey reports whether a JSON key holds a token or credential.
func isSecretKey(k string) bool {
	k = strings.ToLower(k)
	for _, frag := range []string{"token", "password", "secret", "session"} {
		if strings.Contains(k, frag) {
			return true
		}
	}
	return false
}

func isMACKey(k string) bool { return strings.Contains(strings.ToLower(k), "mac") }

func isIPKey(k string) bool {
	switch strings.ToLower(strings.ReplaceAll(k, "_", "")) {
	case "ip", "ipaddress", "ipv4", "gateway", "dns":
		return true
	}
	return false
}

// ScrubJSON scrubs a JSON document. Serial numbers become SN000001..., tokens
// and credentials are redacted, MAC addresses are zeroed and IPs set to 0.0.0.0.
func (s *Scrubber) ScrubJSON(in []byte) ([]byte, error) {
	var doc any
	if err := json.Unmarshal(in, &doc); err != nil {
		return nil, fmt.Errorf("scrub: invalid JSON: %w", err)
	}
	out, err := json.Marshal(s.walk("", doc))
	if err != nil {
		return nil, fmt.Errorf("scrub: %w", err)
	}
	return out, nil
}

func (s *Scrubber) walk(key string, v any) any {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys) // deterministic placeholder numbering
		for _, k := range keys {
			t[k] = s.walk(k, t[k])
		}
		return t
	case []any:
		for i, child := range t {
			t[i] = s.walk(key, child)
		}
		return t
	case string:
		return s.scrubString(key, t)
	case float64:
		if isSerialKey(key) {
			return s.serial(fmt.Sprintf("%.0f", t))
		}
		return t
	default:
		return v
	}
}

func (s *Scrubber) scrubString(key, v string) string {
	switch {
	case isSecretKey(key):
		return redacted
	case isSerialKey(key):
		return s.serial(v)
	case isMACKey(key):
		return "00:00:00:00:00:00"
	case isIPKey(key):
		return "0.0.0.0"
	}
	return s.scrubFree(v)
}

// scrubFree replaces identifiers embedded in free-form text.
func (s *Scrubber) scrubFree(v string) string {
	v = jwtValue.ReplaceAllString(v, redacted)
	v = macValue.ReplaceAllString(v, "00:00:00:00:00:00")
	v = ipv4Value.ReplaceAllString(v, "0.0.0.0")
	return serialValue.ReplaceAllStringFunc(v, s.serial)
}

// ScrubXML scrubs an XML document such as /info using the same rules.
func (s *Scrubber) ScrubXML(in []byte) []byte {
	out := xmlSecret.ReplaceAllStringFunc(string(in), func(m string) string {
		name := m[1:strings.Index(m, ">")]
		closing := "</"
		switch strings.ToLower(name) {
		case "sn", "serial":
			inner := m[strings.Index(m, ">")+1 : len(m)-len(closing)]
			return "<" + name + ">" + s.serial(inner) + closing
		case "mac":
			return "<" + name + ">00:00:00:00:00:00" + closing
		case "ip":
			return "<" + name + ">0.0.0.0" + closing
		}
		return "<" + name + ">" + redacted + closing
	})
	return []byte(s.scrubFree(out))
}
