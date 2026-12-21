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

type volumeSpace struct {
	Label      string   `json:"label"`
	Path       string   `json:"path"`
	FreeBytes  uint64   `json:"free_bytes"`
	TotalBytes uint64   `json:"total_bytes"`
	LowSpace   bool     `json:"low_space"`
	Instances  []string `json:"instances"`
}

func volumeKey(p string) string {
	abs, err := filepath.Abs(p)
	if err == nil {
		p = abs
	}
	if vol := filepath.VolumeName(p); vol != "" {
		return strings.ToUpper(vol) + `\`
	}
	return "/"
}

func (s *Server) handleSpace(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	rep, err := space.Inspect(s.DataDir, space.DefaultMinFreeBytes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	vols := map[string]*volumeSpace{}
	addVol := func(p, label string) {
		key := volumeKey(p)
		v, ok := vols[key]
		if !ok {
			vr, rErr := space.Inspect(nearestExistingDir(p), space.DefaultMinFreeBytes)
			if rErr != nil {
				return
			}
			v = &volumeSpace{
				Label:      strings.TrimSuffix(key, `\`),
				Path:       key,
				FreeBytes:  vr.FreeBytes,
				TotalBytes: vr.TotalBytes,
				LowSpace:   vr.LowSpace,
			}
			if v.Label == "" {
				v.Label = "/"
			}
			vols[key] = v
		}
		for _, ex := range v.Instances {
			if ex == label {
				return
			}
		}
		v.Instances = append(v.Instances, label)
	}
	addVol(s.DataDir, "主程序")
	if list, lErr := s.Store.ListInstances(); lErr == nil {
		for _, it := range list {
			yp := filepath.Join(s.DataDir, "instances", it.ID, config.InstanceFilename)
			if inst, err := config.LoadInstance(yp); err == nil {
				instDir := filepath.Dir(yp)
				addVol(inst.ResolvedServerDir(instDir), it.ID)
				addVol(inst.ResolvedSaveDir(instDir), it.ID)
			}
		}
	}
	volList := make([]volumeSpace, 0, len(vols))
	for _, v := range vols {
		volList = append(volList, *v)
	}
	sort.Slice(volList, func(i, j int) bool { return volList[i].Path < volList[j].Path })

	writeJSON(w, http.StatusOK, map[string]any{
		"data_dir":       rep.DataDir,
		"total_bytes":    rep.TotalBytes,
		"free_bytes":     rep.FreeBytes,
		"min_free_bytes": rep.MinFreeBytes,
		"low_space":      rep.LowSpace,
		"breakdown":      rep.Breakdown,
		"volumes":        volList,
	})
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

func (s *Server) handleDeleteInstance(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	if r.URL.Query().Get("confirm") != "true" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "deletion requires ?confirm=true"})
		return
	}
	yamlPath, _, bakRoot, err := s.instancePaths(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	instDir := filepath.Dir(yamlPath)
	inst, yamlLoadErr := config.LoadInstance(yamlPath)
	status, pid, dbErr := s.Store.GetInstanceStatus(id)
	if yamlLoadErr != nil && dbErr != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "instance not found"})
		return
	}

	rt := s.getRuntime(id)
	rt.mu.Lock()
	running := rt.starting
	if !running && rt.mgr != nil {
		running, _ = rt.mgr.Status()
	}
	rt.mu.Unlock()
	if running || status == "running" || status == "starting" || pid > 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "请先停止运行中的实例再删除"})
		return
	}
	if s.isInstalling(id) || s.isWorkshopInstalling(id) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "当前实例有正在进行的下载/安装任务，请等待完成后再删除"})
		return
	}

	deleteServerFiles := r.URL.Query().Get("delete_server_files") == "true"
	deleteBackups := r.URL.Query().Get("delete_backups") == "true"
	var deletedPaths []string
	var skippedPaths []string

	if deleteServerFiles && inst != nil {
		others, _ := s.Store.ListInstances()
		usedDirs := map[string]bool{}
		for _, o := range others {
			if o.ID == id {
				continue
			}
			oy := filepath.Join(s.DataDir, "instances", o.ID, config.InstanceFilename)
			if oi, err := config.LoadInstance(oy); err == nil {
				od := filepath.Dir(oy)
				usedDirs[strings.ToLower(filepath.Clean(oi.ResolvedServerDir(od)))] = true
				usedDirs[strings.ToLower(filepath.Clean(oi.ResolvedSaveDir(od)))] = true
			}
		}
		for _, p := range []string{inst.ResolvedServerDir(instDir), inst.ResolvedSaveDir(instDir)} {
			clean := filepath.Clean(p)
			// Inside instDir will be removed by os.RemoveAll(instDir) anyway.
			if strings.HasPrefix(strings.ToLower(clean), strings.ToLower(filepath.Clean(instDir))+string(filepath.Separator)) {
				continue
			}
			if usedDirs[strings.ToLower(clean)] {
				skippedPaths = append(skippedPaths, clean+"（仍被其他实例使用）")
				continue
			}
			if ok, reason := isSafeDeleteTarget(clean, s.DataDir); !ok {
				skippedPaths = append(skippedPaths, clean+"（"+reason+"）")
				continue
			}
			if err := os.RemoveAll(clean); err != nil {
				skippedPaths = append(skippedPaths, clean+"（删除失败: "+err.Error()+"）")
			} else {
				deletedPaths = append(deletedPaths, clean)
			}
		}
	}

	if err := os.RemoveAll(instDir); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	deletedPaths = append(deletedPaths, instDir)
	if deleteBackups {
		_ = os.RemoveAll(bakRoot)
		deletedPaths = append(deletedPaths, bakRoot)
	}
	if err := s.Store.DeleteInstance(id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	s.rtMu.Lock()
	delete(s.runtimes, id)
	s.rtMu.Unlock()
	s.installMu.Lock()
	delete(s.installMsg, id)
	s.installMu.Unlock()
	s.workshopMu.Lock()
	delete(s.workshopMsg, id)
	s.workshopMu.Unlock()

	params := "delete_backups=" + boolStr(deleteBackups) + " delete_server_files=" + boolStr(deleteServerFiles)
	if len(deletedPaths) > 0 {
		params += " deleted=" + strings.Join(deletedPaths, ",")
	}
	if len(skippedPaths) > 0 {
		params += " skipped=" + strings.Join(skippedPaths, ",")
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "delete_instance",
		Target: id, ParamsSummary: params, Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "deleted",
		"id":      id,
		"deleted": deletedPaths,
		"skipped": skippedPaths,
	})
}

func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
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
