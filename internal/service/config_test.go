package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigRoundTripAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	c := DefaultConfig()
	c.Password = "secret"
	if err := SaveJSON(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil || got.Password != c.Password || got.DeviceID != c.DeviceID {
		t.Fatalf("%+v %v", got, err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	put(t, path, `{"broker":"tcp://host:1883","game_app_ids":["io.gizlet.neon-skies"]}`)
	if got, err := LoadConfig(path); err != nil || got.Broker != "tcp://host:1883" || !got.HAAutoDiscovery {
		t.Fatalf("cannot load existing profile config: %v", err)
	}
	put(t, path, `{"ha_auto_discovery":false}`)
	if got, err := LoadConfig(path); err != nil || got.HAAutoDiscovery {
		t.Fatalf("cannot disable HA discovery: %v", err)
	}
	for _, text := range []string{"null", "{} {}", `{"unexpected":true}`, `{"broker":"tcp://user:password@host:1883"}`} {
		put(t, path, text)
		if _, err := LoadConfig(path); err == nil {
			t.Fatalf("accepted %s", text)
		}
	}
}

func TestConfigValidation(t *testing.T) {
	for _, value := range []string{"tcp://host:1883", "ssl://host:8883", "tls://[::1]:8883"} {
		c := DefaultConfig()
		c.Broker = value
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: %v", value, err)
		}
	}
	c := DefaultConfig()
	c.DiscoveryPrefix = "homeassistant/#"
	if c.Validate() == nil {
		t.Fatal("wildcard accepted")
	}
}

func TestBrokerPortRange(t *testing.T) {
	for _, port := range []string{"0", "65536", "999999999999999999999999999999"} {
		c := DefaultConfig()
		c.Broker = "tcp://example.invalid:" + port
		if c.Validate() == nil {
			t.Fatalf("accepted invalid TCP port %s", port)
		}
	}
	for _, port := range []string{"1", "1883", "65535"} {
		c := DefaultConfig()
		c.Broker = "ssl://example.invalid:" + port
		if err := c.Validate(); err != nil {
			t.Fatalf("rejected valid TCP port %s: %v", port, err)
		}
	}
}
