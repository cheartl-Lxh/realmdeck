package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/mods"
	"github.com/cheartl-Lxh/realmdeck/internal/space"
	"github.com/cheartl-Lxh/realmdeck/internal/steamcmd"
)

type workshopItemStatus struct {
	Status string `json:"status"` // pending | downloading | installed | failed
	Error  string `json:"error,omitempty"`
}

type workshopLiveState struct {
	AppID           string                        `json:"app_id"`
	StartedAt       time.Time                     `json:"-"`
	TotalBytes      int64                         `json:"total_bytes"`
	DownloadedBytes int64                         `json:"downloaded_bytes"`
	SpeedBPS        int64                         `json:"speed_bps"`
	ItemStates      map[string]workshopItemStatus `json:"item_states"`
	lastBytes       int64
	lastSample      time.Time
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func parseWorkshopItemMarker(msg string) (id, status, errText, cleanMsg string) {
	if !strings.HasPrefix(msg, "[item:") {
		return "", "", "", msg
	}
	end := strings.IndexByte(msg, ']')
	if end < 0 {
		return "", "", "", msg
	}
	parts := strings.SplitN(msg[6:end], ":", 3)
	if len(parts) < 2 {
		return "", "", "", msg
	}
	id = parts[0]
	status = parts[1]
	if len(parts) == 3 {
		errText = parts[2]
	}
	cleanMsg = strings.TrimSpace(msg[end+1:])
	return id, status, errText, cleanMsg
}

func allowsExtension(allowed []string, ext string) bool {
	for _, e := range allowed {
		if strings.EqualFold(strings.TrimSpace(e), ext) {
			return true
		}
	}
	return false
}

func (s *Server) setWorkshopMsg(id, msg string) {
	s.workshopMu.Lock()
	defer s.workshopMu.Unlock()
	if s.workshopMsg == nil {
		s.workshopMsg = map[string]string{}
	}
	s.workshopMsg[id] = msg
}

func (s *Server) getWorkshopMsg(id string) string {
	s.workshopMu.Lock()
	defer s.workshopMu.Unlock()
	return s.workshopMsg[id]
}

func (s *Server) tryBeginWorkshop(id string) bool {
	s.workshopMu.Lock()
	defer s.workshopMu.Unlock()
	if s.workshopActive == nil {
		s.workshopActive = map[string]bool{}
	}
	if s.workshopActive[id] {
		return false
	}
	s.workshopActive[id] = true
	return true
}

func (s *Server) endWorkshop(id string) {
	s.workshopMu.Lock()
	defer s.workshopMu.Unlock()
	delete(s.workshopActive, id)
}

func (s *Server) isWorkshopInstalling(id string) bool {
	s.workshopMu.Lock()
	defer s.workshopMu.Unlock()
	return s.workshopActive[id]
}

func (s *Server) handleGetSteamSettings(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, steamcmd.LoadAuth(s.DataDir).Public())
}

