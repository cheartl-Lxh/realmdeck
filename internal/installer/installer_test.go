package installer

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDownloadAndExtractArchivesSafe(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, _ := zw.Create("bin/tool.txt")
	_, _ = w.Write([]byte("hello-zip"))
	_ = zw.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Length", strconv.Itoa(zipBuf.Len()))
		_, _ = rw.Write(zipBuf.Bytes())
	}))
	defer srv.Close()

	dir := t.TempDir()
	dlZip := filepath.Join(dir, "dl.zip")
	gotPct := 0
	if err := DownloadFile(context.Background(), srv.Client(), srv.URL, dlZip, func(pct int) { gotPct = pct }); err != nil {
		t.Fatalf("DownloadFile failed: %v", err)
	}
	if gotPct != 100 {
		t.Fatalf("expected 100%% progress, got %d", gotPct)
	}
	extDir := filepath.Join(dir, "out")
	if err := ExtractZipSafe(dlZip, extDir); err != nil {
		t.Fatalf("ExtractZipSafe failed: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(extDir, "bin", "tool.txt")); string(raw) != "hello-zip" {
		t.Fatalf("unexpected extracted content: %q", string(raw))
	}

	// Traversal zip entry must be rejected.
	var badZip bytes.Buffer
	bzw := zip.NewWriter(&badZip)
	bw, _ := bzw.Create("../escape.txt")
	_, _ = bw.Write([]byte("bad"))
	_ = bzw.Close()
	badPath := filepath.Join(dir, "bad.zip")
	_ = os.WriteFile(badPath, badZip.Bytes(), 0o640)
	if err := ExtractZipSafe(badPath, extDir); err == nil || !strings.Contains(err.Error(), "traversal") {
		t.Fatalf("expected traversal rejection, got %v", err)
	}

	// Tar.gz extraction and traversal rejection.
	var tgzBuf bytes.Buffer
	gw := gzip.NewWriter(&tgzBuf)
	tw := tar.NewWriter(gw)
	payload := []byte("tar-ok")
	_ = tw.WriteHeader(&tar.Header{Name: "sub/run.sh", Mode: 0o750, Size: int64(len(payload)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(payload)
	_ = tw.Close()
	_ = gw.Close()
	tgzPath := filepath.Join(dir, "ok.tar.gz")
	_ = os.WriteFile(tgzPath, tgzBuf.Bytes(), 0o640)
	if err := ExtractTarGzSafe(tgzPath, filepath.Join(dir, "tarout")); err != nil {
		t.Fatalf("ExtractTarGzSafe failed: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "tarout", "sub", "run.sh")); string(raw) != "tar-ok" {
		t.Fatalf("unexpected tar.gz content: %q", string(raw))
	}

	// CopyDirSafe skips saves & logs.
	src := filepath.Join(dir, "src")
	_ = os.MkdirAll(filepath.Join(src, "Saves"), 0o750)
	_ = os.WriteFile(filepath.Join(src, "Saves", "world.dat"), []byte("skip"), 0o640)
	_ = os.WriteFile(filepath.Join(src, "Server.exe"), []byte("bin"), 0o640)
	dst := filepath.Join(dir, "dst")
	if err := CopyDirSafe(src, dst, map[string]bool{"saves": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "Server.exe")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "Saves", "world.dat")); !os.IsNotExist(err) {
		t.Fatalf("expected Saves to be skipped")
	}
}
