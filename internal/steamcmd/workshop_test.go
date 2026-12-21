package steamcmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestParseWorkshopRef(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"2824688072", "2824688072", true},
		{"https://steamcommunity.com/sharedfiles/filedetails/?id=2824688072", "2824688072", true},
		{"steamcommunity.com/sharedfiles/filedetails/?id=2563309347&searchtext=magic", "2563309347", true},
		{"not-an-id", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := ParseWorkshopRef(tc.in)
		if (err == nil) != tc.ok {
			t.Fatalf("ParseWorkshopRef(%q) err=%v wantOK=%v", tc.in, err, tc.ok)
		}
		if tc.ok && got != tc.want {
			t.Fatalf("ParseWorkshopRef(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveWorkshopTargetSingleAndCollection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.URL.Path {
		case "/ISteamRemoteStorage/GetCollectionDetails/v1/":
			id := r.FormValue("publishedfileids[0]")
			if id == "999000111" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"response": map[string]any{
						"collectiondetails": []map[string]any{{
							"publishedfileid": "999000111",
							"result":          1,
							"children": []map[string]any{
								{"publishedfileid": "2824688072", "filetype": 0},
								{"publishedfileid": "2563309347", "filetype": 0},
							},
						}},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": map[string]any{
					"collectiondetails": []map[string]any{{
						"publishedfileid": id,
						"result":          9,
					}},
				},
			})
		case "/ISteamRemoteStorage/GetPublishedFileDetails/v1/":
			var list []map[string]any
			for i := 0; i < 10; i++ {
				id := r.FormValue("publishedfileids[" + string(rune('0'+i)) + "]")
				if id == "" {
					break
				}
				switch id {
				case "999000111":
					list = append(list, map[string]any{"publishedfileid": id, "result": 1, "consumer_app_id": 1281930, "title": "My Calamity Pack"})
				case "2824688072":
					list = append(list, map[string]any{"publishedfileid": id, "result": 1, "consumer_app_id": 1281930, "title": "Calamity Mod", "file_size": "404391973"})
				case "2563309347":
					list = append(list, map[string]any{"publishedfileid": id, "result": 1, "consumer_app_id": 1281930, "title": "Magic Storage", "file_size": "3200000"})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"publishedfiledetails": list}})
		}
	}))
	defer srv.Close()

	colRes, err := ResolveWorkshopTarget(context.Background(), srv.Client(), srv.URL, "1281930", "https://steamcommunity.com/sharedfiles/filedetails/?id=999000111")
	if err != nil {
		t.Fatalf("resolve collection failed: %v", err)
	}
	if colRes.Kind != "collection" || colRes.Title != "My Calamity Pack" || len(colRes.Items) != 2 || colRes.TotalSize != 407591973 {
		t.Fatalf("unexpected collection resolve: %+v", colRes)
	}

	singleRes, err := ResolveWorkshopTarget(context.Background(), srv.Client(), srv.URL, "1281930", "2824688072")
	if err != nil {
		t.Fatalf("resolve single item failed: %v", err)
	}
	if singleRes.Kind != "item" || len(singleRes.Items) != 1 || singleRes.Items[0].Title != "Calamity Mod" {
		t.Fatalf("unexpected single resolve: %+v", singleRes)
	}
}

func TestFindBestTModInWorkshopDir(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{
		"2023.8/CalamityMod.tmod",
		"2024.10/CalamityMod.tmod",
		"2024.9/CalamityMod.tmod",
	} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("TMOD"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	best, err := FindBestTModInWorkshopDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(filepath.Dir(best)) != "2024.10" {
		t.Fatalf("expected 2024.10 to win, got %s", best)
	}
}
