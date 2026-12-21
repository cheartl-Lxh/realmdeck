package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/backup"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/ports"
)

type Server struct {
	DataDir                           string
	BindAddr                          string
	Version                           string
	Store                             *db.Store
	Auth                              *auth.Manager
	Probe                             ports.ProbeFunc
	Adapters                          map[string]adapter.Adapter
	UIFS                              fs.FS
	MinFreeBytes                      int64
	LogPollInterval                   time.Duration
	GuardInterval                     time.Duration
	SnapshotCheckInterval             time.Duration
	ScheduledSnapshotIntervalOverride time.Duration
	SaveWaitDuration                  time.Duration
	StopTimeout                       time.Duration
	Clock                             func() time.Time
	MemUsageFn                        func(pid int) (int, error)
	ResolveCommand                    func(inst *config.Instance, instDir string) (string, []string, string, error)
	rtMu                              sync.Mutex
	runtimes                          map[string]*instanceRuntime
	installMu                         sync.Mutex
	installActive                     map[string]bool
	installMsg                        map[string]string
	workshopMu                        sync.Mutex
	workshopActive                    map[string]bool
	workshopMsg                       map[string]string
	workshopLive                      map[string]*workshopLiveState
}

func New(dataDir, bindAddr, version string, store *db.Store, adapters ...adapter.Adapter) *Server {
	s := &Server{
		DataDir:  dataDir,
		BindAddr: bindAddr,
		Version:  version,
		Store:    store,
		Auth:     auth.NewManager(24 * time.Hour),
		Adapters: make(map[string]adapter.Adapter, len(adapters)),
	}
	for _, a := range adapters {
		if a == nil {
			continue
		}
		s.Adapters[a.Spec().ID] = a
		if sw, ok := a.(adapter.StdinAware); ok {
			sw.SetConsoleLookup(s.consoleSink)
		}
	}
	return s
}

