package mcp

import (
	"strings"
	"testing"
)

func TestMaskSerial(t *testing.T) {
	tests := map[string]string{"": "", "ab": "**", "abcd": "****", "abcde": "*bcde", "122334455667": "********5667"}
	for in, want := range tests {
		if got := MaskSerial(in); got != want {
			t.Errorf("MaskSerial(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactorApplyMasksSerialsInTextAndData(t *testing.T) {
	r := NewRedactor(false)
	data := map[string]any{
		"gateway": map[string]any{"serial_number": "SN12345678"},
		"devices": []map[string]any{{"serialNumber": "SN00001111", "Serial": "X"}},
		"count":   2,
	}
	text, out := r.Apply("gateway SN12345678 and SN00001111 online", data)
	if strings.Contains(text, "SN12345678") || strings.Contains(text, "SN00001111") || !strings.Contains(text, "******5678") || !strings.Contains(text, "******1111") {
		t.Errorf("text = %q", text)
	}
	m := out.(map[string]any)
	if m["gateway"].(map[string]any)["serial_number"] != "******5678" {
		t.Errorf("nested = %v", m["gateway"])
	}
	dev := m["devices"].([]any)[0].(map[string]any)
	if dev["serialNumber"] != "******1111" || dev["Serial"] != "*" {
		t.Errorf("devices = %v", dev)
	}
	if m["count"] != float64(2) {
		t.Errorf("non-secret data must survive: %v", m["count"])
	}
}

func TestRedactorExposeSerials(t *testing.T) {
	r := NewRedactor(true)
	text, out := r.Apply("SN12345678", map[string]any{"serial_number": "SN12345678"})
	if text != "SN12345678" || out.(map[string]any)["serial_number"] != "SN12345678" {
		t.Errorf("--expose-serials must leave serials alone: %q %v", text, out)
	}
}

func TestRedactorDropsSecretKeysAnywhere(t *testing.T) {
	r := NewRedactor(false)
	_, out := r.Apply("", map[string]any{
		"Access_Token": "a", "refresh_token": "b", "api_key": "c", "ENVOY_TOKEN": "d",
		"client_secret": "e", "password": "f", "Authorization": "g",
		"nested": []any{map[string]any{"token": "h"}},
		"keep":   "visible",
	})
	m := out.(map[string]any)
	for k, v := range m {
		if k == "keep" {
			if v != "visible" {
				t.Errorf("keep = %v", v)
			}
			continue
		}
		if k == "nested" {
			if v.([]any)[0].(map[string]any)["token"] != redacted {
				t.Errorf("nested token not redacted: %v", v)
			}
			continue
		}
		if v != redacted {
			t.Errorf("%s = %v, want redacted", k, v)
		}
	}
}

func TestRedactorScrubsLiteralSecretsFromText(t *testing.T) {
	r := NewRedactor(false, "key-123456", "tok-abcdef", "", "short")
	got := r.Text("GET /x?key=key-123456 Bearer tok-abcdef short")
	if strings.Contains(got, "key-123456") || strings.Contains(got, "tok-abcdef") {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(got, "short") {
		t.Errorf("values under %d chars are not treated as secrets: %q", minSecretLen, got)
	}
	// Apply also scrubs text.
	text, _ := r.Apply("leak key-123456", nil)
	if strings.Contains(text, "key-123456") {
		t.Errorf("Apply left secret: %q", text)
	}
}

func TestRedactorApplyHandlesUnmarshalableData(t *testing.T) {
	r := NewRedactor(false)
	text, out := r.Apply("t", make(chan int)) // cannot be redacted, so it is dropped (text kept)
	if text != "t" || out != nil {
		t.Errorf("text=%q out=%v", text, out)
	}
}
