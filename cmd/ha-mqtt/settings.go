package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gizlet-ha-mqtt/internal/service"
)

func settings(args []string) error {
	path := filepath.Join(stateDir(), "config.json")
	config, err := service.LoadConfig(path)
	if os.IsNotExist(err) {
		config, err = service.DefaultConfig(), nil
	}
	if err != nil {
		return fmt.Errorf("cannot read MQTT config: %w", err)
	}
	if len(args) == 1 && args[0] == "show" {
		if err := service.SyncLauncherLanguage(filepath.Dir(path), os.Getenv("GIZLET_LANG")); err != nil {
			return fmt.Errorf("cannot synchronize Launcher language: %w", err)
		}
		return showSettings(config)
	}
	if len(args) == 3 && args[0] == "set" {
		value := args[2]
		switch args[1] {
		case "broker_host", "broker_port", "broker_tls":
			if err := setConnection(&config, args[1], value); err != nil {
				return err
			}
		case "broker":
			config.Broker = value
		case "username":
			config.Username = value
		case "password":
			if value == "" {
				return fmt.Errorf("enter a password, or choose Clear password")
			}
			config.Password = value
		case "device_id":
			config.DeviceID = value
		case "device_name":
			config.DeviceName = value
		case "ha_auto_discovery":
			enabled, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("HA auto discovery expects true or false")
			}
			config.HAAutoDiscovery = enabled
		case "discovery_prefix":
			config.DiscoveryPrefix = value
		case "topic_prefix":
			config.TopicPrefix = value
		case "ca_file":
			config.CAFile = value
		default:
			return fmt.Errorf("unknown setting %q", args[1])
		}
		if err := config.Validate(); err != nil {
			return err
		}
		return service.SaveJSON(path, config)
	}
	if len(args) == 2 && args[0] == "press" && args[1] == "clear_password" {
		config.Password = ""
		return service.SaveJSON(path, config)
	}
	if len(args) == 2 && args[0] == "press" && (args[1] == "start" || args[1] == "test") {
		if args[1] == "test" && config.Broker == "" {
			return fmt.Errorf("set the MQTT host before testing the connection")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		// The settings program's broker permits controlling only its own service.
		command := "start"
		if args[1] == "test" {
			command = "restart"
		}
		started := time.Now()
		if err := exec.CommandContext(ctx, "gizlet", "service", command, service.PackageID).Run(); err != nil {
			return fmt.Errorf("cannot start MQTT service: %w", err)
		}
		if args[1] == "test" {
			// Restart has ended the old process; wait for a new live heartbeat.
			if err := os.Remove(filepath.Join(os.Getenv("GIZLET_RUNTIME_DIR"), "status.json")); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("cannot read connection test status: %w", err)
			}
			return waitConnection(ctx, started)
		}
		return nil
	}
	return fmt.Errorf("usage: ha-mqtt settings show | set FIELD VALUE | press start")
}

func connectionFields(c service.Config) (host, port string, tls bool) {
	port = "1883"
	if u, err := url.Parse(c.Broker); err == nil && u != nil {
		host = u.Hostname()
		if u.Port() != "" {
			port = u.Port()
		}
		tls = u.Scheme == "ssl" || u.Scheme == "tls"
	}
	return
}

func setConnection(c *service.Config, field, value string) error {
	host, port, tls := connectionFields(*c)
	switch field {
	case "broker_host":
		host = strings.TrimSpace(value)
		if host == "" || strings.ContainsAny(host, "/?#@ \t\r\n") ||
			(strings.Contains(host, ":") && net.ParseIP(host) == nil) {
			return fmt.Errorf("enter a hostname or IP address without a protocol or port")
		}
	case "broker_port":
		port = value
	case "broker_tls":
		on, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("TLS expects true or false")
		}
		if on != tls {
			if on && port == "1883" {
				port = "8883"
			} else if !on && port == "8883" {
				port = "1883"
			}
		}
		tls = on
	}
	if host == "" {
		return fmt.Errorf("set the MQTT host first")
	}
	scheme := "tcp"
	if tls {
		scheme = "ssl"
	}
	c.Broker = scheme + "://" + net.JoinHostPort(host, port)
	return nil
}