func (s *Server) consoleSink(instID string) adapter.ConsoleSink {
	rt := s.getRuntime(instID)
	rt.mu.Lock()
	mgr := rt.mgr
	rt.mu.Unlock()
	if mgr == nil {
		return nil
	}
	return mgr
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/auth/me", s.requireAuth(s.handleMe))
	mux.HandleFunc("GET /api/status", s.requireAuth(s.handleStatus))
	mux.HandleFunc("GET /api/space", s.requireAuth(s.handleSpace))
	mux.HandleFunc("GET /api/settings/steam", s.requireAuth(s.handleGetSteamSettings))
	mux.HandleFunc("PUT /api/settings/steam", s.requireAuth(s.handleSaveSteamSettings))
	mux.HandleFunc("GET /api/fs/dirs", s.requireAuth(s.handleListDirs))
	mux.HandleFunc("POST /api/fs/mkdir", s.requireAuth(s.handleMkdir))
	mux.HandleFunc("GET /api/adapters", s.requireAuth(s.handleAdapters))
	mux.HandleFunc("GET /api/adapters/{id}/versions", s.requireAuth(s.handleAdapterVersions))
	mux.HandleFunc("GET /api/instances", s.requireAuth(s.handleListInstances))
	mux.HandleFunc("POST /api/instances", s.requireAuth(s.handleCreateInstance))
	mux.HandleFunc("GET /api/instances/{id}", s.requireAuth(s.handleGetInstance))
	mux.HandleFunc("PUT /api/instances/{id}", s.requireAuth(s.handleUpdateInstance))
	mux.HandleFunc("DELETE /api/instances/{id}", s.requireAuth(s.handleDeleteInstance))
	mux.HandleFunc("GET /api/instances/{id}/install", s.requireAuth(s.handleInstallStatus))
	mux.HandleFunc("POST /api/instances/{id}/install", s.requireAuth(s.handleStartInstall))
	mux.HandleFunc("GET /api/instances/{id}/settings", s.requireAuth(s.handleGetSettings))
	mux.HandleFunc("PUT /api/instances/{id}/settings", s.requireAuth(s.handleUpdateSettings))
	mux.HandleFunc("GET /api/instances/{id}/snapshots", s.requireAuth(s.handleListSnapshots))
	mux.HandleFunc("POST /api/instances/{id}/snapshots", s.requireAuth(s.handleCreateSnapshot))
	mux.HandleFunc("POST /api/instances/{id}/rollback", s.requireAuth(s.handleRollback))
	mux.HandleFunc("POST /api/instances/{id}/start", s.requireAuth(s.handleStartInstance))
	mux.HandleFunc("POST /api/instances/{id}/stop", s.requireAuth(s.handleStopInstance))
	mux.HandleFunc("POST /api/instances/{id}/restart", s.requireAuth(s.handleRestartInstance))
	mux.HandleFunc("GET /api/instances/{id}/runtime", s.requireAuth(s.handleRuntimeStatus))
	mux.HandleFunc("GET /api/instances/{id}/logs", s.requireAuth(s.handleInstanceLogs))
	mux.HandleFunc("GET /api/instances/{id}/events", s.requireAuth(s.handleListEvents))
	mux.HandleFunc("GET /api/events", s.requireAuth(s.handleListEvents))
	mux.HandleFunc("GET /api/instances/{id}/commands", s.requireAuth(s.handleListCommands))
	mux.HandleFunc("POST /api/instances/{id}/commands/exec", s.requireAuth(s.handleExecCommand))
	mux.HandleFunc("GET /api/instances/{id}/mods", s.requireAuth(s.handleListMods))
	mux.HandleFunc("POST /api/instances/{id}/mods/upload", s.requireAuth(s.handleUploadMod))
	mux.HandleFunc("POST /api/instances/{id}/mods/workshop/resolve", s.requireAuth(s.handleWorkshopResolve))
	mux.HandleFunc("GET /api/instances/{id}/mods/workshop/rankings", s.requireAuth(s.handleWorkshopRankings))
	mux.HandleFunc("POST /api/instances/{id}/mods/workshop/install", s.requireAuth(s.handleWorkshopInstall))
	mux.HandleFunc("GET /api/instances/{id}/mods/workshop/status", s.requireAuth(s.handleWorkshopStatus))
	mux.HandleFunc("POST /api/instances/{id}/mods/{folder}/toggle", s.requireAuth(s.handleToggleMod))
	mux.HandleFunc("DELETE /api/instances/{id}/mods/{folder}", s.requireAuth(s.handleDeleteMod))
	mux.HandleFunc("GET /api/instances/{id}/mods/manifest", s.requireAuth(s.handleModManifest))
	mux.HandleFunc("POST /api/instances/{id}/minecraft/modpack", s.requireAuth(s.handleImportModpack))
	mux.HandleFunc("POST /api/instances/{id}/items/refresh", s.requireAuth(s.handleRefreshItems))
	mux.HandleFunc("GET /api/instances/{id}/items", s.requireAuth(s.handleSearchItems))
	mux.HandleFunc("GET /api/instances/{id}/items/icon/{filename}", s.requireAuth(s.handleItemIcon))
	mux.HandleFunc("GET /api/instances/{id}/players", s.requireAuth(s.handleListPlayers))
	mux.HandleFunc("POST /api/instances/{id}/players/serverkit", s.requireAuth(s.handleSetupServerKit))
	mux.HandleFunc("POST /api/instances/{id}/players/action", s.requireAuth(s.handlePlayerAction))
	mux.HandleFunc("GET /api/instances/{id}/players/{playerId}/inventory", s.requireAuth(s.handlePlayerInventory))
	mux.HandleFunc("GET /api/audit", s.requireAuth(s.handleListAudit))
	if s.UIFS != nil {
		mux.Handle("/", spaHandler(s.UIFS))
	}
	return mux
}

type authedHandler func(w http.ResponseWriter, r *http.Request, sess auth.Session)

func (s *Server) requireAuth(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, _, ok := s.Auth.FromRequest(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r, sess)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": s.Version,
		"bind":    s.BindAddr,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	u, err := s.Store.GetUser(strings.TrimSpace(req.Username))
	if err != nil || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Password)) != nil {
		_ = s.Store.AppendAudit(db.AuditEntry{
			Actor: req.Username, Role: "anonymous", Action: "login", Target: req.Username, Result: "denied",
		})
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}
	tok, exp, err := s.Auth.Create(u.Username, u.Role)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session error"})
		return
	}
	s.Auth.SetCookie(w, tok, exp)
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: u.Username, Role: u.Role, Action: "login", Target: u.Username, Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username, "role": u.Role})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if _, tok, ok := s.Auth.FromRequest(r); ok {
		s.Auth.Delete(tok)
	}
	s.Auth.ClearCookie(w)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request, sess auth.Session) {
	writeJSON(w, http.StatusOK, map[string]string{"username": sess.Username, "role": sess.Role})
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	sum, err := s.Store.Summary()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	mode, _ := s.Store.JournalMode()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":     s.Version,
		"journal":     mode,
		"summary":     sum,
		"same_volume": backup.SameVolume(filepath.Join(s.DataDir, "instances"), filepath.Join(s.DataDir, "backups")),
	})
}

