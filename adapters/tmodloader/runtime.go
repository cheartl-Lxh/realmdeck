package tmodloader

import (
	"context"
	"fmt"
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
)

var rePlayerAddr = regexp.MustCompile(`^(.+?)\s*\(\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\)$`)

func (a *Adapter) console(inst *config.Instance) (adapter.ConsoleSink, error) {
	if a.consoleLookup == nil {
		return nil, fmt.Errorf("tmodloader console controller not wired")
	}
	sink := a.consoleLookup(inst.ID)
	if sink == nil {
		return nil, fmt.Errorf("tModLoader instance %s is not running", inst.ID)
	}
	return sink, nil
}

func (a *Adapter) ResolveCommand(inst *config.Instance, instDir string) (string, []string, string, error) {
	srvDir := inst.ResolvedServerDir(instDir)
	saveRoot := inst.ResolvedSaveDir(instDir)
	cfgPath := filepath.Join(srvDir, "serverconfig.txt")

	var serverArgs []string
	if runtime.GOOS == "windows" {
		// Launch dotnet directly when already bootstrapped so stdin/stdout pipe cleanly without shell wrappers.
		localDotnet := filepath.Join(srvDir, "dotnet", "dotnet.exe")
		dllPath := filepath.Join(srvDir, "tModLoader.dll")
		if _, err := os.Stat(localDotnet); err == nil {
			if _, err := os.Stat(dllPath); err == nil {
				args := append([]string{"tModLoader.dll", "-server", "-nosteam"}, buildServerArgs(inst, saveRoot, cfgPath)...)
				return localDotnet, args, srvDir, nil
			}
		}
		batPath := filepath.Join(srvDir, "start-tModLoaderServer.bat")
		if _, err := os.Stat(batPath); err != nil {
			return "", nil, "", fmt.Errorf("start-tModLoaderServer.bat or dotnet/dotnet.exe not found in %s", srvDir)
		}
		serverArgs = append([]string{"/C", batPath, "-nosteam"}, buildServerArgs(inst, saveRoot, cfgPath)...)
		return "cmd.exe", serverArgs, srvDir, nil
	}

	localDotnet := filepath.Join(srvDir, "dotnet", "dotnet")
	dllPath := filepath.Join(srvDir, "tModLoader.dll")
	if _, err := os.Stat(localDotnet); err == nil {
		if _, err := os.Stat(dllPath); err == nil {
			args := append([]string{"tModLoader.dll", "-server", "-nosteam"}, buildServerArgs(inst, saveRoot, cfgPath)...)
			return localDotnet, args, srvDir, nil
		}
	}
	shPath := filepath.Join(srvDir, "start-tModLoaderServer.sh")
	if _, err := os.Stat(shPath); err != nil {
		return "", nil, "", fmt.Errorf("start-tModLoaderServer.sh or dotnet/dotnet not found in %s", srvDir)
	}
	args := append([]string{shPath, "-nosteam"}, buildServerArgs(inst, saveRoot, cfgPath)...)
	return "/usr/bin/env", append([]string{"bash"}, args...), srvDir, nil
}

func buildServerArgs(inst *config.Instance, saveRoot, cfgPath string) []string {
	args := []string{
		"-config", cfgPath,
		"-tmlsavedirectory", saveRoot,
	}
	if inst.Ports.GameTCP > 0 {
		args = append(args, "-port", strconv.Itoa(inst.Ports.GameTCP))
	}
	if worldPath, stem := resolveWorldTarget(inst, saveRoot); worldPath != "" {
		args = append(args, "-world", worldPath)
		if _, err := os.Stat(worldPath); os.IsNotExist(err) {
			args = append(args, "-autocreate", "2", "-worldname", stem)
		}
	}
	return args
}

