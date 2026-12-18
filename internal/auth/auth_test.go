package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSessionLifecycleAndExpiry(t *testing.T) {
	mgr := NewManager(5 * time.Second)
	tok, exp, err := mgr.Create("admin", "admin")
	if err != nil || tok == "" {
		t.Fatalf("Create failed: err=%v tok=%q", err, tok)
	}

	rec := httptest.NewRecorder()
	mgr.SetCookie(rec, tok, exp)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range rec.Result().Cookies() {
		if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
			t.Fatalf("cookie flags insecure: %+v", c)
		}
		req.AddCookie(c)
	}

	sess, gotTok, ok := mgr.FromRequest(req)
	if !ok || gotTok != tok || sess.Username != "admin" {
		t.Fatalf("FromRequest mismatch: ok=%v sess=%+v", ok, sess)
	}

	mgr.Delete(tok)
	if _, ok := mgr.Get(tok); ok {
		t.Fatal("deleted session should be invalid")
	}

	shortMgr := NewManager(25 * time.Millisecond)
	tok2, _, _ := shortMgr.Create("admin", "admin")
	time.Sleep(60 * time.Millisecond)
	if _, ok := shortMgr.Get(tok2); ok {
		t.Fatal("expired session should be rejected")
	}
}
