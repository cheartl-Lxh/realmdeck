package sevendtd

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"
)

// TelnetClient issues short-lived on-demand commands and disconnects immediately.
// Holding persistent Telnet connections causes 7dtd shutdown to loop on
// "ERR Error sending to console server:" log entries.
type TelnetClient struct {
	Addr     string
	Password string
	Timeout  time.Duration
}

func (c *TelnetClient) Exec(ctx context.Context, command string) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("telnet command is empty")
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return "", fmt.Errorf("dial telnet %s: %w", c.Addr, err)
	}
	defer func() { _ = conn.Close() }()

	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return "", err
	}

	// Drain initial banner/password prompt briefly before authenticating.
	_, _ = readWithIdle(conn, 250*time.Millisecond)
	if c.Password != "" {
		if _, err := fmt.Fprintf(conn, "%s\r\n", c.Password); err != nil {
			return "", fmt.Errorf("send telnet password: %w", err)
		}
		_, _ = readWithIdle(conn, 250*time.Millisecond)
	}

	if _, err := fmt.Fprintf(conn, "%s\r\n", command); err != nil {
		return "", fmt.Errorf("send telnet command %q: %w", command, err)
	}
	out, err := readWithIdle(conn, 350*time.Millisecond)
	if err != nil {
		return out, fmt.Errorf("read telnet response for %q: %w", command, err)
	}
	return out, nil
}

func readWithIdle(conn net.Conn, idle time.Duration) (string, error) {
	var b strings.Builder
	buf := make([]byte, 2048)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(idle))
		n, err := conn.Read(buf)
		if n > 0 {
			b.Write(buf[:n])
		}
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return b.String(), nil
			}
			// EOF after server responds (e.g. shutdown) is expected.
			return b.String(), nil
		}
	}
}
