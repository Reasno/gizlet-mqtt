package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) Paths {
	t.Helper()
	root := t.TempDir()
	p := Paths{ProfileID: filepath.Join(root, "profile.id"), ProfileDir: filepath.Join(root, "profile"),
		AppsDir: filepath.Join(root, "apps"), CgroupDir: filepath.Join(root, "cgroups"), ProcDir: filepath.Join(root, "proc"),
		Background: filepath.Join(root, "background"), PowerSupplyDir: filepath.Join(root, "power"),
		ThermalDir: filepath.Join(root, "thermal"),
		OSRelease:  filepath.Join(root, "os-release"), KernelRelease: filepath.Join(root, "kernel"),
		LauncherRelease: filepath.Join(root, "launcher"), DataDir: root}
	put(t, p.ProfileID, "0123456789abcdef\n")
	put(t, filepath.Join(p.ProfileDir, "profile.ini"), "name = 孩子\ncreated = 0\n")
	if err := os.MkdirAll(p.CgroupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func addApp(t *testing.T, p Paths, id, category string, pid int, start uint64) {
	t.Helper()
	put(t, filepath.Join(p.AppsDir, id, "manifest.json"),
		fmt.Sprintf(`{"id":%q,"kind":"app","name":%q,"category":%q}`, id, id, category))
	put(t, filepath.Join(p.CgroupDir, "gizlet-app-"+id+".scope", "cgroup.procs"), fmt.Sprint(pid))
	fields := append([]string{"S"}, strings.Fields(strings.Repeat("0 ", 18))...)
	fields = append(fields, fmt.Sprint(start))
	put(t, filepath.Join(p.ProcDir, fmt.Sprint(pid), "stat"), fmt.Sprintf("%d (a game) %s", pid, strings.Join(fields, " ")))
}

func TestObserveForegroundTransitions(t *testing.T) {
	p := fixture(t)
	c := DefaultConfig()
	s := Observe(p, c, "", time.Now())
	if !s.ObservationAvailable || !s.ProfileAvailable || s.Playing || s.ProfileName != "孩子" || s.AppID != "" {
		t.Fatalf("idle: %+v", s)
	}
	addApp(t, p, "io.gizlet.emulation-center", "app", 101, 10)
	addApp(t, p, "io.gizlet.retroarch", "game", 102, 20)
	s = Observe(p, c, "", time.Now())
	if !s.Playing || s.AppID != "io.gizlet.retroarch" || s.AppName != "io.gizlet.retroarch" {
		t.Fatalf("inner game: %+v", s)
	}
	// The game has exited but the launcher app is still present.
	if err := os.RemoveAll(filepath.Join(p.ProcDir, "102")); err != nil {
		t.Fatal(err)
	}
	s = Observe(p, c, "", time.Now())
	if !s.ObservationAvailable || !s.Playing || s.AppID != "io.gizlet.emulation-center" || s.AppName != "io.gizlet.emulation-center" {
		t.Fatalf("returned from game to ordinary app: %+v", s)
	}
	if err := os.RemoveAll(filepath.Join(p.ProcDir, "101")); err != nil {
		t.Fatal(err)
	}
	s = Observe(p, c, "", time.Now())
	if !s.ObservationAvailable || s.Playing || s.AppID != "" || s.AppName != "" {
		t.Fatalf("returned to idle Launcher: %+v", s)
	}
}

func TestObserveBackgroundAndUnknown(t *testing.T) {
	p := fixture(t)
	addApp(t, p, "io.gizlet.music", "app", 101, 30)
	addApp(t, p, "io.gizlet.game", "game", 102, 20)
	put(t, p.Background, "io.gizlet.music 101\n")
	s := Observe(p, DefaultConfig(), "", time.Now())
	if !s.Playing || s.AppID != "io.gizlet.game" {
		t.Fatalf("background excluded: %+v", s)
	}
	addApp(t, p, "io.gizlet.unknown", "game", 103, 40)
	if err := os.Remove(filepath.Join(p.AppsDir, "io.gizlet.unknown", "manifest.json")); err != nil {
		t.Fatal(err)
	}
	s = Observe(p, DefaultConfig(), "", time.Now())
	if s.ObservationAvailable || s.Playing || s.Detection != "unavailable" || s.AppID != "" {
		t.Fatalf("unknown package must not yield false activity: %+v", s)
	}
}

func TestObserveMissingProfileAndAmbiguity(t *testing.T) {
	p := fixture(t)
	addApp(t, p, "io.gizlet.first", "game", 101, 20)
	addApp(t, p, "io.gizlet.second", "game", 102, 20)
	s := Observe(p, DefaultConfig(), "", time.Now())
	if s.ObservationAvailable || s.Detection != "ambiguous" {
		t.Fatalf("equal start ticks: %+v", s)
	}
	put(t, p.ProfileID, "not-a-profile")
	s = Observe(p, DefaultConfig(), "", time.Now())
	if s.ProfileAvailable || s.ProfileID != "" {
		t.Fatalf("invalid profile: %+v", s)
	}
}

func TestObserveUncategorizedAppAndProfileName(t *testing.T) {
	p := fixture(t)
	addApp(t, p, "dev.example.emulator", "", 101, 20)
	c := DefaultConfig()
	c.ProfileNames = map[string]string{"0123456789abcdef": "Brother"}
	s := Observe(p, c, "", time.Now())
	if !s.Playing || s.AppID != "dev.example.emulator" || s.ProfileName != "Brother" {
		t.Fatalf("overrides: %+v", s)
	}
}

func TestObserveLocalizedAppName(t *testing.T) {
	p := fixture(t)
	const id = "io.gizlet.neon-skies"
	addApp(t, p, id, "game", 101, 20)
	for _, tc := range []struct {
		label, lang, name, want string
	}{
		{"Chinese translation", "zh-CN", "Neon Skies", "霓虹空战"},
		{"case insensitive tag", "zh-cn", "Neon Skies", "霓虹空战"},
		{"unconfigured language", "", "Neon Skies", "Neon Skies"},
		{"missing translation", "ja", "Neon Skies", "Neon Skies"},
		{"blank translation", "en", "Neon Skies", "Neon Skies"},
		{"blank default and translation", "en", " ", id},
	} {
		t.Run(tc.label, func(t *testing.T) {
			put(t, filepath.Join(p.AppsDir, id, "manifest.json"), fmt.Sprintf(
				`{"id":%q,"name":%q,"names":{"zh-CN":"霓虹空战","en":" "}}`, id, tc.name))
			s := Observe(p, DefaultConfig(), tc.lang, time.Now())
			if !s.ObservationAvailable || !s.Playing || s.AppID != id || s.AppName != tc.want {
				t.Fatalf("wanted unchanged app id and name %q, got %+v", tc.want, s)
			}
		})
	}
}

func TestScopeIDAndStat(t *testing.T) {
	if scopeID(`gizlet-app-io.gizlet.ha\x2dmqtt.scope`) != "io.gizlet.ha-mqtt" {
		t.Fatal("systemd escape")
	}
	for _, unit := range []string{"gizlet-service-io.gizlet.game.service", "gizlet-app-../bad.scope", `gizlet-app-io\xZZ.game.scope`} {
		if scopeID(unit) != "" {
			t.Fatal(unit)
		}
	}
	if _, err := processStart("1 (broken) S 0"); err == nil {
		t.Fatal("short stat accepted")
	}
}