func (s *Server) handleSaveSteamSettings(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		WebAPIKey   string `json:"web_api_key"`
		ClearPass   bool   `json:"clear_password"`
		ClearAPIKey bool   `json:"clear_api_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	next, err := steamcmd.SaveAuth(s.DataDir, req.Username, req.Password, req.WebAPIKey, req.ClearPass, req.ClearAPIKey)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	pub := next.Public()
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "update_steam_settings",
		Target: "steam", ParamsSummary: fmt.Sprintf("mode=%s user=%s has_pass=%v has_key=%v", pub.Mode, pub.Username, pub.HasPassword, pub.HasAPIKey),
		Result: "ok",
	})
	writeJSON(w, http.StatusOK, pub)
}

func (s *Server) handleWorkshopRankings(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	_, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	appID := ad.Spec().Features.WorkshopAppID
	if appID == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "当前游戏适配器不支持 Steam 创意工坊"})
		return
	}
	kind := r.URL.Query().Get("kind")
	sortBy := r.URL.Query().Get("sort")
	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		_, _ = fmt.Sscanf(p, "%d", &page)
	}
	auth := steamcmd.LoadAuth(s.DataDir)
	items, source, err := steamcmd.BrowseWorkshopRankings(r.Context(), nil, "", appID, auth.WebAPIKey, kind, sortBy, page)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	installedByWS := map[string]bool{}
	if list, _, scanErr := mods.Scan(instDir, nil); scanErr == nil {
		for _, m := range list {
			if m.WorkshopID != "" {
				installedByWS[m.WorkshopID] = true
			}
		}
	}
	for i := range items {
		items[i].AlreadyInstalled = installedByWS[items[i].PublishedFileID]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind":   kind,
		"sort":   sortBy,
		"page":   page,
		"source": source,
		"items":  items,
	})
}

func (s *Server) handleWorkshopResolve(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	_, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	wi, ok := ad.(adapter.WorkshopInstaller)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "当前游戏适配器不支持 Steam 创意工坊"})
		return
	}
	var req struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	res, err := wi.ResolveWorkshop(r.Context(), instDir, req.Query)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWorkshopStatus(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	if _, _, _, _, ok := s.loadInstanceAndAdapter(w, id); !ok {
		return
	}
	job, _ := s.Store.GetLatestJob(id, "workshop")
	installing := s.isWorkshopInstalling(id)

	var (
		speedBPS   int64
		dlBytes    int64
		totalBytes int64
		elapsedSec int64
		itemStates map[string]workshopItemStatus
	)
	s.workshopMu.Lock()
	if st := s.workshopLive[id]; st != nil {
		totalBytes = st.TotalBytes
		if !st.StartedAt.IsZero() {
			elapsedSec = int64(time.Since(st.StartedAt).Seconds())
		}
		if installing && st.AppID != "" {
			now := time.Now()
			base := filepath.Join(s.DataDir, "runtimes", "workshop-cache", "steamapps", "workshop")
			cur := dirSizeBytes(filepath.Join(base, "content", st.AppID)) + dirSizeBytes(filepath.Join(base, "downloading", st.AppID))
			if !st.lastSample.IsZero() {
				dt := now.Sub(st.lastSample).Seconds()
				if dt >= 0.4 {
					delta := cur - st.lastBytes
					if delta < 0 {
						delta = 0
					}
					st.SpeedBPS = int64(float64(delta) / dt)
					st.lastBytes = cur
					st.lastSample = now
				}
			} else {
				st.lastBytes = cur
				st.lastSample = now
			}
			st.DownloadedBytes = cur
		}
		speedBPS = st.SpeedBPS
		dlBytes = st.DownloadedBytes
		itemStates = make(map[string]workshopItemStatus, len(st.ItemStates))
		for k, v := range st.ItemStates {
			itemStates[k] = v
		}
	}
	s.workshopMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"installing":       installing,
		"message":          s.getWorkshopMsg(id),
		"job":              job,
		"speed_bps":        speedBPS,
		"downloaded_bytes": dlBytes,
		"total_bytes":      totalBytes,
		"elapsed_sec":      elapsedSec,
		"item_states":      itemStates,
	})
}

func (s *Server) handleWorkshopInstall(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, ad, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	wi, ok := ad.(adapter.WorkshopInstaller)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "当前游戏适配器不支持 Steam 创意工坊"})
		return
	}
	var req struct {
		Items []adapter.WorkshopItem `json:"items"`
		Title string                 `json:"title"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if len(req.Items) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请先选择要下载的创意工坊模组"})
		return
	}
	if err := space.EnsureCanStart(s.DataDir, s.minFree()); err != nil {
		writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": err.Error()})
		return
	}
	if !s.tryBeginWorkshop(id) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "当前实例已有创意工坊下载任务正在运行"})
		return
	}

	jobID, err := s.Store.StartJob(id, "workshop")
	if err != nil {
		s.endWorkshop(id)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var totalBytes int64
	itemStates := make(map[string]workshopItemStatus, len(req.Items))
	for _, it := range req.Items {
		if it.PublishedFileID != "" {
			itemStates[it.PublishedFileID] = workshopItemStatus{Status: "pending"}
		}
		if it.FileSize > 0 {
			totalBytes += it.FileSize
		}
	}
	appID := ""
	if p := ad.Spec().Features.WorkshopAppID; p != "" {
		appID = p
	}
	base := filepath.Join(s.DataDir, "runtimes", "workshop-cache", "steamapps", "workshop")
	initBytes := int64(0)
	if appID != "" {
		initBytes = dirSizeBytes(filepath.Join(base, "content", appID)) + dirSizeBytes(filepath.Join(base, "downloading", appID))
	}
	s.workshopMu.Lock()
	if s.workshopLive == nil {
		s.workshopLive = map[string]*workshopLiveState{}
	}
	s.workshopLive[id] = &workshopLiveState{
		AppID:      appID,
		StartedAt:  time.Now(),
		TotalBytes: totalBytes,
		ItemStates: itemStates,
		lastBytes:  initBytes,
		lastSample: time.Now(),
	}
	s.workshopMu.Unlock()

	s.setWorkshopMsg(id, fmt.Sprintf("准备下载 %d 个创意工坊模组…", len(req.Items)))

	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "workshop_install",
		Target: id, ParamsSummary: fmt.Sprintf("count=%d title=%s", len(req.Items), strings.TrimSpace(req.Title)), Result: "started",
	})

	go func() {
		defer s.endWorkshop(id)
		instCopy := *inst
		installed, err := wi.InstallWorkshop(context.Background(), &instCopy, instDir, s.DataDir, req.Items, func(pct int, msg string) {
			itemID, itemStatus, itemErr, cleanMsg := parseWorkshopItemMarker(msg)
			if itemID != "" {
				s.workshopMu.Lock()
				if st := s.workshopLive[id]; st != nil {
					st.ItemStates[itemID] = workshopItemStatus{Status: itemStatus, Error: itemErr}
				}
				s.workshopMu.Unlock()
			}
			if cleanMsg != "" {
				s.setWorkshopMsg(id, cleanMsg)
			}
			if pct >= 0 {
				_ = s.Store.UpdateJobProgress(jobID, pct)
			}
		})
		if err != nil {
			s.workshopMu.Lock()
			if st := s.workshopLive[id]; st != nil {
				st.SpeedBPS = 0
				for k, v := range st.ItemStates {
					if v.Status == "downloading" {
						st.ItemStates[k] = workshopItemStatus{Status: "failed", Error: err.Error()}
					}
				}
			}
			s.workshopMu.Unlock()
			s.setWorkshopMsg(id, err.Error())
			_ = s.Store.FinishJob(jobID, "failed", err.Error())
			_ = s.Store.AppendEvent(db.EventEntry{
				InstanceID: id, EventType: "workshop_install_failed", Message: err.Error(), Result: "error",
			})
			return
		}
		// Reload instance YAML before updating Mods so concurrent settings edits aren't lost.
		latestInst, lErr := config.LoadInstance(yamlPath)
		if lErr != nil {
			latestInst = &instCopy
		}
		if _, _, syncErr := s.syncModsToConfig(yamlPath, latestInst, instDir); syncErr != nil {
			s.setWorkshopMsg(id, syncErr.Error())
			_ = s.Store.FinishJob(jobID, "failed", syncErr.Error())
			return
		}
		s.workshopMu.Lock()
		if st := s.workshopLive[id]; st != nil {
			st.SpeedBPS = 0
			for _, m := range installed {
				st.ItemStates[m.PublishedFileID] = workshopItemStatus{Status: "installed"}
			}
		}
		s.workshopMu.Unlock()
		s.setWorkshopMsg(id, fmt.Sprintf("已下载并启用 %d 个创意工坊模组", len(installed)))
		_ = s.Store.FinishJob(jobID, "succeeded", "")
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "workshop_installed",
			Message: fmt.Sprintf("installed=%d", len(installed)), Result: "ok",
		})
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": jobID,
		"status": "running",
		"count":  len(req.Items),
	})
}
