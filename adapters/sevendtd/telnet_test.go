package sevendtd

import (
	"bufio"
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTelnetClientShortLivedSession(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var closed atomic.Bool
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() {
			_ = conn.Close()
			closed.Store(true)
		}()
		_, _ = conn.Write([]byte("Please enter password:\r\n"))
		r := bufio.NewReader(conn)
		pw, _ := r.ReadString('\n')
		if strings.TrimSpace(pw) != "secret" {
			_, _ = conn.Write([]byte("Password incorrect\r\n"))
			return
		}
		_, _ = conn.Write([]byte("Logon successful.\r\n"))
		cmd, _ := r.ReadString('\n')
		if strings.TrimSpace(cmd) == "saveworld" {
			_, _ = conn.Write([]byte("World saved\r\n"))
		}
		// Wait until client disconnects to verify short-lived behavior.
		buf := make([]byte, 16)
		_, _ = conn.Read(buf)
	}()

	cli := &TelnetClient{Addr: ln.Addr().String(), Password: "secret", Timeout: 3 * time.Second}
	out, err := cli.Exec(context.Background(), "saveworld")
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if !strings.Contains(out, "World saved") {
		t.Fatalf("unexpected output: %q", out)
	}
	deadline := time.Now().Add(time.Second)
	for !closed.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !closed.Load() {
		t.Fatal("expected telnet client to disconnect immediately after Exec")
	}
}
