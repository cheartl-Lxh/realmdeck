package ports

import (
	"net"
	"testing"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func sevenDTDPortSpecs() []adapter.PortSpec {
	return []adapter.PortSpec{
		{Name: "game_tcp", Protocol: "tcp", DefaultPort: 26900, Count: 1, Step: 5},
		{Name: "game_udp", Protocol: "udp", DefaultPort: 26900, Count: 4, Step: 5},
		{Name: "telnet_tcp", Protocol: "tcp", DefaultPort: 8081, Count: 1, Step: 1},
	}
}

func TestAllocateAvoidsExistingAndBusyPorts(t *testing.T) {
	first, err := Allocate(sevenDTDPortSpecs(), nil, func(int) bool { return true })
	if err != nil {
		t.Fatalf("first Allocate failed: %v", err)
	}
	if first.GameTCP != 26900 || first.GameUDPStart != 26900 || first.GameUDPEnd != 26903 || first.TelnetTCP != 8081 {
		t.Fatalf("unexpected first allocation: %+v", first)
	}

	// Second instance must step past first instance AND skip busy TCP port 8082.
	second, err := Allocate(sevenDTDPortSpecs(), []config.PortsConfig{first}, func(p int) bool {
		return p != 8082
	})
	if err != nil {
		t.Fatalf("second Allocate failed: %v", err)
	}
	if second.GameTCP != 26905 || second.GameUDPStart != 26905 || second.GameUDPEnd != 26908 || second.TelnetTCP != 8083 {
		t.Fatalf("unexpected second allocation: %+v", second)
	}
}

func TestDefaultTCPProbeDetectsWildcardListener(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	if DefaultTCPProbe(port) {
		t.Fatalf("expected wildcard-bound port %d to be reported busy", port)
	}
}
