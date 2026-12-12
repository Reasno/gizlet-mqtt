package service

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDiscoveryAvailabilityAndStableIdentity(t *testing.T) {
	c := DefaultConfig()
	pub := Discovery(c, "0.1.0")
	if len(pub) != 14 {
		t.Fatal(len(pub))
	}
	ids := map[string]bool{}
	for _, p := range pub {
		var v map[string]any
		if err := json.Unmarshal(p.Payload, &v); err != nil {
			t.Fatal(err)
		}
		id := v["unique_id"].(string)
		if ids[id] {
			t.Fatal("duplicate identity")
		}
		ids[id] = true
		if strings.Contains(p.Topic, "/button/") {
			if v["command_topic"] != SleepTopic(c) || v["payload_press"] != "SLEEP" || v["retain"] != false {
				t.Fatal("invalid sleep button command")
			}
			if _, ok := v["expire_after"]; ok {
				t.Fatal("button does not support expire_after")
			}
			if _, ok := v["state_topic"]; ok {
				t.Fatal("button must not have a state topic")
			}
		} else if v["expire_after"] != float64(30) {
			t.Fatal("missing state expiry")
		}
		if v["availability_mode"] != "all" {
			t.Fatal("missing offline availability")
		}
		availability := v["availability"].([]any)
		tmpl := availability[1].(map[string]any)["value_template"].(string)
		if !strings.Contains(tmpl, "observed_at") {
			t.Fatal("retained stale state accepted after HA restart")
		}
		if strings.Contains(p.Topic, "0123456789abcdef") {
			t.Fatal("discovery identity must be per device, not profile")
		}
		if p.Topic == retiredGameDiscoveryTopic(c) || p.Topic == retiredWiFiDiscoveryTopic(c) ||
			p.Topic == retiredUptimeDiscoveryTopic(c) {
			t.Fatal("removed sensors must not be advertised")
		}
		if id == c.DeviceID+"_foreground_app" &&
			(v["name"] != "当前App" ||
				!strings.Contains(v["value_template"].(string), "value_json.app_name") ||
				!strings.Contains(v["json_attributes_template"].(string), "value_json.app_id") ||
				!strings.Contains(tmpl, "observation_available")) {
			t.Fatal("foreground sensor is not bound to app telemetry")
		}
		if id == c.DeviceID+"_battery" &&
			(v["device_class"] != "battery" || v["unit_of_measurement"] != "%" ||
				!strings.Contains(tmpl, "battery.percent is not none")) {
			t.Fatal("battery must distinguish unknown from zero charge")
		}
		if id == c.DeviceID+"_external_power" &&
			(v["device_class"] != "plug" || !strings.Contains(tmpl, "external_power is not none")) {
			t.Fatal("external power must distinguish unknown from unplugged")
		}
		if strings.Contains(tmpl, "diagnostics.") &&
			(v["entity_category"] != "diagnostic" || strings.Contains(tmpl, "observation_available") ||
				!strings.Contains(tmpl, "is not none")) {
			t.Fatal("diagnostic availability must depend on its own measurement")
		}
		if id == c.DeviceID+"_boot_time" {
			if v["device_class"] != "timestamp" || !strings.Contains(v["value_template"].(string), "diagnostics.boot_time") {
				t.Fatal("boot time must be a timestamp sensor")
			}
			if _, exists := v["unit_of_measurement"]; exists {
				t.Fatal("timestamp must not carry a duration unit")
			}
			if _, exists := v["state_class"]; exists {
				t.Fatal("timestamp must not carry a numeric state class")
			}
		}
	}
	if !ids[c.DeviceID+"_foreground_app"] {
		t.Fatal("missing foreground app sensor")
	}
	for _, key := range []string{"battery", "battery_state", "external_power", "boot_time",
		"cpu_temperature", "data_free", "os", "kernel_version", "launcher_version", "service_version"} {
		if !ids[c.DeviceID+"_"+key] {
			t.Fatalf("missing telemetry entity: %s", key)
		}
	}
}
