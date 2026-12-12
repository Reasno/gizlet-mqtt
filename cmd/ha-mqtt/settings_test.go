package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gizlet-ha-mqtt/internal/service"
)

func TestConnectionFields(t *testing.T) {
	c := service.DefaultConfig()
	if err := setConnection(&c, "broker_host", "mqtt.example.invalid"); err != nil || c.Broker != "tcp://mqtt.example.invalid:1883" {
		t.Fatalf("host: %s, %v", c.Broker, err)
	}
	if err := setConnection(&c, "broker_tls", "true"); err != nil || c.Broker != "ssl://mqtt.example.invalid:8883" {
		t.Fatalf("TLS default: %s, %v", c.Broker, err)
	}
	if err := setConnection(&c, "broker_port", "1234"); err != nil {
		t.Fatal(err)
	}
	if err := setConnection(&c, "broker_tls", "false"); err != nil || c.Broker != "tcp://mqtt.example.invalid:1234" {
		t.Fatalf("custom port changed: %s, %v", c.Broker, err)
	}
	if err := setConnection(&c, "broker_host", "::1"); err != nil || c.Broker != "tcp://[::1]:1234" {
		t.Fatalf("IPv6: %s, %v", c.Broker, err)
	}
	for _, host := range []string{"", "tcp://example.invalid:1883", "host:1883", "bad/host", "a b"} {
		if setConnection(&c, "broker_host", host) == nil {
			t.Fatalf("accepted host %q", host)
		}
	}
}

func TestSettingsRejectInvalidInputWithoutChangingConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIZLET_STATE_DIR", dir)
	path := filepath.Join(dir, "config.json")
	c := service.DefaultConfig()
	c.Broker, c.Password = "tcp://example.invalid:1883", "test-password"
	if err := service.SaveJSON(path, c); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	for _, args := range [][]string{
		{"set", "broker_port", "0"}, {"set", "broker_port", "65536"},
		{"set", "broker", "tcp://example.invalid:65536"}, {"set", "password", ""},
	} {
		if settings(args) == nil {
			t.Fatalf("accepted %v", args)
		}
		after, _ := os.ReadFile(path)
		if string(after) != string(before) {
			t.Fatal("invalid settings overwrote the saved configuration")
		}
	}
	if err := settings([]string{"press", "clear_password"}); err != nil {
		t.Fatal(err)
	}
	cleared, err := service.LoadConfig(path)
	if err != nil || cleared.Password != "" || cleared.Broker != c.Broker {
		t.Fatalf("explicit password clear: %+v, %v", cleared, err)
	}
}

func TestWaitConnectionIgnoresStaleStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIZLET_RUNTIME_DIR", dir)
	path := filepath.Join(dir, "status.json")
	started := time.Now()
	if err := service.SaveJSON(path, service.Status{Connected: true, UpdatedAt: started.Add(-time.Minute).Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if err := waitConnection(ctx, started); err == nil {
		t.Fatal("accepted stale connected status")
	}
	if err := service.SaveJSON(path, service.Status{Connected: true, UpdatedAt: started.Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if err := waitConnection(context.Background(), started); err != nil {
		t.Fatal(err)
	}
	if err := service.SaveJSON(path, service.Status{Message: service.StatusConnectFailed, UpdatedAt: started.Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if err := waitConnection(context.Background(), started); err == nil || !strings.Contains(err.Error(), "connection failed") {
		t.Fatalf("missing failed test result: %v", err)
	}
}
