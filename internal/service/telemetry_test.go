package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultProfileName(t *testing.T) {
	p := fixture(t)
	for _, tc := range []struct{ ini, want string }{
		{"name = \ncreated = 0\n", "Default"},
		{"name = Alice\n", "Alice"},
		{"created = 0\n", "Default"},
	} {
		put(t, filepath.Join(p.ProfileDir, "profile.ini"), tc.ini)
		state := Observe(p, DefaultConfig(), "", time.Now())
		if state.ProfileName != tc.want || state.ProfileID != "0123456789abcdef" {
			t.Fatalf("wanted %q with unchanged ID: %+v", tc.want, state)
		}
	}
	if err := os.Remove(filepath.Join(p.ProfileDir, "profile.ini")); err != nil {
		t.Fatal(err)
	}
	if s := Observe(p, DefaultConfig(), "", time.Now()); s.ProfileName != s.ProfileID {
		t.Fatal("unreadable metadata must not invent a default name")
	}
	put(t, filepath.Join(p.ProfileDir, "profile.ini"), "name = \n")
	c := DefaultConfig()
	c.ProfileNames = map[string]string{"0123456789abcdef": "Child"}
	if s := Observe(p, c, "", time.Now()); s.ProfileName != "Child" {
		t.Fatalf("override lost: %+v", s)
	}
}

func TestBatteryTelemetry(t *testing.T) {
	for _, tc := range []struct {
		name, capacity, status, current, online, state string
		powered                                        bool
	}{
		{"discharging", "86", "Discharging", "-420000", "0", "discharging", false},
		{"charging", "40", "Charging", "350000", "1", "charging", true},
		{"RK817 inflow", "70", "Not charging", "350000", "0", "charging", true},
		{"full", "100", "Full", "0", "0", "full", true},
		{"plugged", "80", "Not charging", "0", "1", "plugged", true},
		{"external supply wins", "80", "Discharging", "0", "1", "plugged", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture(t)
			for field, value := range map[string]string{
				"type": "Battery", "capacity": tc.capacity, "status": tc.status, "current_now": tc.current,
			} {
				put(t, filepath.Join(p.PowerSupplyDir, "battery", field), value)
			}
			put(t, filepath.Join(p.PowerSupplyDir, "usb", "type"), "USB")
			put(t, filepath.Join(p.PowerSupplyDir, "usb", "online"), tc.online)
			// A connected controller sorts first but must not become the device battery.
			put(t, filepath.Join(p.PowerSupplyDir, "a-controller", "type"), "Battery")
			put(t, filepath.Join(p.PowerSupplyDir, "a-controller", "scope"), "Device")
			put(t, filepath.Join(p.PowerSupplyDir, "a-controller", "capacity"), "12")
			s := Observe(p, DefaultConfig(), "", time.Now())
			b := s.Battery
			if b.Percent == nil || b.State == nil || *b.State != tc.state ||
				b.ExternalPower == nil || *b.ExternalPower != tc.powered {
				t.Fatalf("unexpected battery: %+v", b)
			}
			if !s.ObservationAvailable {
				t.Fatal("battery affected foreground observation")
			}
		})
	}
}

func TestUnavailableTelemetry(t *testing.T) {
	p := fixture(t)
	s := Observe(p, DefaultConfig(), "", time.Now())
	if s.Battery.Percent != nil || s.Battery.State != nil || s.Battery.ExternalPower != nil ||
		s.Diagnostics.UptimeSeconds != nil || s.Diagnostics.CPUTemperature != nil {
		t.Fatalf("missing data must be unknown: %+v", s)
	}
	put(t, filepath.Join(p.PowerSupplyDir, "battery", "type"), "Battery")
	put(t, filepath.Join(p.PowerSupplyDir, "battery", "capacity"), "101")
	put(t, filepath.Join(p.PowerSupplyDir, "battery", "status"), "Unknown")
	put(t, filepath.Join(p.ProcDir, "uptime"), "NaN 10")
	put(t, filepath.Join(p.ThermalDir, "thermal_zone0", "type"), "soc-thermal")
	put(t, filepath.Join(p.ThermalDir, "thermal_zone0", "temp"), "Inf")
	s = Observe(p, DefaultConfig(), "", time.Now())
	if s.Battery.Percent != nil || s.Battery.State != nil || s.Diagnostics.UptimeSeconds != nil ||
		s.Diagnostics.CPUTemperature != nil {
		t.Fatalf("invalid measurements accepted: %+v", s)
	}
	data, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(data), `"percent":null`) || !s.ObservationAvailable {
		t.Fatalf("invalid data broke JSON or app observation: %s, %v", data, err)
	}
}

func TestDeviceDiagnostics(t *testing.T) {
	p := fixture(t)
	put(t, filepath.Join(p.ProcDir, "uptime"), "1234.5 2000.0\n")
	for zone, kind := range map[string]string{"thermal_zone0": "soc-thermal", "thermal_zone1": "cpu-thermal", "thermal_zone2": "gpu-thermal"} {
		put(t, filepath.Join(p.ThermalDir, zone, "type"), kind)
		temp := "48181"
		if kind == "cpu-thermal" {
			temp = "51000"
		} else if kind == "gpu-thermal" {
			temp = "80000"
		}
		put(t, filepath.Join(p.ThermalDir, zone, "temp"), temp)
	}
	put(t, p.OSRelease, "VERSION_ID=\"13\"\nPRETTY_NAME=\"Example OS\"\n")
	put(t, p.KernelRelease, "7.1.2-gizlet\n")
	put(t, p.LauncherRelease, "0.5.2\n")
	s := Observe(p, DefaultConfig(), "", time.Now())
	d := s.Diagnostics
	if d.UptimeSeconds == nil || *d.UptimeSeconds != 1234.5 ||
		d.CPUTemperature == nil || *d.CPUTemperature != 51 ||
		d.OSName == nil || *d.OSName != "Example OS" ||
		d.KernelVersion == nil || *d.KernelVersion != "7.1.2-gizlet" ||
		d.LauncherVersion == nil || *d.LauncherVersion != "0.5.2" ||
		d.DataFreeBytes == nil || d.DataTotalBytes == nil || *d.DataFreeBytes > *d.DataTotalBytes {
		t.Fatalf("unexpected diagnostics: %+v", d)
	}
	// Device metrics continue even when foreground observation becomes unavailable.
	if err := os.RemoveAll(p.CgroupDir); err != nil {
		t.Fatal(err)
	}
	s = Observe(p, DefaultConfig(), "", time.Now())
	if s.ObservationAvailable || s.Diagnostics.UptimeSeconds == nil || s.Diagnostics.CPUTemperature == nil {
		t.Fatalf("device telemetry coupled to app observation: %+v", s)
	}
}
