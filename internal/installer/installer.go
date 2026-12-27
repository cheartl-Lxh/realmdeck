package installer

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const maxArchiveFileBytes int64 = 1 << 30 // 1 GiB per file safety cap

// DownloadFile streams urlStr to dst atomically and reports 0..100 progress when Content-Length is known.
func DownloadFile(ctx context.Context, client *http.Client, urlStr, dst string, onProgress func(pct int)) error {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return fmt.Errorf("build download request: %w", err)
	}
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", urlStr, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", urlStr, resp.StatusCode)
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".dl-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	var written int64
	lastPct := -1
	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				_ = tmp.Close()
				return werr
			}
			written += int64(n)
			if onProgress != nil && resp.ContentLength > 0 {
				pct := int(written * 100 / resp.ContentLength)
				if pct > 100 {
					pct = 100
				}
				if pct != lastPct {
					lastPct = pct
					onProgress(pct)
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = tmp.Close()
			return rerr
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ExtractZipSafe extracts zipPath into dstDir while rejecting traversal, absolute paths, and symlinks.
func ExtractZipSafe(zipPath, dstDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	defer func() { _ = zr.Close() }()

	if err := os.MkdirAll(dstDir, 0o750); err != nil {
		return err
	}
	for _, zf := range zr.File {
		if zf.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("zip entry %q is a symlink (rejected)", zf.Name)
		}
		entryName := zf.Name
		if zf.NonUTF8 && !utf8.ValidString(entryName) {
			if decoded, decErr := simplifiedchinese.GBK.NewDecoder().String(entryName); decErr == nil && utf8.ValidString(decoded) {
				entryName = decoded
			}
		}
		target, err := safeJoin(dstDir, entryName)
		if err != nil {
			return err
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		perm := zf.Mode().Perm()
		if perm == 0 {
			perm = 0o640
		}
		err = writeStreamLimited(target, rc, perm)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// ExtractTarGzSafe extracts a .tar.gz archive into dstDir safely.
func ExtractTarGzSafe(tgzPath, dstDir string) error {
	f, err := os.Open(tgzPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip %s: %w", tgzPath, err)
	}
	defer func() { _ = gz.Close() }()
	return extractTarStream(gz, dstDir)
}

// ExtractTarSafe extracts an uncompressed .tar archive into dstDir safely.
func ExtractTarSafe(tarPath, dstDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return extractTarStream(f, dstDir)
}

func extractTarStream(r io.Reader, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o750); err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		target, err := safeJoin(dstDir, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			perm := os.FileMode(hdr.Mode) & 0o777
			if perm == 0 {
				perm = 0o640
			}
			if err := writeStreamLimited(target, tr, perm); err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("tar entry %q is a link (rejected)", hdr.Name)
		}
	}
	return nil
}

// CopyDirSafe copies regular files from srcDir to dstDir, skipping existing save/log subtrees.
func CopyDirSafe(srcDir, dstDir string, skipTopDirs map[string]bool) error {
	srcClean := filepath.Clean(srcDir)
	dstClean := filepath.Clean(dstDir)
	if srcClean == dstClean {
		return nil
	}
	return filepath.WalkDir(srcClean, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcClean, p)
		if err != nil || rel == "." {
			return err
		}
		top := strings.ToLower(strings.Split(filepath.ToSlash(rel), "/")[0])
		if d.IsDir() && skipTopDirs[top] {
			return fs.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		target := filepath.Join(dstClean, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		info, err := d.Info()
		if err != nil {
			return err
		}
		return writeStreamLimited(target, in, info.Mode().Perm())
	})
}

func safeJoin(dstDir, entry string) (string, error) {
	norm := strings.ReplaceAll(entry, `\`, `/`)
	if norm == "" || strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return "", fmt.Errorf("archive entry uses absolute path: %q", entry)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("archive entry contains traversal: %q", entry)
		}
	}
	target := filepath.Join(dstDir, filepath.FromSlash(norm))
	cleanDst := filepath.Clean(dstDir) + string(os.PathSeparator)
	cleanTarget := filepath.Clean(target)
	if cleanTarget != filepath.Clean(dstDir) && !strings.HasPrefix(cleanTarget+string(os.PathSeparator), cleanDst) {
		return "", fmt.Errorf("archive entry escapes target dir: %q", entry)
	}
	return target, nil
}

func writeStreamLimited(target string, r io.Reader, perm os.FileMode) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(r, maxArchiveFileBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if n > maxArchiveFileBytes {
		_ = os.Remove(target)
		return fmt.Errorf("entry %s exceeds max file size", filepath.Base(target))
	}
	return closeErr
}
