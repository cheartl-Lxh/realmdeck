package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/backup"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/guard"
	"github.com/cheartl-Lxh/realmdeck/internal/runner"
	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

const (
	maxCrashRestarts = 3
	crashLoopWindow  = 2 * time.Minute
)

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

func (s *Server) earlyDir(id string) string {
	return filepath.Join(s.DataDir, "early", id)
}

func (s *Server) quarantineDir(id string) string {
	return filepath.Join(s.DataDir, "quarantine", id)
}

func (s *Server) instanceDirs(id, instDir, saveRoot string) adapter.InstanceDirs {
	return adapter.InstanceDirs{
		InstDir:       instDir,
		SaveRoot:      saveRoot,
		EarlyDir:      s.earlyDir(id),
		QuarantineDir: s.quarantineDir(id),
	}
}

func (s *Server) recordRuntimeEvents(id string, events []adapter.RuntimeEvent) {
	for _, ev := range events {
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id,
			EventType:  ev.EventType,
			Message:    ev.Message,
			Result:     ev.Result,
		})
	}
}

func (s *Server) saveWorld(ctx context.Context, ad adapter.Adapter, inst *config.Instance, instDir string) error {
	cc, ok := ad.(adapter.ConsoleController)
	if !ok {
		return fmt.Errorf("console controller unavailable for adapter %s", inst.Game)
	}
	if err := cc.SaveWorld(ctx, inst, instDir); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.saveWait()):
	}
	return nil
}

func (s *Server) preStartCheck(id string, ad adapter.Adapter, inst *config.Instance, instDir, saveRoot string) error {
	prep, ok := ad.(adapter.PreStartPreparer)
	if !ok {
		return nil
	}
	events, err := prep.PreStart(inst, s.instanceDirs(id, instDir, saveRoot), s.now())
	s.recordRuntimeEvents(id, events)
	return err
}

func (s *Server) startInstance(ctx context.Context, id string, fromCrash bool) (int, error) {
	yamlPath, _, _, err := s.instancePaths(id)
	if err != nil {
		return 0, err
	}
	instDir := filepath.Dir(yamlPath)
	inst, err := config.LoadInstance(yamlPath)
	if err != nil {
		return 0, err
	}
	saveRoot := inst.ResolvedSaveDir(instDir)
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

	ad := s.Adapters[inst.Game]
	var bin, workDir string
	var args []string
	switch {
	case s.ResolveCommand != nil:
		bin, args, workDir, err = s.ResolveCommand(inst, instDir)
	case ad != nil:
		if cr, ok := ad.(adapter.CommandResolver); ok {
			bin, args, workDir, err = cr.ResolveCommand(inst, instDir)
		} else {
			err = fmt.Errorf("adapter %s does not implement command resolution", inst.Game)
		}
	default:
		err = fmt.Errorf("unsupported game adapter %q", inst.Game)
	}
	if err != nil {
		rt.mu.Lock()
		rt.starting = false
		rt.mu.Unlock()
		return 0, err
	}

	stopTimeout := 60 * time.Second
	if ad != nil && ad.Spec().Lifecycle.GracefulTimeoutS > 0 {
		stopTimeout = time.Duration(ad.Spec().Lifecycle.GracefulTimeoutS) * time.Second
	}
	if s.StopTimeout > 0 {
		stopTimeout = s.StopTimeout
	}

	useStdin := ad != nil && ad.Spec().Console.Method == "stdin"
	// Capture stdout/stderr into console.log for every game so all servers run headless with live logs.
	logPath := filepath.Join(instDir, "logs", "console.log")
	mgr := runner.New(s.DataDir, s.minFree(), stopTimeout, runner.Hooks{
		EnableStdin: useStdin,
		LogPath:     logPath,
		PreStart: func(_ context.Context) error {
			return s.preStartCheck(id, ad, inst, instDir, saveRoot)
		},
		GracefulStop: func(gctx context.Context) error {
			_ = s.saveWorld(gctx, ad, inst, instDir)
			if cc, ok := ad.(adapter.ConsoleController); ok {
				return cc.GracefulStop(gctx, inst, instDir)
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
	go s.monitorInstance(monCtx, id, ad, inst, instDir, saveRoot)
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

func (s *Server) monitorInstance(ctx context.Context, id string, ad adapter.Adapter, inst *config.Instance, instDir, saveRoot string) {
	// Run logwatch, guard, and scheduled snapshots on separate loops so a slow console call
	// cannot delay early-warning snapshots or starve scheduled backups.
	var wg sync.WaitGroup
	if lm, ok := ad.(adapter.LogMonitor); ok {
		poller := lm.NewLogPoller(inst, s.instanceDirs(id, instDir, saveRoot))
		if poller != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				runTicker(ctx, s.logPollInterval(), func() { s.pollLogsOnce(id, poller) })
			}()
		}
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		runTicker(ctx, s.guardInterval(), func() { s.evalGuardOnce(ctx, id, ad, instDir) })
	}()
	go func() {
		defer wg.Done()
		runTicker(ctx, s.snapCheckInterval(), func() { s.maybeScheduledSnapshot(ctx, id, ad, instDir, saveRoot) })
	}()
	wg.Wait()
}

func (s *Server) pollLogsOnce(id string, poller func(now time.Time) []adapter.RuntimeEvent) {
	for _, ev := range poller(s.now()) {
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: ev.EventType, Message: ev.Message, Result: ev.Result,
		})
		if ev.GameReady {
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

func (s *Server) evalGuardOnce(ctx context.Context, id string, ad adapter.Adapter, instDir string) {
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
		pc, ok := ad.(adapter.PlayerController)
		if !ok {
			return 0, fmt.Errorf("online player count unavailable for adapter %s", inst.Game)
		}
		return pc.OnlineCount(ctx, inst, instDir)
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

func (s *Server) maybeScheduledSnapshot(ctx context.Context, id string, ad adapter.Adapter, instDir, _ string) {
	yamlPath, _, bakRoot, err := s.instancePaths(id)
	if err != nil {
		return
	}
	inst, err := config.LoadInstance(yamlPath)
	if err != nil || inst.Backup.IntervalHours <= 0 {
		return
	}
	saveRoot := inst.ResolvedSaveDir(instDir)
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
	_ = s.saveWorld(ctx, ad, inst, instDir)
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
