package ports

import (
	"fmt"
	"net"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

// ProbeFunc reports whether a TCP port on localhost is currently free to bind.
type ProbeFunc func(port int) bool

// DefaultTCPProbe checks wildcard bind, loopback bind, and active connect so Windows
// wildcard listeners (0.0.0.0:port) are never misreported as free.
func DefaultTCPProbe(port int) bool {
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 150*time.Millisecond); err == nil {
		_ = c.Close()
		return false
	}
	lnAll, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	_ = lnAll.Close()
	lnLoop, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = lnLoop.Close()
	return true
}

func defaultUDPProbe(port int) bool {
	// Probe both udp4 and udp6 explicitly: Windows allows dual-stack :port to coexist with 0.0.0.0:port.
	for _, pair := range [][2]string{
		{"udp4", fmt.Sprintf("0.0.0.0:%d", port)},
		{"udp6", fmt.Sprintf("[::]:%d", port)},
	} {
		pc, err := net.ListenPacket(pair[0], pair[1])
		if err != nil {
			// Skip udp6 if IPv6 is unavailable on host.
			if pair[0] == "udp6" {
				continue
			}
			return false
		}
		_ = pc.Close()
	}
	return true
}

// Allocate finds a non-conflicting port set for an instance based on adapter PortSpecs,
// avoiding ports already reserved by existing instances and probing TCP/UDP ports.
func Allocate(specs []adapter.PortSpec, used []config.PortsConfig, probe ProbeFunc) (config.PortsConfig, error) {
	var udpProbe ProbeFunc
	if probe == nil {
		probe = DefaultTCPProbe
		udpProbe = defaultUDPProbe
	}
	reservedTCP := map[int]bool{}
	reservedUDP := map[int]bool{}
	for _, u := range used {
		if u.GameTCP > 0 {
			reservedTCP[u.GameTCP] = true
		}
		if u.TelnetTCP > 0 {
			reservedTCP[u.TelnetTCP] = true
		}
		if u.WebDashboardTCP > 0 {
			reservedTCP[u.WebDashboardTCP] = true
		}
		if u.GameUDPStart > 0 && u.GameUDPEnd >= u.GameUDPStart {
			for p := u.GameUDPStart; p <= u.GameUDPEnd; p++ {
				reservedUDP[p] = true
			}
		}
	}

	var out config.PortsConfig
	for _, sp := range specs {
		if sp.Optional && sp.DefaultPort == 0 {
			continue
		}
		count := sp.Count
		if count <= 0 {
			count = 1
		}
		step := sp.Step
		if step <= 0 {
			step = count
		}
		picked, err := pickBlock(sp.Protocol, sp.DefaultPort, count, step, reservedTCP, reservedUDP, probe, udpProbe)
		if err != nil {
			return config.PortsConfig{}, fmt.Errorf("allocate port %s: %w", sp.Name, err)
		}
		switch sp.Name {
		case "game_tcp":
			out.GameTCP = picked
		case "game_udp":
			out.GameUDPStart = picked
			out.GameUDPEnd = picked + count - 1
		case "telnet_tcp":
			out.TelnetTCP = picked
		case "web_dashboard_tcp":
			out.WebDashboardTCP = picked
		}
	}
	return out, nil
}

func pickBlock(proto string, base, count, step int, reservedTCP, reservedUDP map[int]bool, probe, udpProbe ProbeFunc) (int, error) {
	if base <= 0 || base > 65535 {
		return 0, fmt.Errorf("invalid base port %d", base)
	}
	const maxAttempts = 200
	for i := 0; i < maxAttempts; i++ {
		start := base + i*step
		end := start + count - 1
		if end > 65535 {
			break
		}
		conflict := false
		for p := start; p <= end; p++ {
			if proto == "tcp" {
				if reservedTCP[p] || !probe(p) {
					conflict = true
					break
				}
			} else {
				if reservedUDP[p] || (udpProbe != nil && !udpProbe(p)) {
					conflict = true
					break
				}
			}
		}
		if conflict {
			continue
		}
		for p := start; p <= end; p++ {
			if proto == "tcp" {
				reservedTCP[p] = true
			} else {
				reservedUDP[p] = true
			}
		}
		return start, nil
	}
	return 0, fmt.Errorf("no free %s port block starting at %d (count=%d step=%d)", proto, base, count, step)
}
