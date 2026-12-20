package tshock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func (a *Adapter) restClient(inst *config.Instance, instDir string) (*RestClient, error) {
	if inst.Ports.WebDashboardTCP <= 0 {
		return nil, fmt.Errorf("tshock REST API port disabled")
	}
	cfgPath := filepath.Join(inst.ResolvedServerDir(instDir), "tshock", "config.json")
	token := ReadRestToken(cfgPath)
	return &RestClient{
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d", inst.Ports.WebDashboardTCP),
		Token:   token,
		Timeout: 5 * time.Second,
	}, nil
}

func binaryCandidates() []string {
	if runtime.GOOS == "windows" {
		return []string{"TShock.Server.exe", "TerrariaServer.exe", "TShock.Server"}
	}
	return []string{"TShock.Server", "TShock.Server.exe", "TerrariaServer.exe"}
}

func (a *Adapter) ResolveCommand(inst *config.Instance, instDir string) (string, []string, string, error) {
	srvDir := inst.ResolvedServerDir(instDir)
	bin := ""
	for _, c := range binaryCandidates() {
		p := filepath.Join(srvDir, c)
		if _, err := os.Stat(p); err == nil {
			bin = p
			break
		}
	}
	if bin == "" {
		return "", nil, "", fmt.Errorf("TShock server executable not found in %s", srvDir)
	}

	saveRoot := inst.ResolvedSaveDir(instDir)
	args := []string{
		"-configpath", filepath.Join(srvDir, "tshock"),
		"-worldpath", saveRoot,
		"-logpath", filepath.Join(instDir, "logs"),
	}
	if inst.Ports.GameTCP > 0 {
		args = append(args, "-port", strconv.Itoa(inst.Ports.GameTCP))
	}
	worldRaw := strings.TrimSpace(inst.GameName)
	if worldRaw == "" {
		worldRaw = strings.TrimSpace(inst.GameWorld)
	}
	if worldRaw != "" {
		if filepath.Base(worldRaw) != worldRaw || worldRaw == "." || worldRaw == ".." || strings.ContainsAny(worldRaw, `/\:`) {
			return "", nil, "", fmt.Errorf("invalid world name %q", worldRaw)
		}
		worldFile := worldRaw
		if !strings.HasSuffix(strings.ToLower(worldFile), ".wld") {
			worldFile += ".wld"
		}
		stem := strings.TrimSuffix(worldFile, filepath.Ext(worldFile))
		worldPath := filepath.Join(saveRoot, worldFile)
		args = append(args, "-world", worldPath)
		if _, err := os.Stat(worldPath); os.IsNotExist(err) {
			args = append(args, "-autocreate", "2", "-worldname", stem)
		}
	}
	return bin, args, srvDir, nil
}

func (a *Adapter) PreStart(inst *config.Instance, dirs adapter.InstanceDirs, _ time.Time) ([]adapter.RuntimeEvent, error) {
	srvDir := inst.ResolvedServerDir(dirs.InstDir)
	for _, dir := range []string{
		dirs.SaveRoot,
		filepath.Join(srvDir, "tshock"),
		filepath.Join(dirs.InstDir, "logs"),
	} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	cfgPath := filepath.Join(srvDir, "tshock", "config.json")
	if _, err := EnsureConfig(cfgPath, inst); err != nil {
		return nil, err
	}
	synced, removed, err := SyncPlugins(dirs.InstDir, filepath.Join(srvDir, "ServerPlugins"))
	if err != nil {
		return nil, err
	}
	if synced > 0 || removed > 0 {
		return []adapter.RuntimeEvent{{
			EventType: "plugins_synced",
			Message:   fmt.Sprintf("synced=%d removed=%d", synced, removed),
			Result:    "ok",
		}}, nil
	}
	return nil, nil
}

func (a *Adapter) ExecCommand(ctx context.Context, inst *config.Instance, instDir, command string) (string, error) {
	rc, err := a.restClient(inst, instDir)
	if err != nil {
		return "", err
	}
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return "", fmt.Errorf("command is empty")
	}
	// Strip outer quotes for say "..." and route via broadcast so chat stays quote-free.
	if strings.HasPrefix(strings.ToLower(cmd), "say ") {
		msg := strings.TrimSpace(cmd[4:])
		if len(msg) >= 2 && msg[0] == '"' && msg[len(msg)-1] == '"' {
			msg = msg[1 : len(msg)-1]
		}
		return rc.Broadcast(ctx, msg)
	}
	if !strings.HasPrefix(cmd, "/") {
		cmd = "/" + cmd
	}
	return rc.RawCmd(ctx, cmd)
}

func (a *Adapter) SaveWorld(ctx context.Context, inst *config.Instance, instDir string) error {
	rc, err := a.restClient(inst, instDir)
	if err != nil {
		return err
	}
	return rc.SaveWorld(ctx)
}

func (a *Adapter) GracefulStop(ctx context.Context, inst *config.Instance, instDir string) error {
	if inst.Ports.WebDashboardTCP <= 0 {
		return nil
	}
	rc, err := a.restClient(inst, instDir)
	if err != nil {
		return err
	}
	return rc.Shutdown(ctx, true)
}

func (a *Adapter) NewLogPoller(inst *config.Instance, dirs adapter.InstanceDirs) func(now time.Time) []adapter.RuntimeEvent {
	return NewLogWatcherIn(dirs.InstDir, inst.ResolvedServerDir(dirs.InstDir)).Poll
}

func (a *Adapter) OnlineCount(ctx context.Context, inst *config.Instance, instDir string) (int, error) {
	rc, err := a.restClient(inst, instDir)
	if err != nil {
		return 0, err
	}
	list, err := rc.PlayersList(ctx)
	if err != nil {
		return 0, err
	}
	return len(list), nil
}

func (a *Adapter) ListOnlinePlayers(ctx context.Context, inst *config.Instance, instDir string) ([]adapter.OnlinePlayer, error) {
	rc, err := a.restClient(inst, instDir)
	if err != nil {
		return nil, err
	}
	list, err := rc.PlayersList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]adapter.OnlinePlayer, 0, len(list))
	for _, p := range list {
		name := strings.TrimSpace(p.Nickname)
		if name == "" {
			name = strings.TrimSpace(p.Username)
		}
		out = append(out, adapter.OnlinePlayer{
			ID:       name,
			Name:     name,
			Group:    p.Group,
			LoggedIn: strings.TrimSpace(p.Username) != "",
		})
	}
	return out, nil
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
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "banned by admin"
		}
		return adapter.Command{ID: "ban", Template: `ban add {{player}} "{{reason}}"`},
			map[string]string{"player": req.Player, "reason": reason}, nil
	case "unban":
		return adapter.Command{ID: "unban", Template: `ban del {{player}}`},
			map[string]string{"player": req.Player}, nil
	case "mute":
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "muted by admin"
		}
		return adapter.Command{ID: "mute", Template: `mute {{player}} "{{reason}}"`},
			map[string]string{"player": req.Player, "reason": reason}, nil
	case "give_item":
		count := strings.TrimSpace(req.Count)
		if count == "" {
			count = "1"
		}
		return adapter.Command{ID: "give", Template: `give {{item}} {{player}} {{count}}`},
			map[string]string{"item": req.Item, "player": req.Player, "count": count}, nil
	case "broadcast":
		return adapter.Command{ID: "say", Template: `say "{{message}}"`},
			map[string]string{"message": req.Message}, nil
	default:
		return adapter.Command{}, nil, fmt.Errorf("unsupported player action")
	}
}
