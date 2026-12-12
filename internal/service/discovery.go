package service

import (
	"encoding/json"
	"fmt"
)

const ExpireSeconds = 30

type Publication struct {
	Topic   string
	Payload []byte
}

func BaseTopic(c Config) string { return c.TopicPrefix + "/" + c.DeviceID }

func retiredGameDiscoveryTopic(c Config) string {
	return fmt.Sprintf("%s/sensor/%s/game_app/config", c.DiscoveryPrefix, c.DeviceID)
}

func retiredWiFiDiscoveryTopic(c Config) string {
	return fmt.Sprintf("%s/sensor/%s/wifi_signal/config", c.DiscoveryPrefix, c.DeviceID)
}

func retiredUptimeDiscoveryTopic(c Config) string {
	return fmt.Sprintf("%s/sensor/%s/uptime/config", c.DiscoveryPrefix, c.DeviceID)
}

func Discovery(c Config, version string) []Publication {
	base := BaseTopic(c)
	device := map[string]any{
		"identifiers": []string{"gizlet_" + c.DeviceID}, "name": c.DeviceName,
		"manufacturer": "Gizlet", "model": "Gizlet OS handheld", "sw_version": version,
	}
	origin := map[string]any{"name": "Gizlet MQTT", "sw_version": version}
	online := map[string]any{"topic": base + "/availability", "payload_available": "online", "payload_not_available": "offline"}
	makeEntity := func(component, key, name, template, available string, extra map[string]any) Publication {
		payload := map[string]any{
			"name": name, "unique_id": c.DeviceID + "_" + key,
			"state_topic": base + "/state", "value_template": template,
			"device": device, "origin": origin, "expire_after": ExpireSeconds,
			"availability_mode": "all",
			"availability": []any{online, map[string]any{
				"topic":             base + "/state",
				"value_template":    fmt.Sprintf("{{ 'online' if (value_json.%s) and (0 <= as_timestamp(now()) - as_timestamp(value_json.observed_at, 0) < %d) else 'offline' }}", available, ExpireSeconds),
				"payload_available": "online", "payload_not_available": "offline",
			}},
		}
		for k, v := range extra {
			payload[k] = v
		}
		data, _ := json.Marshal(payload)
		return Publication{fmt.Sprintf("%s/%s/%s/%s/config", c.DiscoveryPrefix, component, c.DeviceID, key), data}
	}
	entities := []Publication{
		makeEntity("binary_sensor", "playing", "Playing", "{{ 'ON' if value_json.playing else 'OFF' }}",
			"observation_available and value_json.profile_available", map[string]any{"icon": "mdi:controller",
				"json_attributes_topic": base + "/state"}),
		makeEntity("sensor", "profile", "Profile", "{{ value_json.profile_name }}",
			"profile_available", map[string]any{"icon": "mdi:account",
				"json_attributes_topic":    base + "/state",
				"json_attributes_template": "{{ {'profile_id': value_json.profile_id} | tojson }}"}),
		makeEntity("sensor", "foreground_app", "当前App", "{{ value_json.app_name or 'Idle' }}",
			"observation_available", map[string]any{"icon": "mdi:application-outline",
				"json_attributes_topic":    base + "/state",
				"json_attributes_template": "{{ {'app_id': value_json.app_id, 'detection': value_json.detection} | tojson }}"}),
	}
	entities = append(entities,
		makeEntity("sensor", "boot_time", "Boot time", "{{ value_json.diagnostics.boot_time }}",
			"diagnostics.boot_time is not none", map[string]any{
				"device_class": "timestamp", "entity_category": "diagnostic"}),
		makeEntity("sensor", "battery", "Battery", "{{ value_json.battery.percent }}",
			"battery.percent is not none", map[string]any{
				"device_class": "battery", "unit_of_measurement": "%", "state_class": "measurement"}),
		makeEntity("sensor", "battery_state", "Battery state", "{{ value_json.battery.state }}",
			"battery.state is not none", map[string]any{
				"device_class": "enum", "options": []string{"charging", "discharging", "full", "plugged"},
				"icon": "mdi:battery-charging"}),
		makeEntity("binary_sensor", "external_power", "External power",
			"{{ 'ON' if value_json.battery.external_power else 'OFF' }}",
			"battery.external_power is not none", map[string]any{"device_class": "plug"}),
	)
	for _, sensor := range []struct {
		key, name, field, unit, class, stateClass string
	}{
		{"cpu_temperature", "CPU temperature", "cpu_temperature_c", "°C", "temperature", "measurement"},
		{"data_free", "Data free space", "data_free_bytes", "B", "data_size", "measurement"},
		{"os", "Operating system", "os_name", "", "", ""},
		{"kernel_version", "Kernel version", "kernel_version", "", "", ""},
		{"launcher_version", "Launcher version", "launcher_version", "", "", ""},
		{"service_version", "MQTT service version", "service_version", "", "", ""},
	} {
		extra := map[string]any{"entity_category": "diagnostic"}
		if sensor.unit != "" {
			extra["unit_of_measurement"] = sensor.unit
			extra["device_class"] = sensor.class
			extra["state_class"] = sensor.stateClass
		}
		entities = append(entities, makeEntity("sensor", sensor.key, sensor.name,
			"{{ value_json.diagnostics."+sensor.field+" }}",
			"diagnostics."+sensor.field+" is not none", extra))
	}
	// Buttons have no state_topic or expire_after. Use the heartbeat's timestamp
	// alongside the LWT so a sleeping device cannot be controlled from stale data.
	button := map[string]any{
		"name": "Sleep", "unique_id": c.DeviceID + "_sleep", "icon": "mdi:sleep",
		"device": device, "origin": origin, "command_topic": SleepTopic(c),
		"payload_press": "SLEEP", "qos": 1, "retain": false,
		"availability_mode": "all",
		"availability": []any{online, map[string]any{
			"topic":             base + "/state",
			"value_template":    fmt.Sprintf("{{ 'online' if 0 <= as_timestamp(now()) - as_timestamp(value_json.observed_at, 0) < %d else 'offline' }}", ExpireSeconds),
			"payload_available": "online", "payload_not_available": "offline",
		}},
	}
	data, _ := json.Marshal(button)
	return append(entities, Publication{
		fmt.Sprintf("%s/button/%s/sleep/config", c.DiscoveryPrefix, c.DeviceID), data,
	})
}
