package players

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectServerKitAndFetchInventory(t *testing.T) {
	instDir := t.TempDir()
	d0 := DetectServerKit(instDir, "")
	if d0.InventoryAvailable || d0.ServerKitInstalled {
		t.Fatalf("expected absent ServerKit, got %+v", d0)
	}

	_ = os.MkdirAll(filepath.Join(instDir, "mods", "ServerKit"), 0o750)
	_ = os.WriteFile(filepath.Join(instDir, "mods", "ServerKit", "ModInfo.xml"), []byte(`<xml><Name value="ServerKit"/></xml>`), 0o640)
	d1 := DetectServerKit(instDir, "http://127.0.0.1:9999")
	if !d1.ServerKitInstalled || d1.InventoryAvailable {
		t.Fatalf("expected Harmony prerequisite warning, got %+v", d1)
	}

	_ = os.MkdirAll(filepath.Join(instDir, "mods", "0_TFP_Harmony"), 0o750)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/players/171/inventory" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"belt":[{"item_id":"gunHandgunT1Pistol","count":1}],"bag":[],"equipment":[]}`))
	}))
	defer ts.Close()

	d2 := DetectServerKit(instDir, ts.URL)
	if !d2.InventoryAvailable {
		t.Fatalf("expected inventory available, got %+v", d2)
	}
	inv, err := FetchInventory(context.Background(), ts.URL, "171")
	if err != nil || len(inv.Belt) != 1 || inv.Belt[0].ItemID != "gunHandgunT1Pistol" {
		t.Fatalf("FetchInventory mismatch: inv=%+v err=%v", inv, err)
	}
}
