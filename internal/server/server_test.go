package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
)

func TestAuthAndCreateTwoInstancesAutoPorts(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	hash, _ := bcrypt.GenerateFromPassword([]byte("strong-pass-123"), bcrypt.MinCost)
	if err := st.UpsertUser("admin", string(hash), "admin"); err != nil {
		t.Fatal(err)
	}

	srv := New(dataDir, "127.0.0.1:18080", "0.2.0-m1a", st)
	srv.Probe = func(int) bool { return true }
	h := srv.Handler()

	// Protected endpoint must reject anonymous request.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/instances", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Login.
	loginBody := bytes.NewBufferString(`{"username":"admin","password":"strong-pass-123"}`)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", loginBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	create := func(id string) config.Instance {
		t.Helper()
		body := bytes.NewBufferString(`{"id":"` + id + `","game":"7dtd","game_world":"Redeker City","game_name":"MyRWG08"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/instances", body)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		r := httptest.NewRecorder()
		h.ServeHTTP(r, req)
		if r.Code != http.StatusCreated {
			t.Fatalf("create %s failed: %d %s", id, r.Code, r.Body.String())
		}
		var inst config.Instance
		if err := json.Unmarshal(r.Body.Bytes(), &inst); err != nil {
			t.Fatal(err)
		}
		return inst
	}

	a := create("7dtd-a")
	b := create("7dtd-b")
	if a.Ports.GameTCP == b.Ports.GameTCP || a.Ports.TelnetTCP == b.Ports.TelnetTCP {
		t.Fatalf("port collision between instances: a=%+v b=%+v", a.Ports, b.Ports)
	}
	// instance.yaml must exist on disk.
	if _, err := config.LoadInstance(filepath.Join(dataDir, "instances", "7dtd-a", config.InstanceFilename)); err != nil {
		t.Fatalf("missing instance.yaml: %v", err)
	}
	// Audit log must record login + two create_instance actions.
	audits, err := st.ListAudit(10)
	if err != nil || len(audits) != 3 {
		t.Fatalf("expected 3 audit entries, got %+v err=%v", audits, err)
	}
}
