package service

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mockPower(t *testing.T) (string, <-chan string) {
	t.Helper()
	// Keep sockaddr_un below macOS's 104-byte limit.
	dir, err := os.MkdirTemp("/tmp", "gzl-power-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "power.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	lines := make(chan string, 8)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			line, err := bufio.NewReader(conn).ReadString('\n')
			_ = conn.Close()
			if err == nil {
				lines <- line
			}
		}
	}()
	return socket, lines
}

func TestRequestSleep(t *testing.T) {
	socket, lines := mockPower(t)
	if err := RequestSleep(context.Background(), socket); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-lines:
		if line != "sleep\n" {
			t.Fatal(line)
		}
	case <-time.After(time.Second):
		t.Fatal("no power request")
	}
	if RequestSleep(context.Background(), socket+".missing") == nil {
		t.Fatal("missing power service must return an error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if RequestSleep(ctx, socket) == nil {
		t.Fatal("cancelled sleep request accepted")
	}
}
