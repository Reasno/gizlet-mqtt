package service

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Missing measurements remain JSON null, independently of the app observer.
type Battery struct {
	Percent       *int    `json:"percent"`
	State         *string `json:"state"`
	ExternalPower *bool   `json:"external_power"`
}

type Diagnostics struct {
	BootTime        *string  `json:"boot_time"`
	CPUTemperature  *float64 `json:"cpu_temperature_c"`
	DataFreeBytes   *uint64  `json:"data_free_bytes"`
	DataTotalBytes  *uint64  `json:"data_total_bytes"`
	OSName          *string  `json:"os_name"`
	KernelVersion   *string  `json:"kernel_version"`
	LauncherVersion *string  `json:"launcher_version"`
	ServiceVersion  string   `json:"service_version"`
}

func readText(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	data, err := os.ReadFile(path)
	return strings.TrimSpace(string(data)), err == nil
}

func finiteNumber(text string) (float64, bool) {
	value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	return value, err == nil && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func observeBattery(root string) Battery {
	var result Battery
	dirs, err := os.ReadDir(root)
	if err != nil {
		return result
	}
	var battery string
	var external *bool
	for _, entry := range dirs {
		dir := filepath.Join(root, entry.Name())
		scope, _ := readText(filepath.Join(dir, "scope"))
		if scope == "Device" {
			continue // A gamepad's battery is not the handheld's battery.
		}
		kind, ok := readText(filepath.Join(dir, "type"))
		if !ok {
			continue
		}
		if kind == "Battery" {
			if battery == "" {
				battery = dir
			}
			continue
		}
		online, ok := readText(filepath.Join(dir, "online"))
		if ok && (online == "0" || online == "1") {
			if external == nil {
				external = new(bool)
			}
			*external = *external || online == "1"
		}
	}
	result.ExternalPower = external
	if battery == "" {
		return result
	}
	if text, ok := readText(filepath.Join(battery, "capacity")); ok {
		if percent, err := strconv.Atoi(text); err == nil && percent >= 0 && percent <= 100 {
			result.Percent = &percent
		}
	}
	status, _ := readText(filepath.Join(battery, "status"))
	var current *float64
	for _, field := range []string{"current_avg", "current_now"} {
		if text, ok := readText(filepath.Join(battery, field)); ok {
			if value, valid := finiteNumber(text); valid {
				current = &value
				break
			}
		}
	}
	state := ""
	switch status {
	case "Charging":
		state = "charging"
	case "Full":
		state = "full"
	case "Not charging":
		state = "plugged"
		if current != nil && *current > 0 {
			state = "charging" // RK817 can report Not charging while taking current.
		}
	case "Discharging":
		state = "discharging"
	}
	if external != nil && *external && state != "charging" && state != "full" {
		state = "plugged"
		if current != nil && *current > 0 {
			state = "charging"
		}
	}
	if state != "" {
		result.State = &state
		// Battery status can establish external power even without an online node.
		if state != "discharging" || result.ExternalPower == nil {
			powered := state != "discharging"
			result.ExternalPower = &powered
		}
	}
	return result
}

func observeDiagnostics(paths Paths) Diagnostics {
	var result Diagnostics
	if paths.ProcDir != "" {
		if text, ok := readText(filepath.Join(paths.ProcDir, "stat")); ok {
			for _, line := range strings.Split(text, "\n") {
				fields := strings.Fields(line)
				if len(fields) == 2 && fields[0] == "btime" {
					if seconds, err := strconv.ParseInt(fields[1], 10, 64); err == nil &&
						seconds > 0 && seconds <= 253402300799 {
						stamp := time.Unix(seconds, 0).UTC().Format(time.RFC3339)
						result.BootTime = &stamp
					}
					break
				}
			}
		}
	}
	dirs, _ := os.ReadDir(paths.ThermalDir)
	for _, entry := range dirs {
		if !strings.HasPrefix(entry.Name(), "thermal_zone") {
			continue
		}
		dir := filepath.Join(paths.ThermalDir, entry.Name())
		kind, _ := readText(filepath.Join(dir, "type"))
		kind = strings.ToLower(kind)
		if !strings.Contains(kind, "cpu") && !strings.Contains(kind, "soc") && kind != "x86_pkg_temp" {
			continue
		}
		text, ok := readText(filepath.Join(dir, "temp"))
		value, valid := finiteNumber(text)
		value /= 1000
		if ok && valid && value >= -40 && value <= 150 &&
			(result.CPUTemperature == nil || value > *result.CPUTemperature) {
			result.CPUTemperature = &value
		}
	}
	result.DataFreeBytes, result.DataTotalBytes = storageSpace(paths.DataDir)
	if text, ok := readText(paths.OSRelease); ok {
		for _, line := range strings.Split(text, "\n") {
			key, value, found := strings.Cut(line, "=")
			if found && key == "PRETTY_NAME" {
				value = strings.Trim(value, `"'`)
				if value != "" {
					result.OSName = &value
				}
			}
		}
	}
	for path, dest := range map[string]**string{
		paths.KernelRelease:   &result.KernelVersion,
		paths.LauncherRelease: &result.LauncherVersion,
	} {
		if text, ok := readText(path); ok && text != "" {
			*dest = &text
		}
	}
	return result
}
