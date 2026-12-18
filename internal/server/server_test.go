package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/crypto/bcrypt"

	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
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

	srv := New(dataDir, "127.0.0.1:18080", "0.2.0-m1a", st, sevendtd.NewAdapter())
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

func TestSpaceWorldGuardSnapshotRollbackAndSPA(t *testing.T) {
	dataDir := t.TempDir()
	st, err := db.Open(filepath.Join(dataDir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	hash, _ := bcrypt.GenerateFromPassword([]byte("strong-pass-123"), bcrypt.MinCost)
	_ = st.UpsertUser("admin", string(hash), "admin")

	srv := New(dataDir, "127.0.0.1:18080", "0.3.0-m1a", st, sevendtd.NewAdapter())
	srv.Probe = func(int) bool { return true }
	srv.UIFS = fstest.MapFS{"index.html": {Data: []byte("<html>RealmDeck</html>")}}
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"strong-pass-123"}`)))
	cookies := rec.Result().Cookies()
	do := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
		for _, c := range cookies {
			req.AddCookie(c)
		}
		r := httptest.NewRecorder()
		h.ServeHTTP(r, req)
		return r
	}

	if r := do(http.MethodGet, "/api/space", ""); r.Code != http.StatusOK {
		t.Fatalf("GET /api/space failed: %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodPost, "/api/instances", `{"id":"s1","game":"7dtd","game_world":"Redeker City","game_name":"MyRWG08"}`); r.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", r.Code, r.Body.String())
	}

	// Changing GameName without confirm_world_change must return 409.
	if r := do(http.MethodPut, "/api/instances/s1", `{"game_name":"MyRWG09"}`); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on unconfirmed world change, got %d %s", r.Code, r.Body.String())
	}
	if r := do(http.MethodPut, "/api/instances/s1", `{"game_name":"MyRWG09","confirm_world_change":true}`); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on confirmed world change, got %d %s", r.Code, r.Body.String())
	}

	// Seed save file -> snapshot -> mutate -> rollback.
	saveFile := filepath.Join(dataDir, "instances", "s1", "saves", "Redeker City", "MyRWG09", "main.ttw")
	_ = os.MkdirAll(filepath.Dir(saveFile), 0o750)
	_ = os.WriteFile(saveFile, []byte("clean"), 0o640)

	snapRes := do(http.MethodPost, "/api/instances/s1/snapshots", "")
	if snapRes.Code != http.StatusCreated {
		t.Fatalf("snapshot failed: %d %s", snapRes.Code, snapRes.Body.String())
	}
	var snap SnapshotItem
	_ = json.Unmarshal(snapRes.Body.Bytes(), &snap)

	_ = os.WriteFile(saveFile, []byte("dirty"), 0o640)
	if r := do(http.MethodPost, "/api/instances/s1/rollback", `{"dir_name":"`+snap.DirName+`","confirm":false}`); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when confirm=false, got %d", r.Code)
	}
	if r := do(http.MethodPost, "/api/instances/s1/rollback", `{"dir_name":"../evil","confirm":true}`); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on path traversal dir_name, got %d", r.Code)
	}
	if r := do(http.MethodPost, "/api/instances/s1/rollback", `{"dir_name":"`+snap.DirName+`","confirm":true}`); r.Code != http.StatusOK {
		t.Fatalf("rollback failed: %d %s", r.Code, r.Body.String())
	}
	after, _ := os.ReadFile(saveFile)
	if string(after) != "clean" {
		t.Fatalf("rollback did not restore save: %q", string(after))
	}

	// SPA fallback serves index.html for non-/api/ routes.
	spa := do(http.MethodGet, "/instances/s1", "")
	if spa.Code != http.StatusOK || !strings.Contains(spa.Body.String(), "RealmDeck") {
		t.Fatalf("SPA fallback failed: %d %s", spa.Code, spa.Body.String())
	}
}
