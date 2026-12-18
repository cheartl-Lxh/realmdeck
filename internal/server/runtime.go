package server

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/backup"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/guard"
	"github.com/cheartl-Lxh/realmdeck/internal/mods"
	"github.com/cheartl-Lxh/realmdeck/internal/runner"
	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

const (
	maxCrashRestarts = 3
	crashLoopWindow  = 2 * time.Minute
)

var reTelnetPassword = regexp.MustCompile(`(?m)^[^<]*<property\s+name="TelnetPassword"\s+value="([^"]*)"\s*/>`)

type instanceRuntime struct {
	mu                   sync.Mutex
	mgr                  *runner.Manager
	cancel               context.CancelFunc
	lastDailyDate        string
	lastSnapAt           time.Time
	lastGuardNote        string
	pendingRestartReason string
	crashTimes           []time.Time
	starting             bool
}

type RuntimeStatus struct {
	Running              bool   `json:"running"`
	Status               string `json:"status"`
	PID                  int    `json:"pid"`
	MemoryMB             int    `json:"memory_mb"`
	PendingRestartReason string `json:"pending_restart_reason,omitempty"`
	LastSnapshotAt       string `json:"last_snapshot_at,omitempty"`
}

func (s *Server) now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now()
}

func (s *Server) minFree() int64 {
	if s.MinFreeBytes > 0 {
		return s.MinFreeBytes
	}
	return space.DefaultMinFreeBytes
}

func (s *Server) logPollInterval() time.Duration {
	if s.LogPollInterval > 0 {
		return s.LogPollInterval
	}
	return 5 * time.Second
}

func (s *Server) guardInterval() time.Duration {
	if s.GuardInterval > 0 {
		return s.GuardInterval
	}
	return 30 * time.Second
}

func (s *Server) snapCheckInterval() time.Duration {
	if s.SnapshotCheckInterval > 0 {
		return s.SnapshotCheckInterval
	}
	return time.Minute
}

func (s *Server) saveWait() time.Duration {
	if s.SaveWaitDuration > 0 {
		return s.SaveWaitDuration
	}
	return 2 * time.Second
}

func (s *Server) getRuntime(id string) *instanceRuntime {
	s.rtMu.Lock()
	defer s.rtMu.Unlock()
	if s.runtimes == nil {
		s.runtimes = make(map[string]*instanceRuntime)
	}
	rt, ok := s.runtimes[id]
	if !ok {
		rt = &instanceRuntime{lastSnapAt: s.now()}
		s.runtimes[id] = rt
	}
	return rt
}

func (s *Server) telnetClient(inst *config.Instance, instDir string) *sevendtd.TelnetClient {
	if inst.Ports.TelnetTCP <= 0 {
		return nil
	}
	pw := ""
	if s.TelnetPasswordFn != nil {
		pw = s.TelnetPasswordFn(inst, instDir)
	} else {
		pw = readTelnetPassword(filepath.Join(instDir, "server", "serverconfig.xml"))
	}
	return &sevendtd.TelnetClient{
		Addr:     fmt.Sprintf("127.0.0.1:%d", inst.Ports.TelnetTCP),
		Password: pw,
		Timeout:  5 * time.Second,
	}
}

