package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

func (s *Server) setInstallMsg(id, msg string) {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if s.installMsg == nil {
		s.installMsg = map[string]string{}
	}
	s.installMsg[id] = msg
}

func (s *Server) getInstallMsg(id string) string {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	return s.installMsg[id]
}

func (s *Server) tryBeginInstall(id string) bool {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if s.installActive == nil {
		s.installActive = map[string]bool{}
	}
	if s.installActive[id] {
		return false
	}
	s.installActive[id] = true
	return true
}

func (s *Server) endInstall(id string) {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	delete(s.installActive, id)
}

func (s *Server) isInstalling(id string) bool {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	return s.installActive[id]
}

func (s *Server) handleAdapterVersions(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	ad, ok := s.Adapters[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unsupported game adapter"})
		return
	}
	if si, ok := ad.(adapter.ServerInstaller); ok {
		if list, err := si.ListVersions(r.Context()); err == nil && len(list) > 0 {
			writeJSON(w, http.StatusOK, list)
			return
		}
	}
	writeJSON(w, http.StatusOK, ad.Spec().Setup.Versions)
}

func nearestExistingDir(p string) string {
	cur := filepath.Clean(p)
	for {
		if st, err := os.Stat(cur); err == nil && st.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		cur = parent
	}
}

func (s *Server) handleInstallStatus(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	status := adapter.InstallStatus{Installed: true, Message: "该适配器无需独立下载"}
	if si, ok := ad.(adapter.ServerInstaller); ok {
		status = si.CheckInstalled(inst, instDir)
	}
	serverDir := inst.ResolvedServerDir(instDir)
	saveDir := inst.ResolvedSaveDir(instDir)
	var freeBytes uint64
	if sp, err := space.Inspect(nearestExistingDir(serverDir), s.minFree()); err == nil {
		freeBytes = sp.FreeBytes
	}
	job, _ := s.Store.GetLatestJob(id, "install")
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                status,
		"installing":            s.isInstalling(id),
		"message":               s.getInstallMsg(id),
		"job":                   job,
		"server_dir":            serverDir,
		"save_dir":              saveDir,
		"server_dir_raw":        inst.ServerDir,
		"server_dir_free_bytes": freeBytes,
	})
}

