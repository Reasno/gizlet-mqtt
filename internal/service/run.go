package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type Status struct {
	Connected bool   `json:"connected"`
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at"`
}

const (
	StatusUnconfigured  = "Configure the broker in Services → Gizlet MQTT"
	StatusTLSFailed     = "MQTT TLS configuration failed"
	StatusConnectFailed = "MQTT connection failed; retrying"
	StatusReconnect     = "MQTT disconnected; reconnecting"
)

type sleepRequest struct {
	client mqtt.Client
	topic  string
}

// Record the discovery namespace before publishing it, so switching discovery
// off can retract retained messages even if the service restarted in between.
type discoveryRegistration struct {
	Broker   string `json:"broker"`
	Prefix   string `json:"prefix"`
	DeviceID string `json:"device_id"`
}

func Run(ctx context.Context, configPath, runtimeDir, version string, paths Paths) error {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var current Config
	var client mqtt.Client
	var retryAt time.Time
	var lastStatus string
	events := make(chan struct{}, 1)
	sleepRequests := make(chan sleepRequest, 1)
	var lastSleep time.Time
	registrationPath := filepath.Join(filepath.Dir(configPath), "ha-discovery.json")
	var registered discoveryRegistration
	if data, err := os.ReadFile(registrationPath); err == nil {
		_ = json.Unmarshal(data, &registered)
	}
	writeStatus := func(connected bool, message string) {
		if message != lastStatus {
			log.Print(message)
			lastStatus = message
		}
		if runtimeDir != "" {
			_ = SaveJSON(filepath.Join(runtimeDir, "status.json"), Status{
				connected, message, time.Now().UTC().Format(time.RFC3339),
			})
		}
	}
	wait := func(token mqtt.Token) error {
		if !token.WaitTimeout(4 * time.Second) {
			return fmt.Errorf("MQTT operation timed out")
		}
		return token.Error()
	}
	closeClient := func() {
		if client == nil {
			return
		}
		if client.IsConnected() {
			_ = wait(client.Publish(BaseTopic(current)+"/availability", 1, true, "offline"))
		}
		client.Disconnect(250)
		client = nil
	}
	defer closeClient()
	updateDiscovery := func() error {
		registration := discoveryRegistration{current.Broker, current.DiscoveryPrefix, current.DeviceID}
		if !current.HAAutoDiscovery && registered != registration {
			return nil
		}
		if current.HAAutoDiscovery && registered != registration {
			if err := SaveJSON(registrationPath, registration); err != nil {
				log.Printf("Could not save HA discovery registration: %v", err)
			}
			registered = registration
		}
		for _, pub := range Discovery(current, version) {
			if !current.HAAutoDiscovery {
				pub.Payload = nil
			}
			if err := wait(client.Publish(pub.Topic, 1, true, pub.Payload)); err != nil {
				return err
			}
		}
		// Empty retained messages withdraw entities no longer advertised.
		for _, topic := range []string{retiredGameDiscoveryTopic(current), retiredWiFiDiscoveryTopic(current), retiredUptimeDiscoveryTopic(current)} {
			if err := wait(client.Publish(topic, 1, true, "")); err != nil {
				log.Printf("Could not clear removed discovery: %v", err)
			}
		}
		if !current.HAAutoDiscovery {
			if err := os.Remove(registrationPath); err != nil && !os.IsNotExist(err) {
				log.Printf("Could not remove HA discovery registration: %v", err)
			}
			registered = discoveryRegistration{}
		}
		return nil
	}
	publish := func(discovery bool) error {
		if discovery {
			if err := updateDiscovery(); err != nil {
				if current.HAAutoDiscovery {
					return err
				}
				log.Printf("Could not retract HA discovery: %v", err)
			}
		}
		lang := LoadLauncherLanguage(filepath.Dir(configPath))
		state := Observe(paths, current, lang, time.Now())
		state.Diagnostics.ServiceVersion = version
		data, _ := json.Marshal(state)
		if err := wait(client.Publish(BaseTopic(current)+"/state", 1, true, data)); err != nil {
			return err
		}
		// Publish fresh state before announcing online.
		if err := wait(client.Publish(BaseTopic(current)+"/availability", 1, true, "online")); err != nil {
			return err
		}
		writeStatus(true, "MQTT connected")
		return nil
	}
	step := func() {
		cfg, err := LoadConfig(configPath)
		if err != nil || cfg.Broker == "" {
			closeClient()
			retryAt = time.Time{}
			writeStatus(false, StatusUnconfigured)
			return
		}
		old, _ := json.Marshal(current)
		next, _ := json.Marshal(cfg)
		if string(old) != string(next) {
			closeClient()
			current = cfg
			retryAt = time.Time{}
		}
		if client == nil {
			if time.Now().Before(retryAt) {
				return
			}
			options, err := clientOptions(current)
			if err != nil {
				writeStatus(false, StatusTLSFailed)
				retryAt = time.Now().Add(10 * time.Second)
				return
			}
			birthTopic := current.DiscoveryPrefix + "/status"
			sleepTopic := SleepTopic(current)
			autoDiscovery := current.HAAutoDiscovery
			options.SetOnConnectHandler(func(c mqtt.Client) {
				if autoDiscovery {
					c.Subscribe(birthTopic, 1, func(_ mqtt.Client, m mqtt.Message) {
						if string(m.Payload()) == "online" {
							select {
							case events <- struct{}{}:
							default:
							}
						}
					})
				}
				c.Subscribe(sleepTopic, 1, func(c mqtt.Client, m mqtt.Message) {
					// Commands are single-shot. Never replay retained commands on
					// reconnect, or repeat QoS 1 retransmissions after waking.
					if m.Retained() || m.Duplicate() || m.Topic() != sleepTopic || string(m.Payload()) != "SLEEP" {
						return
					}
					select {
					case sleepRequests <- sleepRequest{c, sleepTopic}:
					default:
					}
				})
				select {
				case events <- struct{}{}:
				default:
				}
			})
			client = mqtt.NewClient(options)
			if err := wait(client.Connect()); err != nil {
				closeClient()
				writeStatus(false, StatusConnectFailed)
				retryAt = time.Now().Add(10 * time.Second)
				return
			}
			if err := publish(true); err != nil {
				closeClient()
				writeStatus(false, "MQTT publish failed; retrying")
				retryAt = time.Now().Add(10 * time.Second)
			}
			return
		}
		if !client.IsConnected() {
			writeStatus(false, StatusReconnect)
			return
		}
		if err := publish(false); err != nil {
			closeClient()
			writeStatus(false, "MQTT publish failed; retrying")
			retryAt = time.Now().Add(10 * time.Second)
		}
	}
	step()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			step()
		case <-events:
			if client != nil && client.IsConnected() {
				if err := publish(true); err != nil {
					closeClient()
					writeStatus(false, "MQTT discovery publish failed; retrying")
					retryAt = time.Now().Add(10 * time.Second)
				}
			}
		case request := <-sleepRequests:
			// A queued command must still belong to the active connection/config.
			if ctx.Err() != nil || client == nil || request.client != client || !client.IsConnected() ||
				request.topic != SleepTopic(current) || time.Since(lastSleep) < 5*time.Second {
				continue
			}
			lastSleep = time.Now()
			if err := RequestSleep(ctx, powerSocket()); err != nil {
				log.Printf("Sleep request failed: %v", err)
			} else {
				log.Print("Sleep requested")
			}
		}
	}
}