func readTelnetPassword(xmlPath string) string {
	b, err := os.ReadFile(xmlPath)
	if err != nil {
		return ""
	}
	m := reTelnetPassword.FindStringSubmatch(string(b))
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

func defaultResolveCommand(inst *config.Instance, instDir string) (string, []string, string, error) {
	srvDir := filepath.Join(instDir, "server")
	cfgPath := filepath.Join(srvDir, "serverconfig.xml")
	logPath := filepath.Join(srvDir, "output_log_dedi.txt")
	if runtime.GOOS == "windows" {
		bin := filepath.Join(srvDir, "7DaysToDieServer.exe")
		if _, err := os.Stat(bin); err != nil {
			return "", nil, "", fmt.Errorf("server executable not found at %s", bin)
		}
		return bin, []string{"-logfile", logPath, "-quit", "-batchmode", "-nographics", "-configfile=" + cfgPath, "-dedicated"}, srvDir, nil
	}
	bin := filepath.Join(srvDir, "7DaysToDieServer.x86_64")
	if _, err := os.Stat(bin); err == nil {
		return bin, []string{"-logfile", logPath, "-quit", "-batchmode", "-nographics", "-configfile=" + cfgPath, "-dedicated"}, srvDir, nil
	}
	sh := filepath.Join(srvDir, "startserver.sh")
	if _, err := os.Stat(sh); err == nil {
		return sh, []string{"-configfile=" + cfgPath}, srvDir, nil
	}
	return "", nil, "", fmt.Errorf("server executable not found in %s", srvDir)
}

func findLogPath(instDir string) string {
	candidates := []string{
		filepath.Join(instDir, "server", "output_log_dedi.txt"),
		filepath.Join(instDir, "server", "7DaysToDieServer_Data", "output_log_dedi.txt"),
		filepath.Join(instDir, "logs", "output_log_dedi.txt"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return candidates[0]
}

func (s *Server) earlyDir(id string) string {
	return filepath.Join(s.DataDir, "early", id)
}

func (s *Server) quarantineDir(id string) string {
	return filepath.Join(s.DataDir, "quarantine", id)
}

func (s *Server) saveWorldViaTelnet(ctx context.Context, inst *config.Instance, instDir string) error {
	tc := s.telnetClient(inst, instDir)
	if tc == nil {
		return fmt.Errorf("telnet disabled")
	}
	if _, err := tc.Exec(ctx, "saveworld"); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.saveWait()):
	}
	return nil
}

func (s *Server) preStartCheck(id string, inst *config.Instance, instDir, saveRoot string) error {
	xmlPath := filepath.Join(instDir, "server", "serverconfig.xml")
	if _, err := os.Stat(xmlPath); err == nil {
		if err := sevendtd.ApplyServerConfig(xmlPath, inst, saveRoot); err != nil {
			return err
		}
	}
	if inst.Game != "7dtd" {
		return nil
	}
	// Align RealmDeck's managed mods/ & mods_disabled/ with 7dtd's <serverDir>/Mods/.
	if synced, removed, err := mods.SyncToServerDir(instDir, filepath.Join(instDir, "server", "Mods")); err != nil {
		return fmt.Errorf("sync mods to server dir: %w", err)
	} else if synced > 0 || removed > 0 {
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "mods_synced",
			Message: fmt.Sprintf("synced=%d removed=%d", synced, removed), Result: "ok",
		})
	}
	earlyDir := s.earlyDir(id)
	qDir := s.quarantineDir(id)
	regionDirs := findRegionDirs(saveRoot)
	for _, rd := range regionDirs {
		if moved, err := sevendtd.QuarantineErrorBackups(rd, qDir); err == nil && moved > 0 {
			_ = s.Store.AppendEvent(db.EventEntry{
				InstanceID: id, EventType: "error_backup_quarantined",
				Message: fmt.Sprintf("quarantined %d error_backup_* files from %s", moved, rd),
			})
		}
		reports, err := sevendtd.InspectRegionDir(rd)
		if err != nil {
			return fmt.Errorf("inspect region dir %s: %w", rd, err)
		}
		for _, rep := range reports {
			if rep.Healthy() {
				continue
			}
			// Never auto-delete .7rg: restore from early snapshot or L1 header repair only.
			res, err := sevendtd.RepairRegion(rep.Path, earlyDir, qDir, s.now())
			if err != nil {
				return fmt.Errorf("repair region %s: %w", rep.Name, err)
			}
			_ = s.Store.AppendEvent(db.EventEntry{
				InstanceID: id, EventType: "region_repaired",
				Message: fmt.Sprintf("%s action=%s backup=%s", rep.Name, res.Action, filepath.Base(res.BackupPath)),
				Result:  "ok",
			})
		}
	}
	return nil
}