func (s *Server) handleStartInstall(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, ad, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	si, ok := ad.(adapter.ServerInstaller)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "adapter does not support server installation"})
		return
	}

	var req struct {
		Source    string `json:"source"` // auto | local | link
		Version   string `json:"version"`
		LocalDir  string `json:"local_dir"`
		ServerDir string `json:"server_dir"`
		SteamUser string `json:"steam_user"`
		SteamPass string `json:"steam_pass"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if req.Source == "" {
		req.Source = "auto"
	}
	if req.Source != "auto" && req.Source != "local" && req.Source != "link" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source must be auto, local, or link"})
		return
	}
	if (req.Source == "local" || req.Source == "link") && strings.TrimSpace(req.LocalDir) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "local_dir is required for local import or link"})
		return
	}

	rt := s.getRuntime(id)
	rt.mu.Lock()
	running := rt.starting
	if !running && rt.mgr != nil {
		running, _ = rt.mgr.Status()
	}
	rt.mu.Unlock()
	if running {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "stop instance before installing or replacing server files"})
		return
	}

	next := *inst
	if ver := strings.TrimSpace(req.Version); ver != "" {
		next.Version = ver
	}
	if req.Source == "link" {
		cleanLocal := filepath.Clean(strings.TrimSpace(req.LocalDir))
		if !filepath.IsAbs(cleanLocal) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "关联已有目录必须填写绝对路径"})
			return
		}
		next.ServerDir = cleanLocal
	} else if sd := strings.TrimSpace(req.ServerDir); sd != "" {
		next.ServerDir = sd
	}
	if err := next.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	if req.Source != "link" {
		targetDir := next.ResolvedServerDir(instDir)
		if err := os.MkdirAll(targetDir, 0o750); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无法自动创建安装目录：" + err.Error()})
			return
		}
		targetCheck := nearestExistingDir(targetDir)
		if err := space.EnsureCanStart(targetCheck, s.minFree()); err != nil {
			writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": err.Error()})
			return
		}
		if err := space.EnsureCanStart(s.DataDir, s.minFree()); err != nil {
			writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": err.Error()})
			return
		}
	}
	if !s.tryBeginInstall(id) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "an install job is already running for this instance"})
		return
	}

	if next.Version != inst.Version || next.ServerDir != inst.ServerDir {
		if _, err := config.SaveInstance(yamlPath, &next); err != nil {
			s.endInstall(id)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		_ = s.Store.SyncInstanceIndex(&next)
		inst = &next
	}

	jobID, err := s.Store.StartJob(id, "install")
	if err != nil {
		s.endInstall(id)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.setInstallMsg(id, "任务已启动…")

	opts := adapter.InstallOptions{
		Source:    req.Source,
		Version:   inst.Version,
		LocalDir:  strings.TrimSpace(req.LocalDir),
		ServerDir: inst.ResolvedServerDir(instDir),
		DataDir:   s.DataDir,
		SteamUser: strings.TrimSpace(req.SteamUser),
		SteamPass: req.SteamPass,
	}

	// Never log Steam credentials in audit logs.
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "install_server",
		Target: id, ParamsSummary: fmt.Sprintf("source=%s version=%s dir=%s", opts.Source, opts.Version, opts.ServerDir), Result: "started",
	})
	_ = s.Store.AppendEvent(db.EventEntry{
		InstanceID: id, EventType: "server_install_started",
		Message: fmt.Sprintf("开始安装服务端：source=%s version=%s dir=%s", opts.Source, opts.Version, opts.ServerDir), Result: "ok",
	})

	go func() {
		defer s.endInstall(id)
		instCopy := *inst
		err := si.InstallServer(context.Background(), &instCopy, instDir, opts, func(pct int, msg string) {
			if msg != "" {
				s.setInstallMsg(id, msg)
			}
			_ = s.Store.UpdateJobProgress(jobID, pct)
		})
		if err != nil {
			s.setInstallMsg(id, err.Error())
			_ = s.Store.FinishJob(jobID, "failed", err.Error())
			_ = s.Store.AppendEvent(db.EventEntry{
				InstanceID: id, EventType: "server_install_failed", Message: err.Error(), Result: "error",
			})
			return
		}
		s.setInstallMsg(id, "服务端就绪")
		_ = s.Store.FinishJob(jobID, "succeeded", "")
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "server_installed",
			Message: fmt.Sprintf("source=%s version=%s", opts.Source, opts.Version), Result: "ok",
		})
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id":     jobID,
		"status":     "running",
		"version":    opts.Version,
		"server_dir": inst.ResolvedServerDir(instDir),
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	values := map[string]string{
		"game_world":          inst.GameWorld,
		"game_name":           inst.GameName,
		"save_dir":            inst.SaveDir,
		"memory_threshold_mb": strconv.Itoa(inst.Guard.MemoryThresholdMB),
	}
	if sc, ok := ad.(adapter.SettingsConfigurator); ok {
		if read, err := sc.ReadSettings(inst, instDir); err == nil {
			for k, v := range read {
				values[k] = v
			}
		}
	}
	// Never return secret fields in settings responses.
	for _, f := range append(append([]adapter.FieldSpec{}, ad.Spec().Setup.WorldFields...), ad.Spec().Setup.ServerFields...) {
		if f.Secret {
			delete(values, f.Key)
		}
	}
	saveRoot := inst.ResolvedSaveDir(instDir)
	schema := ad.Spec().Setup
	var availableWorlds []adapter.FieldOption
	if wl, ok := ad.(adapter.WorldLister); ok {
		availableWorlds = wl.ListWorlds(inst, instDir)
		if len(schema.WorldFields) > 0 {
			wf := make([]adapter.FieldSpec, len(schema.WorldFields))
			copy(wf, schema.WorldFields)
			for i := range wf {
				if wf[i].Key == "game_world" {
					wf[i].Options = availableWorlds
				}
			}
			schema.WorldFields = wf
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"schema":           schema,
		"available_worlds": availableWorlds,
		"ports":            inst.Ports,
		"values":           values,
		"version":          inst.Version,
		"server_dir":       inst.ResolvedServerDir(instDir),
		"save_dir":         saveRoot,
		"instance":         inst,
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	cur, ad, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	var req struct {
		Values             map[string]string `json:"values"`
		ConfirmWorldChange bool              `json:"confirm_world_change"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if req.Values == nil {
		req.Values = map[string]string{}
	}

	next := *cur
	if v, exists := req.Values["game_world"]; exists {
		next.GameWorld = strings.TrimSpace(v)
	}
	if v, exists := req.Values["game_name"]; exists {
		next.GameName = strings.TrimSpace(v)
	}
	if v := strings.TrimSpace(req.Values["save_dir"]); v != "" {
		next.SaveDir = v
	}
	if v := strings.TrimSpace(req.Values["memory_threshold_mb"]); v != "" {
		mb, err := strconv.Atoi(v)
		if err != nil || mb < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "memory_threshold_mb must be a non-negative integer"})
			return
		}
		next.Guard.MemoryThresholdMB = mb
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

	if _, err := config.SaveInstance(yamlPath, &next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.SyncInstanceIndex(&next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	saveRoot := next.ResolvedSaveDir(instDir)
	if sc, ok := ad.(adapter.SettingsConfigurator); ok {
		if err := sc.ApplySettings(&next, instDir, saveRoot, req.Values); err != nil {
			_ = s.Store.AppendEvent(db.EventEntry{
				InstanceID: id, EventType: "settings_update_failed",
				Message: "保存世界与服务器设置失败：" + err.Error(), Result: "error",
			})
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}

	secretKeys := map[string]bool{}
	for _, f := range append(append([]adapter.FieldSpec{}, ad.Spec().Setup.WorldFields...), ad.Spec().Setup.ServerFields...) {
		if f.Secret {
			secretKeys[f.Key] = true
		}
	}
	var changedKeys []string
	for k := range req.Values {
		if secretKeys[k] {
			changedKeys = append(changedKeys, k+"=***")
		} else {
			changedKeys = append(changedKeys, k)
		}
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "update_settings",
		Target: id, ParamsSummary: strings.Join(changedKeys, ","), Result: "ok",
	})
	_ = s.Store.AppendEvent(db.EventEntry{
		InstanceID: id, EventType: "settings_updated",
		Message: fmt.Sprintf("已更新配置：world=%s save_dir=%s keys=%s", next.GameName, saveRoot, strings.Join(changedKeys, ",")), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"instance":   next,
		"server_dir": next.ResolvedServerDir(instDir),
		"save_dir":   saveRoot,
	})
}
