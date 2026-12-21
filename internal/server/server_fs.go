package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

type dirEntryInfo struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func listWindowsDrives() []dirEntryInfo {
	var out []dirEntryInfo
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			out = append(out, dirEntryInfo{Name: string(c) + ":", Path: root})
		}
	}
	return out
}

func (s *Server) handleListDirs(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	raw := strings.TrimSpace(r.URL.Query().Get("path"))
	if raw == "" {
		if runtime.GOOS == "windows" {
			writeJSON(w, http.StatusOK, map[string]any{
				"path":       "",
				"parent":     "",
				"exists":     true,
				"dirs":       listWindowsDrives(),
				"free_bytes": uint64(0),
			})
			return
		}
		raw = "/"
	}
	clean := filepath.Clean(raw)
	if !filepath.IsAbs(clean) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "必须提供绝对路径"})
		return
	}
	parent := filepath.Dir(clean)
	if parent == clean {
		parent = ""
	}

	var freeBytes uint64
	if sp, err := space.Inspect(nearestExistingDir(clean), s.minFree()); err == nil {
		freeBytes = sp.FreeBytes
	}

	entries, err := os.ReadDir(clean)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{
				"path":       clean,
				"parent":     parent,
				"exists":     false,
				"dirs":       []dirEntryInfo{},
				"free_bytes": freeBytes,
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	dirs := make([]dirEntryInfo, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dirs = append(dirs, dirEntryInfo{
			Name: e.Name(),
			Path: filepath.Join(clean, e.Name()),
		})
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"path":       clean,
		"parent":     parent,
		"exists":     true,
		"dirs":       dirs,
		"free_bytes": freeBytes,
	})
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	clean := filepath.Clean(strings.TrimSpace(req.Path))
	if !filepath.IsAbs(clean) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "必须提供绝对路径"})
		return
	}
	if err := os.MkdirAll(clean, 0o750); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "创建目录失败：" + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": clean, "created": true})
}

func isSafeDeleteTarget(target, dataDir string) (bool, string) {
	clean := filepath.Clean(strings.TrimSpace(target))
	if clean == "" || !filepath.IsAbs(clean) {
		return false, "非绝对路径，已跳过"
	}
	if filepath.Dir(clean) == clean {
		return false, "禁止删除磁盘根目录"
	}
	var segs []string
	for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
		if seg != "" {
			segs = append(segs, seg)
		}
	}
	if len(segs) < 3 {
		return false, "路径层级过浅（至少需二级子目录），已拒绝删除"
	}
	cleanData := filepath.Clean(dataDir)
	if strings.EqualFold(clean, cleanData) || strings.EqualFold(clean, filepath.Join(cleanData, "instances")) {
		return false, "禁止删除 RealmDeck 核心数据目录"
	}
	return true, ""
}
