package service

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDiscoveryAvailabilityAndStableIdentity(t *testing.T) {
	c := DefaultConfig()
	pub := Discovery(c, "0.1.0")
	if len(pub) != 4 {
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
		if p.Topic == retiredGameDiscoveryTopic(c) {
			t.Fatal("separate game sensor must not be advertised")
		}
		if id == c.DeviceID+"_foreground_app" &&
			(v["name"] != "当前App" ||
				!strings.Contains(v["value_template"].(string), "value_json.app_name") ||
				!strings.Contains(v["json_attributes_template"].(string), "value_json.app_id") ||
				!strings.Contains(tmpl, "observation_available")) {
			t.Fatal("foreground sensor is not bound to app telemetry")
		}
	}
	if !ids[c.DeviceID+"_foreground_app"] {
		t.Fatal("missing foreground app sensor")
	}
}