func resolveAdapterFeatures(ad adapter.Adapter) adapter.FeatureSpec {
	spec := ad.Spec()
	f := spec.Features
	if !f.Snapshots && (spec.Saves.SupportsHotBackup || spec.Saves.DefaultPathTemplate != "") {
		f.Snapshots = true
	}
	if !f.Commands && len(spec.Commands) > 0 {
		f.Commands = true
	}
	if !f.Mods && spec.Mods.Dir != "" {
		f.Mods = true
	}
	if f.Mods && f.ModsLabel == "" {
		f.ModsLabel = "模组管理"
	}
	if !f.ItemCatalog {
		_, f.ItemCatalog = ad.(adapter.ItemCatalogProvider)
	}
	if !f.Players {
		if _, ok := ad.(adapter.PlayerController); ok || spec.Players.List != "" {
			f.Players = true
		}
	}
	return f
}

func (s *Server) handleAdapters(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	out := make([]adapter.Spec, 0, len(s.Adapters))
	for _, a := range s.Adapters {
		sp := a.Spec()
		sp.Features = resolveAdapterFeatures(a)
		out = append(out, sp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListInstances(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	list, err := s.Store.ListInstances()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateInstance(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
		Game        string `json:"game"`
		Version     string `json:"version"`
		ServerDir   string `json:"server_dir"`
		SaveDir     string `json:"save_dir"`
		GameWorld   string `json:"game_world"`
		GameName    string `json:"game_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	ad, ok := s.Adapters[req.Game]
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported game adapter"})
		return
	}
	if err := config.ValidateInstanceID(req.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	existing, err := s.Store.ListInstances()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var used []config.PortsConfig
	for _, e := range existing {
		if e.ID == req.ID {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "instance id already exists"})
			return
		}
		var pc config.PortsConfig
		if err := json.Unmarshal([]byte(e.PortsJSON), &pc); err == nil {
			used = append(used, pc)
		}
	}

	allocated, err := ports.Allocate(ad.Spec().Ports, used, s.Probe)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if req.Version == "" {
		if vers := ad.Spec().Setup.Versions; len(vers) > 0 && vers[0].ID != "" {
			req.Version = vers[0].ID
		} else {
			req.Version = "public"
		}
	}
	if req.DisplayName == "" {
		req.DisplayName = req.ID
	}

	serverDir := strings.TrimSpace(req.ServerDir)
	if serverDir == "" {
		serverDir = "server"
	}
	saveDir := strings.TrimSpace(req.SaveDir)
	if saveDir == "" {
		saveDir = "saves"
	}

	inst := &config.Instance{
		SchemaVersion: config.SchemaVersion,
		ID:            req.ID,
		DisplayName:   req.DisplayName,
		Game:          req.Game,
		Version:       req.Version,
		ServerDir:     serverDir,
		SaveDir:       saveDir,
		GameWorld:     req.GameWorld,
		GameName:      req.GameName,
		Ports:         allocated,
		Backup: config.BackupCfg{
			IntervalHours:   6,
			KeepCount:       16,
			BackupAllWorlds: true,
		},
		Guard: config.GuardCfg{
			CrashRestart:       true,
			MemoryThresholdMB:  6144,
			DailyRestartTime:   "05:10",
			RequireEmptyServer: true,
		},
	}

	yamlPath := filepath.Join(s.DataDir, "instances", inst.ID, config.InstanceFilename)
	if _, err := config.SaveInstance(yamlPath, inst); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.SyncInstanceIndex(inst); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor:         sess.Username,
		Role:          sess.Role,
		Action:        "create_instance",
		Target:        inst.ID,
		ParamsSummary: "game=" + inst.Game,
		Result:        "ok",
	})
	writeJSON(w, http.StatusCreated, inst)
}

func (s *Server) handleListAudit(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	logs, err := s.Store.ListAudit(100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