func (a *Adapter) PreStart(inst *config.Instance, dirs adapter.InstanceDirs, _ time.Time) ([]adapter.RuntimeEvent, error) {
	srvDir := inst.ResolvedServerDir(dirs.InstDir)
	for _, dir := range []string{
		dirs.SaveRoot,
		filepath.Join(dirs.SaveRoot, "Worlds"),
		filepath.Join(dirs.SaveRoot, "Mods"),
		filepath.Join(dirs.InstDir, "logs"),
	} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	cfgPath := filepath.Join(srvDir, "serverconfig.txt")
	if err := EnsureServerConfig(cfgPath, dirs.SaveRoot, inst, nil); err != nil {
		return nil, err
	}
	synced, removed, err := mods.SyncTModsToServerDir(dirs.InstDir, filepath.Join(dirs.SaveRoot, "Mods"))
	if err != nil {
		return nil, err
	}
	if synced > 0 || removed > 0 {
		return []adapter.RuntimeEvent{{
			EventType: "mods_synced",
			Message:   fmt.Sprintf("tmod synced=%d removed=%d", synced, removed),
			Result:    "ok",
		}}, nil
	}
	return nil, nil
}

func (a *Adapter) ExecCommand(ctx context.Context, inst *config.Instance, _ string, command string) (string, error) {
	sink, err := a.console(inst)
	if err != nil {
		return "", err
	}
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return "", fmt.Errorf("command is empty")
	}
	// Vanilla/tModLoader dedicated server stdin expects commands without a leading slash.
	cmd = strings.TrimPrefix(cmd, "/")
	if strings.HasPrefix(strings.ToLower(cmd), "say ") {
		msg := strings.TrimSpace(cmd[4:])
		if len(msg) >= 2 && msg[0] == '"' && msg[len(msg)-1] == '"' {
			msg = msg[1 : len(msg)-1]
		}
		cmd = "say " + msg
	}
	return sink.SendCommand(ctx, cmd)
}

func (a *Adapter) SaveWorld(ctx context.Context, inst *config.Instance, instDir string) error {
	_, err := a.ExecCommand(ctx, inst, instDir, "save")
	return err
}

func (a *Adapter) GracefulStop(ctx context.Context, inst *config.Instance, instDir string) error {
	sink, err := a.console(inst)
	if err != nil {
		return nil
	}
	_, err = sink.SendCommand(ctx, "exit")
	return err
}

func (a *Adapter) NewLogPoller(inst *config.Instance, dirs adapter.InstanceDirs) func(now time.Time) []adapter.RuntimeEvent {
	return NewLogWatcher(dirs.InstDir, inst.ResolvedServerDir(dirs.InstDir)).Poll
}

func (a *Adapter) OnlineCount(ctx context.Context, inst *config.Instance, instDir string) (int, error) {
	players, err := a.ListOnlinePlayers(ctx, inst, instDir)
	if err != nil {
		return 0, err
	}
	return len(players), nil
}

func (a *Adapter) ListOnlinePlayers(ctx context.Context, inst *config.Instance, instDir string) ([]adapter.OnlinePlayer, error) {
	out, err := a.ExecCommand(ctx, inst, instDir, "playing")
	if err != nil {
		return nil, err
	}
	return ParsePlayingOutput(out), nil
}

// ParsePlayingOutput extracts sanitized player names from tModLoader `playing` console output,
// stripping any client IP addresses.
func ParsePlayingOutput(out string) []adapter.OnlinePlayer {
	var players []adapter.OnlinePlayer
	seen := map[string]bool{}
	for _, raw := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "no players connected") ||
			strings.Contains(lower, "player connected") ||
			strings.Contains(lower, "players connected") ||
			strings.HasPrefix(lower, ":") {
			continue
		}
		name := line
		if m := rePlayerAddr.FindStringSubmatch(line); len(m) == 2 {
			name = strings.TrimSpace(m[1])
		} else {
			continue
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		players = append(players, adapter.OnlinePlayer{
			ID:   name,
			Name: name,
		})
	}
	return players
}

func (a *Adapter) BuildPlayerAction(req adapter.PlayerActionRequest) (adapter.Command, map[string]string, error) {
	switch req.Action {
	case "kick":
		return adapter.Command{ID: "kick", Template: `kick {{player}}`},
			map[string]string{"player": req.Player}, nil
	case "ban":
		return adapter.Command{ID: "ban", Template: `ban {{player}}`},
			map[string]string{"player": req.Player}, nil
	case "broadcast":
		return adapter.Command{ID: "say", Template: `say {{message}}`},
			map[string]string{"message": req.Message}, nil
	default:
		return adapter.Command{}, nil, fmt.Errorf("unsupported player action")
	}
}
