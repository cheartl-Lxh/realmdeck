package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/backup"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

type SnapshotItem struct {
	DirName  string          `json:"dir_name"`
	Size     int64           `json:"size_bytes"`
	Manifest backup.Manifest `json:"manifest"`
}

func (s *Server) instancePaths(id string) (yamlPath, saveRoot, bakRoot string, err error) {
	if err = config.ValidateInstanceID(id); err != nil {
		return "", "", "", err
	}
	instDir := filepath.Join(s.DataDir, "instances", id)
	return filepath.Join(instDir, config.InstanceFilename),
		filepath.Join(instDir, "saves"),
		filepath.Join(s.DataDir, "backups", id),
		nil
}

func (s *Server) handleSpace(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	rep, err := space.Inspect(s.DataDir, space.DefaultMinFreeBytes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleGetInstance(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	yamlPath, _, bakRoot, err := s.instancePaths(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	inst, err := config.LoadInstance(yamlPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "instance not found"})
		return
	}
	instDir := filepath.Dir(yamlPath)
	saveRoot := inst.ResolvedSaveDir(instDir)
	status, pid, _ := s.Store.GetInstanceStatus(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"instance":    inst,
		"server_dir":  inst.ResolvedServerDir(instDir),
		"save_dir":    saveRoot,
		"status":      status,
		"pid":         pid,
		"same_volume": backup.SameVolume(saveRoot, bakRoot),
	})
}

func (s *Server) handleUpdateInstance(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	yamlPath, _, _, err := s.instancePaths(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cur, err := config.LoadInstance(yamlPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "instance not found"})
		return
	}
	var req struct {
		DisplayName        *string           `json:"display_name"`
		GameWorld          *string           `json:"game_world"`
		GameName           *string           `json:"game_name"`
		Backup             *config.BackupCfg `json:"backup"`
		Guard              *config.GuardCfg  `json:"guard"`
		ServerKitURL       *string           `json:"serverkit_url"`
		ConfirmWorldChange bool              `json:"confirm_world_change"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	next := *cur
	if req.DisplayName != nil {
		next.DisplayName = *req.DisplayName
	}
	if req.GameWorld != nil {
		next.GameWorld = *req.GameWorld
	}
	if req.GameName != nil {
		next.GameName = *req.GameName
	}
	if req.Backup != nil {
		next.Backup = *req.Backup
	}
	if req.Guard != nil {
		next.Guard = *req.Guard
	}
	if req.ServerKitURL != nil {
		next.ServerKitURL = strings.TrimSpace(*req.ServerKitURL)
	}
	if err := next.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	worldChanged := (cur.GameWorld != "" && cur.GameWorld != next.GameWorld) ||
		(cur.GameName != "" && cur.GameName != next.GameName)
	if worldChanged && !req.ConfirmWorldChange {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "world_change_requires_confirmation",
			"old_world": cur.GameWorld,
			"new_world": next.GameWorld,
			"old_name":  cur.GameName,
			"new_name":  next.GameName,
		})
		return
	}
	warn, err := config.SaveInstance(yamlPath, &next)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.SyncInstanceIndex(&next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	summary := "updated"
	if warn != nil {
		summary = warn.String()
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "update_instance",
		Target: id, ParamsSummary: summary, Result: "ok",
	})
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) handleListSnapshots(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	_, _, bakRoot, err := s.instancePaths(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	entries, err := os.ReadDir(bakRoot)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, []SnapshotItem{})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var items []SnapshotItem
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(bakRoot, e.Name())
		archInfo, err := os.Stat(filepath.Join(dir, backup.ArchiveFilename))
		if err != nil {
			continue
		}
		mb, err := os.ReadFile(filepath.Join(dir, backup.ManifestFilename))
		if err != nil {
			continue
		}
		var m backup.Manifest
		if json.Unmarshal(mb, &m) != nil {
			continue
		}
		items = append(items, SnapshotItem{
			DirName:  e.Name(),
			Size:     archInfo.Size(),
			Manifest: m,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Manifest.CreatedAtUTC > items[j].Manifest.CreatedAtUTC
	})
	if items == nil {
		items = []SnapshotItem{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateSnapshot(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	yamlPath, _, bakRoot, err := s.instancePaths(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	inst, err := config.LoadInstance(yamlPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "instance not found"})
		return
	}
	instDir := filepath.Dir(yamlPath)
	saveRoot := inst.ResolvedSaveDir(instDir)
	rt := s.getRuntime(id)
	rt.mu.Lock()
	mgr := rt.mgr
	rt.mu.Unlock()
	trigger := "manual"
	if mgr != nil {
		if running, _ := mgr.Status(); running {
			// Hot backup: flush via adapter console controller before archiving (TC-03).
			if err := s.saveWorld(r.Context(), s.Adapters[inst.Game], inst, filepath.Dir(yamlPath)); err == nil {
				trigger = "manual_hot"
			}
		}
	}
	res, err := backup.CreateSnapshot(inst, saveRoot, bakRoot, trigger, s.now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_, _ = backup.Prune(bakRoot, inst.Backup.KeepCount)
	_ = s.Store.RecordSnapshot(id, res.Manifest.CreatedAtUTC, res.Dir, res.Size, res.Manifest.TriggerReason, res.Manifest.ModManifestHash)
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "create_snapshot",
		Target: id, ParamsSummary: filepath.Base(res.Dir) + " trigger=" + trigger, Result: "ok",
	})
	writeJSON(w, http.StatusCreated, SnapshotItem{
		DirName:  filepath.Base(res.Dir),
		Size:     res.Size,
		Manifest: res.Manifest,
	})
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	yamlPath, _, bakRoot, err := s.instancePaths(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	inst, err := config.LoadInstance(yamlPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "instance not found"})
		return
	}
	saveRoot := inst.ResolvedSaveDir(filepath.Dir(yamlPath))
	var req struct {
		DirName string `json:"dir_name"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rollback requires confirm=true"})
		return
	}
	if req.DirName == "" || filepath.Base(req.DirName) != req.DirName || strings.ContainsAny(req.DirName, `/\`) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid snapshot dir_name"})
		return
	}
	archivePath := filepath.Join(bakRoot, req.DirName, backup.ArchiveFilename)
	pre, err := backup.Restore(inst, archivePath, saveRoot, bakRoot, time.Now())
	if err != nil {
		_ = s.Store.AppendAudit(db.AuditEntry{
			Actor: sess.Username, Role: sess.Role, Action: "rollback",
			Target: id, ParamsSummary: req.DirName, Result: "error: " + err.Error(),
		})
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "rollback",
		Target: id, ParamsSummary: "from=" + req.DirName + " pre=" + filepath.Base(pre.Dir), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]string{
		"restored_from":      req.DirName,
		"prerollback_backup": filepath.Base(pre.Dir),
	})
}

func spaHandler(uiFS fs.FS) http.Handler {
	fileSrv := http.FileServer(http.FS(uiFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(r.URL.Path)), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if f, err := uiFS.Open(clean); err == nil {
			_ = f.Close()
			fileSrv.ServeHTTP(w, r)
			return
		}
		// SPA history fallback to index.html.
		data, err := fs.ReadFile(uiFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})
}
