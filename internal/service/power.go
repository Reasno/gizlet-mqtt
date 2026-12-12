package service

import (
	"context"
	"io"
	"net"
	"os"
	"time"
)

func SleepTopic(c Config) string { return BaseTopic(c) + "/command/sleep" }

func powerSocket() string {
	if path := os.Getenv("GIZLET_POWER_SOCKET"); path != "" {
		return path
	}
	return "/run/gizlet/power.sock"
}

// RequestSleep submits the OS power request; the protocol has no success reply.
func RequestSleep(ctx context.Context, socket string) error {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	_, err = io.WriteString(conn, "sleep\n")
	return err
}
