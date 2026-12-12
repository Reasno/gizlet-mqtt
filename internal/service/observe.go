package service

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Paths struct {
	ProfileID       string
	ProfileDir      string
	AppsDir         string
	CgroupDir       string
	ProcDir         string
	Background      string
	PowerSupplyDir  string
	ThermalDir      string
	OSRelease       string
	KernelRelease   string
	LauncherRelease string
	DataDir         string
}

func SystemPaths() Paths {
	return Paths{
		ProfileID: "/run/gizlet/profile.id", ProfileDir: "/run/gizlet/profile",
		AppsDir: "/data/device/packages/apps", CgroupDir: "/sys/fs/cgroup/system.slice",
		ProcDir: "/proc", Background: "/run/gizlet/system-ui/background",
		PowerSupplyDir: "/sys/class/power_supply", ThermalDir: "/sys/class/thermal",
		OSRelease:     "/etc/os-release",
		KernelRelease: "/proc/sys/kernel/osrelease", LauncherRelease: "/run/gizlet-launcher-release",
		DataDir: "/data",
	}
}

type State struct {
	ProfileID            string      `json:"profile_id"`
	ProfileName          string      `json:"profile_name"`
	ProfileAvailable     bool        `json:"profile_available"`
	Playing              bool        `json:"playing"`
	AppID                string      `json:"app_id"`
	AppName              string      `json:"app_name"`
	ObservationAvailable bool        `json:"observation_available"`
	Detection            string      `json:"detection"`
	ObservedAt           string      `json:"observed_at"`
	Battery              Battery     `json:"battery"`
	Diagnostics          Diagnostics `json:"diagnostics"`
}

type manifest struct {
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Names map[string]string `json:"names"`
	Kind  string            `json:"kind"`
}

func (m manifest) nameFor(lang string) string {
	if lang != "" {
		var bestKey, bestName string
		for key, value := range m.Names {
			name := strings.TrimSpace(value)
			if name == "" || !strings.EqualFold(key, lang) {
				continue
			}
			if key == lang {
				return name
			}
			if bestKey == "" || key < bestKey {
				bestKey, bestName = key, name
			}
		}
		if bestName != "" {
			return bestName
		}
	}
	if name := strings.TrimSpace(m.Name); name != "" {
		return name
	}
	return m.ID
}

type candidate struct {
	id      string
	name    string
	started uint64
}

func Observe(paths Paths, config Config, lang string, now time.Time) State {
	s := State{Detection: "scope_estimate", ObservedAt: now.UTC().Format(time.RFC3339)}
	s.Battery = observeBattery(paths.PowerSupplyDir)
	s.Diagnostics = observeDiagnostics(paths)
	if data, err := os.ReadFile(paths.ProfileID); err == nil {
		id := strings.TrimSpace(string(data))
		if profileID.MatchString(id) {
			s.ProfileID, s.ProfileAvailable = id, true
			s.ProfileName = id
			if data, err := os.ReadFile(filepath.Join(paths.ProfileDir, "profile.ini")); err == nil {
				s.ProfileName = "Default"
				for _, line := range strings.Split(string(data), "\n") {
					key, value, ok := strings.Cut(line, "=")
					if ok && strings.TrimSpace(key) == "name" {
						s.ProfileName = strings.TrimSpace(value)
						if s.ProfileName == "" {
							s.ProfileName = "Default"
						}
					}
				}
			}
			if name := config.ProfileNames[id]; name != "" {
				s.ProfileName = name
			}
		}
	}
	dirs, err := os.ReadDir(paths.CgroupDir)
	if err != nil {
		s.Detection = "unavailable"
		return s
	}
	var background string
	if data, err := os.ReadFile(paths.Background); err == nil {
		if words := strings.Fields(string(data)); len(words) == 2 && appID.MatchString(words[0]) {
			// Ignore a stale marker once the recorded process has gone.
			if _, err := os.Stat(filepath.Join(paths.ProcDir, words[1])); err == nil {
				background = words[0]
			}
		}
	} else if !os.IsNotExist(err) {
		// A hidden background marker makes foreground inference unsafe.
		s.Detection = "unavailable"
		return s
	}
	var apps []candidate
	s.ObservationAvailable = true
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		id := scopeID(dir.Name())
		if id == "" {
			continue
		}
		started, active, err := scopeStart(filepath.Join(paths.CgroupDir, dir.Name()), paths.ProcDir)
		if err != nil {
			s.ObservationAvailable = false
			continue
		}
		if !active || id == background {
			continue
		}
		var m manifest
		data, err := os.ReadFile(filepath.Join(paths.AppsDir, id, "manifest.json"))
		if err != nil || json.Unmarshal(data, &m) != nil || m.ID != id || (m.Kind != "" && m.Kind != "app") {
			// A live unknown package could be in front of a known game.
			s.ObservationAvailable = false
			continue
		}
		apps = append(apps, candidate{id, m.nameFor(lang), started})
	}
	if !s.ObservationAvailable {
		s.Detection = "unavailable"
		return s
	}
	sort.Slice(apps, func(i, j int) bool {
		if apps[i].started != apps[j].started {
			return apps[i].started > apps[j].started
		}
		return apps[i].id < apps[j].id
	})
	// An innermost run normally starts last. Equal start ticks are ambiguous.
	if len(apps) > 1 && apps[0].started == apps[1].started {
		s.ObservationAvailable, s.Detection = false, "ambiguous"
		return s
	}
	if len(apps) > 0 {
		front := apps[0]
		s.Playing, s.AppID, s.AppName = true, front.id, front.name
	}
	return s
}

func scopeID(unit string) string {
	if !strings.HasPrefix(unit, "gizlet-app-") || !strings.HasSuffix(unit, ".scope") {
		return ""
	}
	id := strings.TrimSuffix(strings.TrimPrefix(unit, "gizlet-app-"), ".scope")
	// systemd escapes some unit-name bytes as \xHH.
	for strings.Contains(id, `\x`) {
		i := strings.Index(id, `\x`)
		if i+4 > len(id) {
			return ""
		}
		b, err := strconv.ParseUint(id[i+2:i+4], 16, 8)
		if err != nil {
			return ""
		}
		id = id[:i] + string(byte(b)) + id[i+4:]
	}
	if !appID.MatchString(id) || len(id) > 128 {
		return ""
	}
	return id
}

func scopeStart(root, proc string) (uint64, bool, error) {
	var first uint64
	var active bool
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil // A scope can disappear while it is scanned.
			}
			return err
		}
		if entry.IsDir() || entry.Name() != "cgroup.procs" {
			return nil
		}
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, pid := range strings.Fields(string(data)) {
			if _, err := strconv.ParseUint(pid, 10, 32); err != nil {
				return fmt.Errorf("invalid cgroup PID")
			}
			stat, err := os.ReadFile(filepath.Join(proc, pid, "stat"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			start, err := processStart(string(stat))
			if err != nil {
				return err
			}
			if !active || start < first {
				first = start
			}
			active = true
		}
		return nil
	})
	return first, active, err
}

func processStart(stat string) (uint64, error) {
	// comm can contain spaces and closing parentheses. Field 22 follows its final ')'.
	i := strings.LastIndex(stat, ")")
	if i < 0 {
		return 0, fmt.Errorf("invalid process stat")
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) < 20 {
		return 0, fmt.Errorf("short process stat")
	}
	return strconv.ParseUint(fields[19], 10, 64)
}