func clientOptions(c Config) (*mqtt.ClientOptions, error) {
	options := mqtt.NewClientOptions().
		AddBroker(strings.Replace(c.Broker, "tls://", "ssl://", 1)).
		SetClientID("gizlet-ha-"+c.DeviceID).
		SetUsername(c.Username).SetPassword(c.Password).
		SetCleanSession(true).SetAutoReconnect(true).SetConnectRetry(false).
		SetConnectTimeout(4*time.Second).SetKeepAlive(10*time.Second).
		SetPingTimeout(3*time.Second).SetMaxReconnectInterval(10*time.Second).
		SetWriteTimeout(4*time.Second).
		SetWill(BaseTopic(c)+"/availability", "offline", 1, true)
	if strings.HasPrefix(c.Broker, "ssl://") || strings.HasPrefix(c.Broker, "tls://") {
		t := &tls.Config{MinVersion: tls.VersionTLS12}
		if c.CAFile != "" {
			pool, err := x509.SystemCertPool()
			if err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			data, err := os.ReadFile(c.CAFile)
			if err != nil {
				return nil, err
			}
			if !pool.AppendCertsFromPEM(data) {
				return nil, fmt.Errorf("ca_file contains no certificates")
			}
			t.RootCAs = pool
		}
		options.SetTLSConfig(t)
	}
	return options, nil
}