func waitConnection(ctx context.Context, started time.Time) error {
	path := filepath.Join(os.Getenv("GIZLET_RUNTIME_DIR"), "status.json")
	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("connection test timed out")
		case <-timer.C:
			return fmt.Errorf("connection not established; check host, TLS and credentials")
		case <-tick.C:
			data, err := os.ReadFile(path)
			var status service.Status
			if err != nil || json.Unmarshal(data, &status) != nil {
				continue
			}
			updated, err := time.Parse(time.RFC3339, status.UpdatedAt)
			if err != nil || updated.Before(started.Truncate(time.Second)) {
				continue
			}
			if status.Connected {
				return nil
			}
			if status.Message == service.StatusTLSFailed || status.Message == service.StatusConnectFailed {
				return fmt.Errorf("connection failed; check host, TLS and credentials")
			}
		}
	}
}

func showSettings(c service.Config) error {
	zh := os.Getenv("GIZLET_LANG") == "zh-CN"
	tr := func(en, cn string) string {
		if zh {
			return cn
		}
		return en
	}
	var status service.Status
	running := false
	if dir := os.Getenv("GIZLET_RUNTIME_DIR"); dir != "" {
		if data, err := os.ReadFile(filepath.Join(dir, "status.json")); err == nil {
			if json.Unmarshal(data, &status) == nil {
				if updated, err := time.Parse(time.RFC3339, status.UpdatedAt); err == nil {
					age := time.Since(updated)
					running = age >= 0 && age <= 30*time.Second
				}
			}
		}
	}
	connection := tr("Not connected", "未连接")
	switch {
	case c.Broker == "":
		connection = tr("Broker not configured", "尚未设置 MQTT 地址")
	case !running:
		connection = tr("Service stopped", "服务已停止")
	case status.Connected:
		connection = tr("Connected", "已连接")
	case status.Message == service.StatusTLSFailed:
		connection = tr("Check the MQTT TLS settings", "请检查 MQTT TLS 设置")
	case status.Message == service.StatusConnectFailed:
		connection = tr("Connection failed; retrying", "连接失败，正在重试")
	case status.Message == service.StatusReconnect:
		connection = tr("Disconnected; reconnecting", "已断开，正在重连")
	}
	rows := []map[string]any{
		{"type": "info", "label": tr("Connection", "连接"), "value": connection},
	}
	host, port, tls := connectionFields(c)
	for _, item := range []struct{ id, en, zh, value string }{
		{"broker_host", "MQTT host", "MQTT 主机", host},
		{"broker_port", "Port", "端口", port},
		{"username", "Username", "用户名", c.Username},
		{"password", "Password", "密码", ""},
		{"device_id", "Device ID", "设备 ID", c.DeviceID},
		{"device_name", "Device name", "设备名称", c.DeviceName},
		{"topic_prefix", "State topic prefix", "状态主题前缀", c.TopicPrefix},
		{"ca_file", "CA certificate path (optional)", "CA 证书路径（可选）", c.CAFile},
		{"broker", "Full broker URL", "完整 MQTT 地址", c.Broker},
	} {
		max := 512
		switch item.id {
		case "broker_host":
			max = 253
		case "broker_port":
			max = 5
		case "device_id":
			max = 64
		case "device_name":
			max = 160
		case "topic_prefix":
			max = 200
		}
		rows = append(rows, map[string]any{"type": "text", "id": item.id, "label": tr(item.en, item.zh),
			"value": item.value, "secret": item.id == "password", "max": max})
	}
	rows = append(rows, map[string]any{"type": "toggle", "id": "broker_tls",
		"label": "TLS", "value": tls})
	rows = append(rows, map[string]any{"type": "toggle", "id": "ha_auto_discovery",
		"label": tr("Home Assistant discovery", "Home Assistant 自动发现"), "value": c.HAAutoDiscovery})
	if c.HAAutoDiscovery {
		rows = append(rows, map[string]any{"type": "text", "id": "discovery_prefix",
			"label": tr("HA discovery prefix", "HA 发现前缀"), "value": c.DiscoveryPrefix, "max": 200})
	}
	if !running {
		rows = append(rows, map[string]any{"type": "button", "id": "start", "label": tr("Start service", "启动服务")})
	}
	rows = append(rows, map[string]any{"type": "button", "id": "test",
		"label": tr("Test connection", "测试连接")})
	rows = append(rows, map[string]any{"type": "info", "label": tr("State topic", "状态主题"), "value": service.BaseTopic(c) + "/state"})
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"rows": rows, "refresh": 3, "password_set": c.Password != ""})
}
