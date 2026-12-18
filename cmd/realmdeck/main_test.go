package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	newMux("127.0.0.1:18080").ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health code=%d", rec.Code)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if payload["status"] != "ok" {
		t.Fatalf("health payload=%v", payload)
	}
}
