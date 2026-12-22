package mockenvoy

import (
	"strings"
	"testing"
)

func TestScrubJSON(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"serial string key", `{"serialNumber":"482212345678"}`, `{"serialNumber":"SN000001"}`},
		{"serial snake case", `{"serial_number":"abc"}`, `{"serial_number":"SN000001"}`},
		{"ensemble serial_num", `{"serial_num":"122200012345"}`, `{"serial_num":"SN000001"}`},
		{"numeric serial", `{"serialNumber":482212345678}`, `{"serialNumber":"SN000001"}`},
		{"same serial stable", `[{"sn":"A"},{"sn":"B"},{"sn":"A"}]`, `[{"sn":"SN000001"},{"sn":"SN000002"},{"sn":"SN000001"}]`},
		{"token redacted", `{"access_token":"eyJhbGciOi.payload.sig"}`, `{"access_token":"REDACTED"}`},
		{"password redacted", `{"password":"hunter2"}`, `{"password":"REDACTED"}`},
		{"mac zeroed", `{"macAddress":"aa:bb:cc:dd:ee:ff"}`, `{"macAddress":"00:00:00:00:00:00"}`},
		{"ip zeroed", `{"ip":"192.168.1.20"}`, `{"ip":"0.0.0.0"}`},
		{"ip_address key", `{"ip_address":"192.168.1.20","gateway":"192.168.1.1"}`, `{"gateway":"0.0.0.0","ip_address":"0.0.0.0"}`},
		{"empty containers", `{"a":[],"b":{}}`, `{"a":[],"b":{}}`},
		{"bool and null untouched", `{"ok":true,"x":null}`, `{"ok":true,"x":null}`},
		{"embedded ip in text", `{"note":"gateway at 10.0.0.5 ok"}`, `{"note":"gateway at 0.0.0.0 ok"}`},
		{"embedded serial in text", `{"note":"unit 482212345678 failed"}`, `{"note":"unit SN000001 failed"}`},
		{"embedded jwt in text", `{"note":"Bearer eyJhbGci.eyJzdWIi.abc"}`, `{"note":"Bearer REDACTED"}`},
		{"numbers untouched", `{"wNow":720.5,"count":3}`, `{"count":3,"wNow":720.5}`},
		{"nested", `{"a":{"b":[{"serial":"X"}]}}`, `{"a":{"b":[{"serial":"SN000001"}]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewScrubber().ScrubJSON([]byte(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestScrubJSONInvalid(t *testing.T) {
	if _, err := NewScrubber().ScrubJSON([]byte(`{nope`)); err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestScrubXML(t *testing.T) {
	in := `<envoy_info><device><sn>482212345678</sn><mac>aa:bb:cc:dd:ee:ff</mac><ip>192.168.1.9</ip><token>secret</token><software>D8.2.4225</software></device></envoy_info>`
	got := string(NewScrubber().ScrubXML([]byte(in)))
	for _, leak := range []string{"482212345678", "aa:bb:cc", "192.168.1.9", "secret"} {
		if strings.Contains(got, leak) {
			t.Errorf("output leaks %q: %s", leak, got)
		}
	}
	for _, keep := range []string{"<sn>SN000001</sn>", "<software>D8.2.4225</software>", "<ip>0.0.0.0</ip>"} {
		if !strings.Contains(got, keep) {
			t.Errorf("output missing %q: %s", keep, got)
		}
	}
}

func TestSharedScrubberKeepsSerialsConsistentAcrossDocuments(t *testing.T) {
	s := NewScrubber()
	a, _ := s.ScrubJSON([]byte(`{"serialNumber":"AAA"}`))
	b := s.ScrubXML([]byte(`<sn>AAA</sn>`))
	if string(a) != `{"serialNumber":"SN000001"}` || string(b) != `<sn>SN000001</sn>` {
		t.Errorf("serial mapping not shared: %s / %s", a, b)
	}
}

// TestCommittedFixturesAreScrubbed guards against real identifiers in fixtures.
func TestCommittedFixturesAreScrubbed(t *testing.T) {
	for _, fw := range []Firmware{Metered, NonMetered, NoMeters} {
		for path, file := range Endpoints() {
			body, err := fixtures.ReadFile("testdata/" + string(fw) + "/" + file)
			if err != nil {
				continue // not every firmware has every file
			}
			s := string(body)
			if serialValue.MatchString(s) || macValue.MatchString(s) || jwtValue.MatchString(s) {
				t.Errorf("%s/%s (%s) looks like it contains a real serial, MAC or token", fw, file, path)
			}
		}
	}
}
