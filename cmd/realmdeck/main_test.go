package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/server"
)

func TestValidateBindAddr(t *testing.T) {
	if err := ValidateBindAddr("127.0.0.1:18080", false); err != nil {
		t.Fatalf("loopback IPv4 rejected: %v", err)
	}
	if err := ValidateBindAddr("[::1]:18080", false); err != nil {
		t.Fatalf("loopback IPv6 rejected: %v", err)
	}
	if err := ValidateBindAddr("localhost:18080", false); err != nil {
		t.Fatalf("localhost rejected: %v", err)
	}
	if err := ValidateBindAddr("0.0.0.0:18080", false); err == nil {
		t.Fatal("expected 0.0.0.0 to be refused without --allow-lan")
	}
	if err := ValidateBindAddr("0.0.0.0:18080", true); err != nil {
		t.Fatalf("expected 0.0.0.0 allowed with --allow-lan: %v", err)
	}
}

func TestInitAdminStatusAndHealth(t *testing.T) {
	dataDir := t.TempDir()
	var out bytes.Buffer
	if err := run([]string{"--data-dir", dataDir, "init-admin", "--username", "ops"}, strings.NewReader("strong-pass-123\n"), &out); err != nil {
		t.Fatalf("init-admin failed: %v", err)
	}
	if !strings.Contains(out.String(), `"ops" initialized`) {
		t.Fatalf("unexpected init output: %s", out.String())
	}

	out.Reset()
	if err := run([]string{"--data-dir", dataDir, "status"}, nil, &out); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !strings.Contains(out.String(), "users=1") || !strings.Contains(out.String(), "journal=wal") {
		t.Fatalf("unexpected status output: %s", out.String())
	}

	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	server.New(dataDir, "127.0.0.1:18080", version, st).Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health code=%d", rec.Code)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if payload["status"] != "ok" || payload["version"] != version {
		t.Fatalf("health payload=%v", payload)
	}
}

func TestCheckRegionCLIDryRunAndRepair(t *testing.T) {
	base := t.TempDir()
	regDir := filepath.Join(base, "Region")
	quarantine := filepath.Join(base, "quarantine")
	_ = os.MkdirAll(regDir, 0o750)

	buf := make([]byte, (sevendtd.FirstDataSec+1)*sevendtd.SectorSize)
	copy(buf[0:4], []byte{0xB4, 0x0E, 0x00, 0x00})
	binary.LittleEndian.PutUint32(buf[sevendtd.IndexTableOff:sevendtd.IndexTableOff+4], sevendtd.FirstDataSec|(1<<24))
	off := sevendtd.FirstDataSec * sevendtd.SectorSize
	copy(buf[off+16:off+20], sevendtd.ChunkTagTTC[:])
	_ = os.WriteFile(filepath.Join(regDir, "r.0.0.7rg"), buf, 0o640)

	var out bytes.Buffer
	if err := run([]string{"check-region", regDir}, nil, &out); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !strings.Contains(out.String(), "BAD r.0.0.7rg") || !strings.Contains(out.String(), "bad=1 repair=false") {
		t.Fatalf("unexpected dry-run output: %s", out.String())
	}

	out.Reset()
	if err := run([]string{"check-region", "--repair", "--quarantine-dir", quarantine, regDir}, nil, &out); err != nil {
		t.Fatalf("repair failed: %v", err)
	}
	if !strings.Contains(out.String(), "REPAIR r.0.0.7rg action=l1_repaired") {
		t.Fatalf("unexpected repair output: %s", out.String())
	}
}
