package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Exercise the actual MQTT protocol, retained discovery, HA birth and shutdown.
func TestMQTTIntegration(t *testing.T) {
	binary, err := exec.LookPath("mosquitto")
	if err != nil {
		t.Skip("install mosquitto to run MQTT integration")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	configFile := filepath.Join(t.TempDir(), "mosquitto.conf")
	put(t, configFile, fmt.Sprintf("listener %d 127.0.0.1\nallow_anonymous true\npersistence false\n", port))
	broker := exec.Command(binary, "-c", configFile)
	if err := broker.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = broker.Process.Kill(); _ = broker.Wait() }()
	p := fixture(t)
	put(t, filepath.Join(p.PowerSupplyDir, "battery", "type"), "Battery")
	put(t, filepath.Join(p.PowerSupplyDir, "battery", "capacity"), "86")
	put(t, filepath.Join(p.PowerSupplyDir, "battery", "status"), "Discharging")
	put(t, filepath.Join(p.ProcDir, "stat"), "btime 946684800\n")
	c := DefaultConfig()
	c.Broker, c.DeviceID = fmt.Sprintf("tcp://127.0.0.1:%d", port), "integration"
	configPath := filepath.Join(t.TempDir(), "config.json")
	put(t, configPath, `{"device_id":"integration"}`)
	runtimeDir := t.TempDir()
	events := make(chan Publication, 100)
	options := mqtt.NewClientOptions().AddBroker(c.Broker).SetClientID("integration-observer").
		SetConnectTimeout(time.Second).SetAutoReconnect(false)
	observer := mqtt.NewClient(options)
	deadline := time.Now().Add(5 * time.Second)
	for {
		token := observer.Connect()
		if token.WaitTimeout(time.Second) && token.Error() == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("broker did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer observer.Disconnect(100)
	token := observer.Subscribe("#", 1, func(_ mqtt.Client, msg mqtt.Message) {
		events <- Publication{msg.Topic(), append([]byte(nil), msg.Payload()...)}
	})
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("subscribe failed")
	}
	socket, sleepLines := mockPower(t)
	t.Setenv("GIZLET_POWER_SOCKET", socket)
	// A retained command exists before the service subscribes. Replaying it
	// on connection must never put the device back to sleep.
	token = observer.Publish(SleepTopic(c), 1, true, "SLEEP")
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("retained command setup failed")
	}
	retired := retiredGameDiscoveryTopic(c)
	token = observer.Publish(retired, 1, true, `{"name":"Game app"}`)
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("legacy discovery setup failed")
	}
	retiredWiFi := retiredWiFiDiscoveryTopic(c)
	token = observer.Publish(retiredWiFi, 1, true, `{"name":"Wi-Fi signal"}`)
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("removed Wi-Fi discovery setup failed")
	}
	retiredUptime := retiredUptimeDiscoveryTopic(c)
	token = observer.Publish(retiredUptime, 1, true, `{"name":"Uptime"}`)
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("removed uptime discovery setup failed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, configPath, runtimeDir, "test", p) }()
	defer cancel()
	// A profile can save a device ID before supplying a broker. Start with
	// those settings, then save the broker while the same process is running.
	deadline = time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(runtimeDir, "status.json"))
		var status Status
		if err == nil && json.Unmarshal(data, &status) == nil && status.UpdatedAt != "" {
			if status.Connected || status.Message != StatusUnconfigured {
				t.Fatalf("service did not wait for a broker: %+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("unconfigured service did not start")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := SaveJSON(configPath, c); err != nil {
		t.Fatal(err)
	}
	await := func(match func(Publication) bool) Publication {
		t.Helper()
		timeout := time.NewTimer(8 * time.Second)
		defer timeout.Stop()
		for {
			select {
			case event := <-events:
				if match(event) {
					return event
				}
			case <-timeout.C:
				t.Fatal("MQTT event timed out")
			}
		}
	}
	discovered := map[string]bool{}
	retiredCleared := false
	retiredWiFiCleared := false
	retiredUptimeCleared := false
	await(func(pub Publication) bool {
		if pub.Topic == retired {
			retiredCleared = len(pub.Payload) == 0
		} else if pub.Topic == retiredWiFi {
			retiredWiFiCleared = len(pub.Payload) == 0
		} else if pub.Topic == retiredUptime {
			retiredUptimeCleared = len(pub.Payload) == 0
		} else if strings.HasSuffix(pub.Topic, "/config") {
			discovered[pub.Topic] = true
		}
		return len(discovered) == len(Discovery(c, "test")) && retiredCleared && retiredWiFiCleared && retiredUptimeCleared
	})
	await(func(pub Publication) bool {
		return pub.Topic == BaseTopic(c)+"/availability" && string(pub.Payload) == "online"
	})
	await(func(pub Publication) bool {
		var s State
		return pub.Topic == BaseTopic(c)+"/state" && json.Unmarshal(pub.Payload, &s) == nil &&
			s.Battery.Percent != nil && *s.Battery.Percent == 86 &&
			s.Diagnostics.BootTime != nil && *s.Diagnostics.BootTime == "2000-01-01T00:00:00Z" &&
			s.Diagnostics.ServiceVersion == "test"
	})
	select {
	case line := <-sleepLines:
		t.Fatalf("retained command executed: %q", line)
	case <-time.After(300 * time.Millisecond):
	}
	observer.Publish(SleepTopic(c), 1, false, "UNKNOWN").WaitTimeout(time.Second)
	select {
	case line := <-sleepLines:
		t.Fatalf("unknown command executed: %q", line)
	case <-time.After(300 * time.Millisecond):
	}
	token = observer.Publish(SleepTopic(c), 1, false, "SLEEP")
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("sleep command publish failed")
	}
	select {
	case line := <-sleepLines:
		if line != "sleep\n" {
			t.Fatalf("invalid power request: %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("HA button did not reach power socket")
	}
	addApp(t, p, "io.gizlet.reader", "app", 100, 10)
	await(func(pub Publication) bool {
		var s State
		return pub.Topic == BaseTopic(c)+"/state" && json.Unmarshal(pub.Payload, &s) == nil &&
			s.Playing && s.AppID == "io.gizlet.reader" && s.AppName == "io.gizlet.reader"
	})
	addApp(t, p, "io.gizlet.game", "game", 101, 20)
	put(t, filepath.Join(p.AppsDir, "io.gizlet.game", "manifest.json"),
		`{"id":"io.gizlet.game","name":"io.gizlet.game","names":{"zh-CN":"示例游戏"}}`)
	await(func(pub Publication) bool {
		var s State
		return pub.Topic == BaseTopic(c)+"/state" && json.Unmarshal(pub.Payload, &s) == nil &&
			s.Playing && s.AppID == "io.gizlet.game" && s.AppName == "io.gizlet.game"
	})
	if err := SyncLauncherLanguage(filepath.Dir(configPath), "zh-CN"); err != nil {
		t.Fatal(err)
	}
	await(func(pub Publication) bool {
		if pub.Topic == BaseTopic(c)+"/availability" && string(pub.Payload) == "offline" {
			t.Fatal("synchronizing the name language disconnected MQTT")
		}
		var s State
		return pub.Topic == BaseTopic(c)+"/state" && json.Unmarshal(pub.Payload, &s) == nil &&
			s.Playing && s.AppID == "io.gizlet.game" && s.AppName == "示例游戏"
	})
	// HA restarts: its birth message triggers discovery and a fresh state.
	observer.Publish(c.DiscoveryPrefix+"/status", 1, false, "online").WaitTimeout(time.Second)
	await(func(pub Publication) bool { return len(pub.Payload) != 0 && strings.HasSuffix(pub.Topic, "/config") })
	// A switch in the mounted profile is reflected without creating new devices.
	put(t, p.ProfileID, "fedcba9876543210")
	put(t, filepath.Join(p.ProfileDir, "profile.ini"), "name = Sister")
	os.RemoveAll(filepath.Join(p.ProcDir, strconv.Itoa(100)))
	os.RemoveAll(filepath.Join(p.ProcDir, strconv.Itoa(101)))
	await(func(pub Publication) bool {
		var s State
		return pub.Topic == BaseTopic(c)+"/state" && json.Unmarshal(pub.Payload, &s) == nil &&
			!s.Playing && s.ProfileName == "Sister" && s.AppID == "" && s.AppName == ""
	})
	// Turning discovery off retracts only this device's retained configs.
	c.HAAutoDiscovery = false
	if err := SaveJSON(configPath, c); err != nil {
		t.Fatal(err)
	}
	cleared := map[string]bool{}
	await(func(pub Publication) bool {
		if discovered[pub.Topic] && len(pub.Payload) == 0 {
			cleared[pub.Topic] = true
		}
		return len(cleared) == len(discovered)
	})
	assertNoDiscovery := func(pub Publication) {
		if discovered[pub.Topic] && len(pub.Payload) != 0 {
			t.Fatalf("published discovery with HA auto discovery disabled: %s", pub.Topic)
		}
	}
	await(func(pub Publication) bool {
		assertNoDiscovery(pub)
		return pub.Topic == BaseTopic(c)+"/availability" && string(pub.Payload) == "online"
	})
	token = observer.Publish(c.DiscoveryPrefix+"/status", 1, false, "online")
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("HA status publish failed")
	}
	addApp(t, p, "io.gizlet.reader", "app", 100, 30)
	await(func(pub Publication) bool {
		assertNoDiscovery(pub)
		var s State
		return pub.Topic == BaseTopic(c)+"/state" && json.Unmarshal(pub.Payload, &s) == nil &&
			s.Playing && s.AppID == "io.gizlet.reader"
	})
	token = observer.Publish(SleepTopic(c), 1, false, "SLEEP")
	if !token.WaitTimeout(time.Second) || token.Error() != nil {
		t.Fatal("raw sleep command publish failed")
	}
	select {
	case line := <-sleepLines:
		if line != "sleep\n" {
			t.Fatalf("invalid power request: %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sleep command did not work with discovery disabled")
	}
	c.HAAutoDiscovery = true
	if err := SaveJSON(configPath, c); err != nil {
		t.Fatal(err)
	}
	restored := map[string]bool{}
	await(func(pub Publication) bool {
		if discovered[pub.Topic] && len(pub.Payload) != 0 {
			restored[pub.Topic] = true
		}
		return len(restored) == len(discovered)
	})
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("service did not stop")
	}
	await(func(pub Publication) bool {
		return pub.Topic == BaseTopic(c)+"/availability" && string(pub.Payload) == "offline"
	})
}
