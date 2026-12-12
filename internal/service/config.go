package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const PackageID = "io.gizlet.ha-mqtt"

var safeID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var profileID = regexp.MustCompile(`^[a-f0-9]{16}$`)
var appID = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)+$`)

type Config struct {
	Broker          string            `json:"broker"`
	Username        string            `json:"username,omitempty"`
	Password        string            `json:"password,omitempty"`
	DeviceID        string            `json:"device_id"`
	DeviceName      string            `json:"device_name"`
	HAAutoDiscovery bool              `json:"ha_auto_discovery"`
	DiscoveryPrefix string            `json:"discovery_prefix"`
	TopicPrefix     string            `json:"topic_prefix"`
	CAFile          string            `json:"ca_file,omitempty"`
	ProfileNames    map[string]string `json:"profile_names,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		DeviceID:        defaultDeviceID(),
		DeviceName:      "Gizlet",
		HAAutoDiscovery: true,
		DiscoveryPrefix: "homeassistant",
		TopicPrefix:     "gizlet",
	}
}

// Prefer a board serial. A default ID must not depend on the active profile.
func defaultDeviceID() string {
	for _, path := range []string{"/proc/device-tree/serial-number", "/sys/firmware/devicetree/base/serial-number", "/etc/machine-id"} {
		if data, err := os.ReadFile(path); err == nil {
			if value := strings.Trim(string(data), "\x00 \r\n"); value != "" {
				hash := sha256.Sum256([]byte(value))
				return "gizlet_" + hex.EncodeToString(hash[:6])
			}
		}
	}
	name, _ := os.Hostname()
	hash := sha256.Sum256([]byte(name))
	return "gizlet_" + hex.EncodeToString(hash[:6])
}

func (c Config) Validate() error {
	if c.Broker != "" {
		u, err := url.Parse(c.Broker)
		if err != nil || u == nil || (u.Scheme != "tcp" && u.Scheme != "ssl" && u.Scheme != "tls") ||
			u.Hostname() == "" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("broker must be tcp://HOST:PORT or ssl://HOST:PORT, without credentials or a path")
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return errors.New("broker port must be between 1 and 65535")
		}
	}
	if !safeID.MatchString(c.DeviceID) {
		return errors.New("device_id must be 1–64 lowercase letters, digits, underscores or hyphens")
	}
	if strings.TrimSpace(c.DeviceName) == "" || len(c.DeviceName) > 160 {
		return errors.New("device_name must be nonempty and at most 160 bytes")
	}
	for _, prefix := range []string{c.TopicPrefix, c.DiscoveryPrefix} {
		if prefix == "" || len(prefix) > 200 || strings.ContainsAny(prefix, "+#\x00\r\n") ||
			strings.HasPrefix(prefix, "/") || strings.HasSuffix(prefix, "/") {
			return errors.New("topic prefixes must be nonempty MQTT paths without wildcards or leading/trailing slashes")
		}
	}
	for id, name := range c.ProfileNames {
		if !profileID.MatchString(id) || strings.TrimSpace(name) == "" {
			return errors.New("profile_names must map 16-digit profile IDs to nonempty labels")
		}
	}
	return nil
}

func LoadConfig(path string) (Config, error) {
	config := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		return config, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if !strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
		return config, errors.New("config must be a JSON object")
	}
	input := struct {
		*Config
		// Accept an obsolete setting in existing profile files. No app classification is needed.
		IgnoredGameAppIDs json.RawMessage `json:"game_app_ids"`
	}{Config: &config}
	if err := decoder.Decode(&input); err != nil {
		return config, err
	}
	// Reject a second JSON value instead of silently ignoring it.
	var extra any
	if err := decoder.Decode(&extra); err == io.EOF {
		return config, config.Validate()
	}
	return config, errors.New("config must contain exactly one JSON object")
}

func SaveJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".ha-mqtt-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(append(data, '\n'))
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
