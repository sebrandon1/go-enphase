package main

import (
	"encoding/json"
	"testing"
)

func TestDiscoveryPayload(t *testing.T) {
	want := map[string]struct{ deviceClass, stateClass, unit string }{
		"current_power_w":     {"power", "measurement", "W"},
		"energy_today_wh":     {"energy", "total_increasing", "Wh"},
		"energy_lifetime_wh":  {"energy", "total_increasing", "Wh"},
		"net_power_w":         {"power", "measurement", "W"},
		"battery_soc_percent": {"battery", "measurement", "%"},
	}
	if len(haSensors) != len(want) {
		t.Fatalf("expected %d sensors, got %d", len(want), len(haSensors))
	}
	for _, s := range haSensors {
		exp, ok := want[s.field]
		if !ok {
			t.Errorf("unexpected sensor %q", s.field)
			continue
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(discoveryPayload("homeassistant", "SN1", s)), &got); err != nil {
			t.Errorf("%s: invalid JSON: %v", s.field, err)
			continue
		}
		if got["device_class"] != exp.deviceClass {
			t.Errorf("%s: device_class = %v, want %s", s.field, got["device_class"], exp.deviceClass)
		}
		if got["state_class"] != exp.stateClass {
			t.Errorf("%s: state_class = %v, want %s", s.field, got["state_class"], exp.stateClass)
		}
		if got["unit_of_measurement"] != exp.unit {
			t.Errorf("%s: unit = %v, want %s", s.field, got["unit_of_measurement"], exp.unit)
		}
	}
}

func TestDiscoveryPayloadStableIdentifiers(t *testing.T) {
	var got map[string]any
	s := haSensors[0]
	if err := json.Unmarshal([]byte(discoveryPayload("homeassistant", "SN1", s)), &got); err != nil {
		t.Fatal(err)
	}
	if got["unique_id"] != "enphase_solar_SN1_current_power_w" {
		t.Errorf("unique_id changed: %v", got["unique_id"])
	}
	if got["state_topic"] != "homeassistant/sensor/solar_SN1/state" {
		t.Errorf("state_topic changed: %v", got["state_topic"])
	}
	if got["value_template"] != "{{ value_json.current_power_w }}" {
		t.Errorf("value_template changed: %v", got["value_template"])
	}
}
