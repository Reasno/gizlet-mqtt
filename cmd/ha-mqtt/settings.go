package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
		case "broker":
			config.Broker = value
		case "username":
			config.Username = value
		case "password":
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
	if len(args) == 2 && args[0] == "press" && args[1] == "start" {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		// The settings program's broker permits controlling only its own service.
		if err := exec.CommandContext(ctx, "gizlet", "service", "start", service.PackageID).Run(); err != nil {
			return fmt.Errorf("cannot start MQTT service: %w", err)
		}
		return nil
	}
	return fmt.Errorf("usage: ha-mqtt settings show | set FIELD VALUE | press start")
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
					running = time.Since(updated) <= 30*time.Second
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
	if c.Broker == "" {
		rows = append(rows, map[string]any{"type": "notice", "label": tr("Set up MQTT", "配置 MQTT"),
			"body": tr("Enter the broker URL and any credentials required by your broker.", "填写 MQTT 地址，以及 broker 要求的账号和密码。")})
	} else {
		rows = append(rows, map[string]any{"type": "notice", "label": tr("App activity", "应用状态"),
			"body": tr("Reports the foreground app and profile over MQTT.", "通过 MQTT 上报当前应用和用户档案。")})
	}
	for _, item := range []struct{ id, en, zh, value string }{
		{"broker", "Broker URL", "MQTT 地址", c.Broker},
		{"username", "Username", "用户名", c.Username},
		{"password", "Password (enter to replace)", "密码（输入以替换）", ""},
		{"device_id", "Device ID", "设备 ID", c.DeviceID},
		{"device_name", "Device name", "设备名称", c.DeviceName},
		{"topic_prefix", "State topic prefix", "状态主题前缀", c.TopicPrefix},
		{"ca_file", "CA certificate path (optional)", "CA 证书路径（可选）", c.CAFile},
	} {
		rows = append(rows, map[string]any{"type": "text", "id": item.id, "label": tr(item.en, item.zh),
			"value": item.value, "secret": item.id == "password", "max": 512})
	}
	rows = append(rows, map[string]any{"type": "toggle", "id": "ha_auto_discovery",
		"label": tr("HA auto discovery", "HA 自动发现"), "value": c.HAAutoDiscovery})
	if c.HAAutoDiscovery {
		rows = append(rows, map[string]any{"type": "text", "id": "discovery_prefix",
			"label": tr("HA discovery prefix", "HA 发现前缀"), "value": c.DiscoveryPrefix, "max": 200})
	}
	if !running {
		rows = append(rows, map[string]any{"type": "button", "id": "start", "label": tr("Start service", "启动服务")})
	}
	rows = append(rows, map[string]any{"type": "info", "label": tr("State topic", "状态主题"), "value": service.BaseTopic(c) + "/state"})
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"rows": rows, "refresh": 3})
}