func (s *Server) startInstance(ctx context.Context, id string, fromCrash bool) (int, error) {
	yamlPath, saveRoot, _, err := s.instancePaths(id)
	if err != nil {
		return 0, err
	}
	instDir := filepath.Dir(yamlPath)
	inst, err := config.LoadInstance(yamlPath)
	if err != nil {
		return 0, err
	}
	rt := s.getRuntime(id)
	rt.mu.Lock()
	if rt.mgr != nil {
		if running, pid := rt.mgr.Status(); running {
			rt.mu.Unlock()
			return pid, fmt.Errorf("instance %s already running (pid=%d)", id, pid)
		}
	}
	rt.starting = true
	rt.pendingRestartReason = ""
	rt.lastGuardNote = ""
	rt.mu.Unlock()

	resolve := s.ResolveCommand
	if resolve == nil {
		resolve = defaultResolveCommand
	}
	bin, args, workDir, err := resolve(inst, instDir)
	if err != nil {
		rt.mu.Lock()
		rt.starting = false
		rt.mu.Unlock()
		return 0, err
	}

	stopTimeout := 60 * time.Second
	if ad, ok := s.Adapters[inst.Game]; ok && ad.Spec().Lifecycle.GracefulTimeoutS > 0 {
		stopTimeout = time.Duration(ad.Spec().Lifecycle.GracefulTimeoutS) * time.Second
	}
	if s.StopTimeout > 0 {
		stopTimeout = s.StopTimeout
	}

	mgr := runner.New(s.DataDir, s.minFree(), stopTimeout, runner.Hooks{
		PreStart: func(_ context.Context) error {
			return s.preStartCheck(id, inst, instDir, saveRoot)
		},
		GracefulStop: func(gctx context.Context) error {
			_ = s.saveWorldViaTelnet(gctx, inst, instDir)
			if tc := s.telnetClient(inst, instDir); tc != nil {
				_, err := tc.Exec(gctx, "shutdown")
				return err
			}
			return nil
		},
		OnExit: func(pid int, waitErr error, graceful bool) {
			s.onInstanceExit(id, inst, pid, waitErr, graceful)
		},
	})

	pid, err := mgr.Start(ctx, bin, args, workDir)
	if err != nil {
		rt.mu.Lock()
		rt.starting = false
		rt.mu.Unlock()
		_ = s.Store.SetInstanceRuntime(id, "stopped", 0)
		return 0, err
	}

	monCtx, cancel := context.WithCancel(context.Background())
	rt.mu.Lock()
	rt.mgr = mgr
	rt.cancel = cancel
	rt.lastSnapAt = s.now()
	rt.starting = false
	rt.mu.Unlock()

	_ = s.Store.SetInstanceRuntime(id, "starting", pid)
	evType := "instance_started"
	if fromCrash {
		evType = "instance_crash_restarted"
	}
	_ = s.Store.AppendEvent(db.EventEntry{
		InstanceID: id, EventType: evType, Message: fmt.Sprintf("pid=%d", pid), Result: "ok",
	})
	go s.monitorInstance(monCtx, id, instDir, saveRoot)
	return pid, nil
}

func (s *Server) onInstanceExit(id string, inst *config.Instance, pid int, waitErr error, graceful bool) {
	rt := s.getRuntime(id)
	rt.mu.Lock()
	if rt.cancel != nil {
		rt.cancel()
		rt.cancel = nil
	}
	now := s.now()
	status := "stopped"
	if !graceful {
		status = "crashed"
	}
	var recent []time.Time
	for _, t := range rt.crashTimes {
		if now.Sub(t) < crashLoopWindow {
			recent = append(recent, t)
		}
	}
	if !graceful {
		recent = append(recent, now)
	}
	rt.crashTimes = recent
	rt.mu.Unlock()

	_ = s.Store.SetInstanceRuntime(id, status, 0)
	msg := fmt.Sprintf("pid=%d graceful=%t", pid, graceful)
	if waitErr != nil {
		msg += " err=" + waitErr.Error()
	}
	_ = s.Store.AppendEvent(db.EventEntry{
		InstanceID: id, EventType: "instance_" + status, Message: msg,
	})
	if graceful {
		return
	}
	dec := guard.Evaluate(inst.Guard, guard.State{Crashed: true, Now: now}, nil)
	if dec.Action != guard.ActionRestart {
		return
	}
	if len(recent) > maxCrashRestarts {
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "crash_loop_stopped",
			Message: fmt.Sprintf("exceeded %d crashes within %s", maxCrashRestarts, crashLoopWindow),
		})
		return
	}
	go func() {
		_, _ = s.startInstance(context.Background(), id, true)
	}()
}

func (s *Server) stopInstance(ctx context.Context, id string) (bool, error) {
	rt := s.getRuntime(id)
	rt.mu.Lock()
	mgr := rt.mgr
	cancel := rt.cancel
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if mgr == nil {
		return false, nil
	}
	return mgr.Stop(ctx)
}

func (s *Server) restartInstance(ctx context.Context, id string) (int, error) {
	if _, err := s.stopInstance(ctx, id); err != nil {
		return 0, err
	}
	return s.startInstance(ctx, id, false)
}

func runTicker(ctx context.Context, interval time.Duration, fn func()) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			fn()
		}
	}
}

func (s *Server) monitorInstance(ctx context.Context, id, instDir, saveRoot string) {
	logPath := findLogPath(instDir)
	watcher := sevendtd.NewLogWatcher(logPath, 60*time.Second)

	// Run logwatch, guard, and scheduled snapshots on separate loops so a slow Telnet call
	// cannot delay early-warning .7rg snapshots or starve scheduled 6h backups.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		runTicker(ctx, s.logPollInterval(), func() { s.pollLogsOnce(id, watcher, saveRoot) })
	}()
	go func() {
		defer wg.Done()
		runTicker(ctx, s.guardInterval(), func() { s.evalGuardOnce(ctx, id, instDir) })
	}()
	go func() {
		defer wg.Done()
		runTicker(ctx, s.snapCheckInterval(), func() { s.maybeScheduledSnapshot(ctx, id, instDir, saveRoot) })
	}()
	wg.Wait()
}

