package minecraft

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/javaruntime"
)

var reListPlayers = regexp.MustCompile(`(?i)there are \d+ of a max of \d+ players online:\s*(.*)$`)

func (a *Adapter) console(inst *config.Instance) (adapter.ConsoleSink, error) {
	if a.consoleLookup == nil {
		return nil, fmt.Errorf("minecraft console controller not wired")
	}
	sink := a.consoleLookup(inst.ID)
	if sink == nil {
		return nil, fmt.Errorf("Minecraft instance %s is not running", inst.ID)
	}
	return sink, nil
}

func (a *Adapter) ResolveCommand(inst *config.Instance, instDir string) (string, []string, string, error) {
	srvDir := inst.ResolvedServerDir(instDir)
	jar := findServerJar(srvDir)
	if jar == "" {
		// Fallback to Forge/NeoForge modpack run script when no standalone jar is present.
		if sc := findStartScript(srvDir, runtime.GOOS); sc != "" {
			if runtime.GOOS == "windows" {
				return "cmd.exe", []string{"/C", sc, "nogui"}, srvDir, nil
			}
			return "/usr/bin/env", []string{"bash", sc, "nogui"}, srvDir, nil
		}
		return "", nil, "", fmt.Errorf("server.jar or run script not found in %s", srvDir)
	}
	// Resolve dataDir cleanly from <dataDir>/instances/<id>.
	dataDir := filepath.Dir(filepath.Dir(instDir))
	minJDK := javaruntime.RequiredMajor(inst.Version)
	javaBin, _, ok := javaruntime.FindLocal(minJDK, dataDir)
	if !ok {
		return "", nil, "", fmt.Errorf("未找到兼容的 Java %d+ 运行时，请先在向导第 2 步重新校验安装或安装 JDK %d", minJDK, minJDK)
	}
	memMB := inst.Guard.MemoryThresholdMB
	if memMB < 1024 {
		memMB = 4096
	}
	// Reserve ~25% of the guard RSS threshold for JVM non-heap memory (Metaspace/CodeCache/direct buffers)
	// so a healthy server does not immediately trigger guard memory restarts.
	heapMB := memMB * 3 / 4
	if heapMB < 1024 {
		heapMB = 1024
	}
	args := []string{
		fmt.Sprintf("-Xms%dM", heapMB/2),
		fmt.Sprintf("-Xmx%dM", heapMB),
		"-jar", filepath.Base(jar),
		"nogui",
	}
	return javaBin, args, srvDir, nil
}

func (a *Adapter) PreStart(inst *config.Instance, dirs adapter.InstanceDirs, _ time.Time) ([]adapter.RuntimeEvent, error) {
	srvDir := inst.ResolvedServerDir(dirs.InstDir)
	if !ReadEULAAccepted(srvDir) {
		return nil, fmt.Errorf("尚未同意 Minecraft EULA（请在向导第 3 步确认同意）")
	}
	if err := os.MkdirAll(filepath.Join(dirs.InstDir, "logs"), 0o750); err != nil {
		return nil, err
	}
	if err := WriteProperties(filepath.Join(srvDir, "server.properties"), inst, nil); err != nil {
		return nil, err
	}
	return nil, nil
}

func (a *Adapter) ExecCommand(ctx context.Context, inst *config.Instance, _ string, command string) (string, error) {
	sink, err := a.console(inst)
	if err != nil {
		return "", err
	}
	cmd := strings.TrimPrefix(strings.TrimSpace(command), "/")
	if cmd == "" {
		return "", fmt.Errorf("command is empty")
	}
	return sink.SendCommand(ctx, cmd)
}

func (a *Adapter) SaveWorld(ctx context.Context, inst *config.Instance, instDir string) error {
	_, err := a.ExecCommand(ctx, inst, instDir, "save-all flush")
	return err
}

func (a *Adapter) GracefulStop(ctx context.Context, inst *config.Instance, instDir string) error {
	sink, err := a.console(inst)
	if err != nil {
		return nil
	}
	_, err = sink.SendCommand(ctx, "stop")
	return err
}

func (a *Adapter) NewLogPoller(inst *config.Instance, dirs adapter.InstanceDirs) func(now time.Time) []adapter.RuntimeEvent {
	return NewLogWatcher(inst.ResolvedServerDir(dirs.InstDir)).Poll
}

func (a *Adapter) OnlineCount(ctx context.Context, inst *config.Instance, instDir string) (int, error) {
	players, err := a.ListOnlinePlayers(ctx, inst, instDir)
	if err != nil {
		return 0, err
	}
	return len(players), nil
}

func (a *Adapter) ListOnlinePlayers(ctx context.Context, inst *config.Instance, instDir string) ([]adapter.OnlinePlayer, error) {
	out, err := a.ExecCommand(ctx, inst, instDir, "list")
	if err != nil {
		return nil, err
	}
	return ParseListOutput(out), nil
}

func ParseListOutput(out string) []adapter.OnlinePlayer {
	var players []adapter.OnlinePlayer
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		m := reListPlayers.FindStringSubmatch(line)
		if len(m) != 2 {
			continue
		}
		for _, raw := range strings.Split(m[1], ",") {
			name := strings.TrimSpace(raw)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			players = append(players, adapter.OnlinePlayer{ID: name, Name: name})
		}
	}
	return players
}

func (a *Adapter) BuildPlayerAction(req adapter.PlayerActionRequest) (adapter.Command, map[string]string, error) {
	switch req.Action {
	case "kick":
		return adapter.Command{ID: "kick", Template: `kick {{player}} {{reason}}`},
			map[string]string{"player": req.Player, "reason": req.Reason}, nil
	case "ban":
		return adapter.Command{ID: "ban", Template: `ban {{player}} {{reason}}`},
			map[string]string{"player": req.Player, "reason": req.Reason}, nil
	case "unban":
		return adapter.Command{ID: "pardon", Template: `pardon {{player}}`},
			map[string]string{"player": req.Player}, nil
	case "whitelist":
		return adapter.Command{ID: "whitelist", Template: `whitelist add {{player}}`},
			map[string]string{"player": req.Player}, nil
	case "broadcast":
		return adapter.Command{ID: "say", Template: `say {{message}}`},
			map[string]string{"message": req.Message}, nil
	default:
		return adapter.Command{}, nil, fmt.Errorf("unsupported minecraft player action %q", req.Action)
	}
}
