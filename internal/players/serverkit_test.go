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

func TestReadServerKitAppSettingsAndOAuthInventory(t *testing.T) {
	instDir := t.TempDir()
	cfgDir := filepath.Join(instDir, "mods", "SdtdServerKit", "Config")
	if err := os.MkdirAll(cfgDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "appsettings.json"), []byte(`{"WebUrl":"http://*:8890","UserName":"op","Password":"secret"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	wu, u, p := ReadServerKitAppSettings(instDir, filepath.Join(instDir, "server"))
	if wu != "http://*:8890" || u != "op" || p != "secret" {
		t.Fatalf("unexpected appsettings: %q %q %q", wu, u, p)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/oauth/token":
			if err := r.ParseForm(); err != nil || r.FormValue("username") != "op" || r.FormValue("password") != "secret" {
				http.Error(w, "bad creds", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"jwt-demo","token_type":"bearer","expires_in":7200}`))
		case "/api/Inventories/Steam_76561198000000001":
			if r.Header.Get("Authorization") != "Bearer jwt-demo" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{
				"Bag":[{"ItemName":"ammo9mmBulletBall","LocalizationName":"9毫米子弹","Count":50,"Quality":0}],
				"Belt":[{"ItemName":"gunHandgunT1Pistol","LocalizationName":"手枪","Count":1,"Quality":6,"QualityColor":"A020F0"}],
				"Equipment":[{"ItemName":"armorPrimitiveOutfit","LocalizationName":"原始服装","Count":1,"Quality":3}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	inv, err := FetchInventoryWithAuth(context.Background(), ts.URL, u, p, "Steam_76561198000000001")
	if err != nil {
		t.Fatalf("FetchInventoryWithAuth failed: %v", err)
	}
	if len(inv.Bag) != 1 || inv.Bag[0].Name != "9毫米子弹" || inv.Bag[0].Count != 50 {
		t.Fatalf("unexpected bag: %+v", inv.Bag)
	}
	if len(inv.Belt) != 1 || inv.Belt[0].Quality != 6 || inv.Belt[0].QualityColor != "A020F0" {
		t.Fatalf("unexpected belt: %+v", inv.Belt)
	}
	if len(inv.Equipment) != 1 || inv.Equipment[0].ItemID != "armorPrimitiveOutfit" {
		t.Fatalf("unexpected equipment: %+v", inv.Equipment)
	}
}
