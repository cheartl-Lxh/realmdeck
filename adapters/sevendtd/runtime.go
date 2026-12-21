package sevendtd

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/mods"
	"github.com/cheartl-Lxh/realmdeck/internal/players"
)

var reTelnetPassword = regexp.MustCompile(`(?m)^[^<]*<property\s+name="TelnetPassword"\s+value="([^"]*)"\s*/>`)

func (a *Adapter) telnetClient(inst *config.Instance, instDir string) *TelnetClient {
	if inst.Ports.TelnetTCP <= 0 {
		return nil
	}
	pw := ""
	if a.TelnetPasswordFn != nil {
		pw = a.TelnetPasswordFn(inst, instDir)
	} else {
		pw = readTelnetPassword(filepath.Join(inst.ResolvedServerDir(instDir), "serverconfig.xml"))
	}
	return &TelnetClient{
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

func (a *Adapter) ResolveCommand(inst *config.Instance, instDir string) (string, []string, string, error) {
	srvDir := inst.ResolvedServerDir(instDir)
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

func (a *Adapter) PreStart(inst *config.Instance, dirs adapter.InstanceDirs, now time.Time) ([]adapter.RuntimeEvent, error) {
	srvDir := inst.ResolvedServerDir(dirs.InstDir)
	xmlPath := filepath.Join(srvDir, "serverconfig.xml")
	if _, err := os.Stat(xmlPath); err == nil {
		if err := ApplyServerConfig(xmlPath, inst, dirs.SaveRoot); err != nil {
			return nil, err
		}
	}
	var events []adapter.RuntimeEvent
	// Align RealmDeck's managed mods/ & mods_disabled/ with 7dtd's <serverDir>/Mods/.
	if synced, removed, err := mods.SyncToServerDir(dirs.InstDir, filepath.Join(srvDir, "Mods")); err != nil {
		return events, fmt.Errorf("sync mods to server dir: %w", err)
	} else if synced > 0 || removed > 0 {
		events = append(events, adapter.RuntimeEvent{
			EventType: "mods_synced",
			Message:   fmt.Sprintf("synced=%d removed=%d", synced, removed),
			Result:    "ok",
		})
	}
	for _, rd := range findRegionDirs(dirs.SaveRoot) {
		if moved, err := QuarantineErrorBackups(rd, dirs.QuarantineDir); err == nil && moved > 0 {
			events = append(events, adapter.RuntimeEvent{
				EventType: "error_backup_quarantined",
				Message:   fmt.Sprintf("quarantined %d error_backup_* files from %s", moved, rd),
			})
		}
		reports, err := InspectRegionDir(rd)
		if err != nil {
			return events, fmt.Errorf("inspect region dir %s: %w", rd, err)
		}
		for _, rep := range reports {
			if rep.Healthy() {
				continue
			}
			// Never auto-delete .7rg: restore from early snapshot or L1 header repair only.
			res, err := RepairRegion(rep.Path, dirs.EarlyDir, dirs.QuarantineDir, now)
			if err != nil {
				return events, fmt.Errorf("repair region %s: %w", rep.Name, err)
			}
			events = append(events, adapter.RuntimeEvent{
				EventType: "region_repaired",
				Message:   fmt.Sprintf("%s action=%s backup=%s", rep.Name, res.Action, filepath.Base(res.BackupPath)),
				Result:    "ok",
			})
		}
	}
	return events, nil
}

func (a *Adapter) ExecCommand(ctx context.Context, inst *config.Instance, instDir, command string) (string, error) {
	tc := a.telnetClient(inst, instDir)
	if tc == nil {
		return "", fmt.Errorf("telnet disabled for instance")
	}
	return tc.Exec(ctx, command)
}

func (a *Adapter) SaveWorld(ctx context.Context, inst *config.Instance, instDir string) error {
	_, err := a.ExecCommand(ctx, inst, instDir, "saveworld")
	return err
}

func (a *Adapter) GracefulStop(ctx context.Context, inst *config.Instance, instDir string) error {
	tc := a.telnetClient(inst, instDir)
	if tc == nil {
		return nil
	}
	_, err := tc.Exec(ctx, "shutdown")
	return err
}

func (a *Adapter) NewLogPoller(inst *config.Instance, dirs adapter.InstanceDirs) func(now time.Time) []adapter.RuntimeEvent {
	watcher := NewLogWatcher(findLogPath(dirs.InstDir, inst.ResolvedServerDir(dirs.InstDir)), 60*time.Second)
	return func(now time.Time) []adapter.RuntimeEvent {
		var out []adapter.RuntimeEvent
		events, err := watcher.Poll(now, func(ev LogEvent) {
			if ev.RegionFile == "" {
				return
			}
			if sev := captureEarlySnapshot(dirs.SaveRoot, dirs.EarlyDir, ev.RegionFile); sev != nil {
				out = append(out, *sev)
			}
		})
		if err != nil {
			return out
		}
		for _, ev := range events {
			msg := ev.RawLine
			if ev.Kind == EventFellThrough && ev.RegionFile != "" {
				// Report-only per V1.6/R-02: never auto-delete region files.
				msg = fmt.Sprintf("[report-only] region=%s %s", ev.RegionFile, ev.RawLine)
			}
			out = append(out, adapter.RuntimeEvent{
				EventType: string(ev.Kind),
				Message:   msg,
				GameReady: ev.Kind == EventGameReady,
			})
		}
		return out
	}
}

func (a *Adapter) OnlineCount(ctx context.Context, inst *config.Instance, instDir string) (int, error) {
	out, err := a.ExecCommand(ctx, inst, instDir, "lpi")
	if err != nil {
		return 0, err
	}
	return ParsePlayerCount(out)
}

func (a *Adapter) ListOnlinePlayers(ctx context.Context, inst *config.Instance, instDir string) ([]adapter.OnlinePlayer, error) {
	out, err := a.ExecCommand(ctx, inst, instDir, "lpi")
	if err != nil {
		return nil, err
	}
	list, err := ParseOnlinePlayers(out)
	if err != nil {
		return nil, err
	}
	res := make([]adapter.OnlinePlayer, 0, len(list))
	for _, p := range list {
		res = append(res, adapter.OnlinePlayer{
			ID:         p.ID,
			Name:       p.Name,
			Pos:        p.Pos,
			Health:     p.Health,
			Deaths:     p.Deaths,
			Zombies:    p.Zombies,
			Level:      p.Level,
			PlatformID: p.PlatformID,
			Ping:       p.Ping,
		})
	}
	return res, nil
}

func (a *Adapter) BuildPlayerAction(req adapter.PlayerActionRequest) (adapter.Command, map[string]string, error) {
	switch req.Action {
	case "kick":
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "kicked by admin"
		}
		return adapter.Command{ID: "kick", Template: `kick {{player}} "{{reason}}"`},
			map[string]string{"player": req.Player, "reason": reason}, nil
	case "ban":
		amount := strings.TrimSpace(req.Amount)
		if amount == "" {
			amount = "1"
		}
		unit := strings.TrimSpace(req.Unit)
		if unit == "" {
			unit = "days"
		}
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "banned by admin"
		}
		return adapter.Command{ID: "ban", Template: `ban add {{player}} {{amount}} {{unit}} "{{reason}}"`},
			map[string]string{"player": req.Player, "amount": amount, "unit": unit, "reason": reason}, nil
	case "unban":
		return adapter.Command{ID: "unban", Template: `ban remove {{player}}`},
			map[string]string{"player": req.Player}, nil
	case "whitelist":
		return adapter.Command{ID: "whitelist", Template: `whitelist add {{player}}`},
			map[string]string{"player": req.Player}, nil
	case "teleport":
		return adapter.Command{ID: "teleport", Template: `teleportplayer {{player}} {{target}}`},
			map[string]string{"player": req.Player, "target": req.Target}, nil
	case "give_item":
		count := strings.TrimSpace(req.Count)
		if count == "" {
			count = "1"
		}
		if q := strings.TrimSpace(req.Quality); q != "" {
			qv, err := strconv.Atoi(q)
			if err != nil || qv <= 0 {
				return adapter.Command{}, nil, fmt.Errorf("invalid item quality %q", req.Quality)
			}
			return adapter.Command{ID: "give", Template: `give {{player}} {{item}} {{count}} {{quality}}`},
				map[string]string{"player": req.Player, "item": req.Item, "count": count, "quality": q}, nil
		}
		return adapter.Command{ID: "give", Template: `give {{player}} {{item}} {{count}}`},
			map[string]string{"player": req.Player, "item": req.Item, "count": count}, nil
	case "broadcast":
		return adapter.Command{ID: "say", Template: `say "{{message}}"`},
			map[string]string{"message": req.Message}, nil
	default:
		return adapter.Command{}, nil, fmt.Errorf("unsupported player action")
	}
}

func (a *Adapter) BuildItemCatalog(inst *config.Instance, instDir string) ([]adapter.ItemEntry, error) {
	items, err := BuildItemCatalog(inst.ResolvedServerDir(instDir), filepath.Join(instDir, "mods"))
	if err != nil {
		return nil, err
	}
	out := make([]adapter.ItemEntry, 0, len(items))
	for _, it := range items {
		out = append(out, adapter.ItemEntry{
			ItemID:      it.ItemID,
			DisplayName: it.DisplayName,
			IconPath:    it.IconPath,
			ModSource:   it.ModSource,
		})
	}
	return out, nil
}

func (a *Adapter) ResolveIconFile(inst *config.Instance, instDir, filename string) (string, error) {
	return ResolveIconFile(inst.ResolvedServerDir(instDir), filepath.Join(instDir, "mods"), filename)
}

func (a *Adapter) InventoryStatus(inst *config.Instance, instDir string) adapter.InventoryStatus {
	det := players.DetectServerKitIn(instDir, inst.ResolvedServerDir(instDir), inst.ServerKitURL)
	return adapter.InventoryStatus{
		ServerKitInstalled: det.ServerKitInstalled,
		HarmonyInstalled:   det.HarmonyInstalled,
		ServerKitURL:       det.ServerKitURL,
		InventoryAvailable: det.InventoryAvailable,
		SetupSupported:     true,
		Note:               det.Note,
	}
}

func (a *Adapter) FetchInventory(ctx context.Context, inst *config.Instance, instDir, playerID string) (any, error) {
	user := strings.TrimSpace(inst.ServerKitUser)
	pass := inst.ServerKitPass
	if user == "" || pass == "" {
		_, cfgUser, cfgPass := players.ReadServerKitAppSettings(instDir, inst.ResolvedServerDir(instDir))
		if user == "" {
			user = cfgUser
		}
		if pass == "" {
			pass = cfgPass
		}
	}
	return players.FetchInventoryWithAuth(ctx, inst.ServerKitURL, user, pass, playerID)
}

func findLogPath(instDir, srvDir string) string {
	candidates := []string{
		filepath.Join(srvDir, "output_log_dedi.txt"),
		filepath.Join(srvDir, "7DaysToDieServer_Data", "output_log_dedi.txt"),
		filepath.Join(instDir, "logs", "output_log_dedi.txt"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return candidates[0]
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

func captureEarlySnapshot(saveRoot, earlyDir, regionFile string) *adapter.RuntimeEvent {
	if filepath.Base(regionFile) != regionFile {
		return nil
	}
	dst := filepath.Join(earlyDir, regionFile+".early.bak")
	// Keep the earliest healthy copy so later corruption cannot overwrite it.
	if rep, err := InspectRegion(dst); err == nil && rep.Healthy() {
		return nil
	}
	for _, rd := range findRegionDirs(saveRoot) {
		src := filepath.Join(rd, regionFile)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyFileAtomic(src, dst); err != nil {
			return &adapter.RuntimeEvent{
				EventType: "early_warning_snapshot_failed",
				Message:   regionFile + ": " + err.Error(),
				Result:    "error",
			}
		}
		return &adapter.RuntimeEvent{
			EventType: "early_warning_snapshot",
			Message:   fmt.Sprintf("captured %s", filepath.Base(dst)),
			Result:    "ok",
		}
	}
	return nil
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