func (s *Server) pollLogsOnce(id string, watcher *sevendtd.LogWatcher, saveRoot string) {
	events, err := watcher.Poll(s.now(), func(ev sevendtd.LogEvent) {
		if ev.RegionFile == "" {
			return
		}
		s.captureEarlySnapshot(id, saveRoot, ev.RegionFile)
	})
	if err != nil {
		return
	}
	for _, ev := range events {
		msg := ev.RawLine
		if ev.Kind == sevendtd.EventFellThrough && ev.RegionFile != "" {
			// Report-only per V1.6/R-02: never auto-delete region files.
			msg = fmt.Sprintf("[report-only] region=%s %s", ev.RegionFile, ev.RawLine)
		}
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: string(ev.Kind), Message: msg,
		})
		if ev.Kind == sevendtd.EventGameReady {
			rt := s.getRuntime(id)
			rt.mu.Lock()
			mgr := rt.mgr
			rt.mu.Unlock()
			if mgr != nil {
				if running, pid := mgr.Status(); running {
					_ = s.Store.SetInstanceRuntime(id, "running", pid)
				}
			}
		}
	}
}

func (s *Server) captureEarlySnapshot(id, saveRoot, regionFile string) {
	if filepath.Base(regionFile) != regionFile {
		return
	}
	earlyDir := s.earlyDir(id)
	dst := filepath.Join(earlyDir, regionFile+".early.bak")
	// Keep the earliest healthy copy so later corruption cannot overwrite it.
	if rep, err := sevendtd.InspectRegion(dst); err == nil && rep.Healthy() {
		return
	}
	for _, rd := range findRegionDirs(saveRoot) {
		src := filepath.Join(rd, regionFile)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyFileAtomic(src, dst); err != nil {
			_ = s.Store.AppendEvent(db.EventEntry{
				InstanceID: id, EventType: "early_warning_snapshot_failed",
				Message: regionFile + ": " + err.Error(), Result: "error",
			})
			return
		}
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "early_warning_snapshot",
			Message: fmt.Sprintf("captured %s", filepath.Base(dst)), Result: "ok",
		})
		return
	}
}

func (s *Server) evalGuardOnce(ctx context.Context, id, instDir string) {
	yamlPath, _, _, err := s.instancePaths(id)
	if err != nil {
		return
	}
	inst, err := config.LoadInstance(yamlPath)
	if err != nil {
		return
	}
	rt := s.getRuntime(id)
	rt.mu.Lock()
	mgr := rt.mgr
	lastDaily := rt.lastDailyDate
	rt.mu.Unlock()
	if mgr == nil {
		return
	}
	running, pid := mgr.Status()
	if !running {
		return
	}
	memFn := s.MemUsageFn
	if memFn == nil {
		memFn = processRSSMB
	}
	memMB, _ := memFn(pid)
	now := s.now()
	dec := guard.Evaluate(inst.Guard, guard.State{
		MemoryUsedMB:  memMB,
		Now:           now,
		LastDailyDate: lastDaily,
	}, func() (int, error) {
		tc := s.telnetClient(inst, instDir)
		if tc == nil {
			return 0, fmt.Errorf("telnet disabled")
		}
		out, err := tc.Exec(ctx, "lpi")
		if err != nil {
			return 0, err
		}
		return sevendtd.ParsePlayerCount(out)
	})

	switch dec.Action {
	case guard.ActionNone:
		rt.mu.Lock()
		rt.pendingRestartReason = ""
		rt.lastGuardNote = ""
		rt.mu.Unlock()
	case guard.ActionBlockOnline, guard.ActionManualConfirmNeed:
		rt.mu.Lock()
		dup := rt.lastGuardNote == dec.Reason
		rt.pendingRestartReason = dec.Reason
		rt.lastGuardNote = dec.Reason
		rt.mu.Unlock()
		if !dup {
			_ = s.Store.AppendEvent(db.EventEntry{
				InstanceID: id, EventType: string(dec.Action), Message: dec.Reason,
			})
		}
	case guard.ActionRestart:
		if strings.HasPrefix(dec.Reason, "scheduled daily restart") {
			rt.mu.Lock()
			rt.lastDailyDate = now.Format("2006-01-02")
			rt.mu.Unlock()
		}
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "guard_restart", Message: dec.Reason,
		})
		go func() {
			_, _ = s.restartInstance(context.Background(), id)
		}()
	}
}

func (s *Server) maybeScheduledSnapshot(ctx context.Context, id, instDir, saveRoot string) {
	yamlPath, _, bakRoot, err := s.instancePaths(id)
	if err != nil {
		return
	}
	inst, err := config.LoadInstance(yamlPath)
	if err != nil || inst.Backup.IntervalHours <= 0 {
		return
	}
	now := s.now()
	interval := time.Duration(inst.Backup.IntervalHours) * time.Hour
	if s.ScheduledSnapshotIntervalOverride > 0 {
		interval = s.ScheduledSnapshotIntervalOverride
	}
	rt := s.getRuntime(id)
	rt.mu.Lock()
	due := now.Sub(rt.lastSnapAt) >= interval
	if due {
		rt.lastSnapAt = now
	}
	rt.mu.Unlock()
	if !due {
		return
	}
	if _, err := os.Stat(saveRoot); err != nil {
		return
	}
	_ = s.saveWorldViaTelnet(ctx, inst, instDir)
	res, err := backup.CreateSnapshot(inst, saveRoot, bakRoot, fmt.Sprintf("scheduled_%dh", inst.Backup.IntervalHours), now)
	if err != nil {
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "scheduled_snapshot_failed", Message: err.Error(), Result: "error",
		})
		return
	}
	_, _ = backup.Prune(bakRoot, inst.Backup.KeepCount)
	_ = s.Store.RecordSnapshot(id, res.Manifest.CreatedAtUTC, res.Dir, res.Size, res.Manifest.TriggerReason, res.Manifest.ModManifestHash)
	_ = s.Store.AppendEvent(db.EventEntry{
		InstanceID: id, EventType: "scheduled_snapshot",
		Message: fmt.Sprintf("dir=%s size=%d", filepath.Base(res.Dir), res.Size), Result: "ok",
	})
}

func (s *Server) Shutdown(ctx context.Context) {
	s.rtMu.Lock()
	ids := make([]string, 0, len(s.runtimes))
	for id := range s.runtimes {
		ids = append(ids, id)
	}
	s.rtMu.Unlock()
	for _, id := range ids {
		_, _ = s.stopInstance(ctx, id)
	}
}

func findRegionDirs(saveRoot string) []string {
	var dirs []string
	_ = filepath.WalkDir(saveRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && strings.EqualFold(d.Name(), "Region") {
			dirs = append(dirs, p)
			return fs.SkipDir
		}
		return nil
	})
	return dirs
}

func copyFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".early-*.tmp")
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
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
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

func (s *Server) handleStartInstance(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	pid, err := s.startInstance(r.Context(), id, false)
	if err != nil {
		_ = s.Store.AppendAudit(db.AuditEntry{
			Actor: sess.Username, Role: sess.Role, Action: "start_instance", Target: id, Result: "error: " + err.Error(),
		})
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "start_instance", Target: id,
		ParamsSummary: fmt.Sprintf("pid=%d", pid), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": "starting", "pid": pid})
}

func (s *Server) handleStopInstance(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	forced, err := s.stopInstance(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "stop_instance", Target: id,
		ParamsSummary: fmt.Sprintf("forced=%t", forced), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": "stopped", "forced": forced})
}

func (s *Server) handleRestartInstance(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	pid, err := s.restartInstance(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "restart_instance", Target: id,
		ParamsSummary: fmt.Sprintf("pid=%d", pid), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": "starting", "pid": pid})
}

func (s *Server) handleRuntimeStatus(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	if err := config.ValidateInstanceID(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	status, pid, err := s.Store.GetInstanceStatus(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "instance not found"})
		return
	}
	rt := s.getRuntime(id)
	rt.mu.Lock()
	mgr := rt.mgr
	pending := rt.pendingRestartReason
	lastSnap := rt.lastSnapAt
	rt.mu.Unlock()
	running := false
	memMB := 0
	if mgr != nil {
		var rpid int
		running, rpid = mgr.Status()
		if running && rpid > 0 {
			pid = rpid
			memFn := s.MemUsageFn
			if memFn == nil {
				memFn = processRSSMB
			}
			memMB, _ = memFn(pid)
		}
	}
	writeJSON(w, http.StatusOK, RuntimeStatus{
		Running:              running,
		Status:               status,
		PID:                  pid,
		MemoryMB:             memMB,
		PendingRestartReason: pending,
		LastSnapshotAt:       lastSnap.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	if id != "" {
		if err := config.ValidateInstanceID(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	evs, err := s.Store.ListEvents(id, 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, evs)
}
