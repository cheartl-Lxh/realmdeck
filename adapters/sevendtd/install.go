package sevendtd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/installer"
)

const (
	steamCMDWinURL       = "https://steamcdn-a.akamaihd.net/client/installer/steamcmd.zip"
	steamCMDLinuxURL     = "https://steamcdn-a.akamaihd.net/client/installer/steamcmd_linux.tar.gz"
	defaultAppInfoAPIURL = "https://api.steamcmd.net/v1/info/" + AppID
)

var (
	reXMLProp       = regexp.MustCompile(`<property\s+name="([^"]+)"\s+value="([^"]*)"\s*/>`)
	reSteamProgress = regexp.MustCompile(`progress:\s*([0-9]+(?:\.[0-9]+)?)`)
)

func (a *Adapter) CheckInstalled(inst *config.Instance, instDir string) adapter.InstallStatus {
	srvDir := inst.ResolvedServerDir(instDir)
	if runtime.GOOS == "windows" {
		bin := filepath.Join(srvDir, "7DaysToDieServer.exe")
		if _, err := os.Stat(bin); err == nil {
			return adapter.InstallStatus{Installed: true, Executable: bin, Message: "服务端已就绪（7DaysToDieServer.exe）"}
		}
		return adapter.InstallStatus{
			Installed:   false,
			Message:     "未检测到七日杀服务端",
			MissingHint: "请通过 SteamCMD 自动下载或导入本地 7DaysToDieServer.exe 所在目录",
		}
	}
	for _, name := range []string{"7DaysToDieServer.x86_64", "startserver.sh"} {
		bin := filepath.Join(srvDir, name)
		if _, err := os.Stat(bin); err == nil {
			return adapter.InstallStatus{Installed: true, Executable: bin, Message: "服务端已就绪（" + name + "）"}
		}
	}
	return adapter.InstallStatus{
		Installed:   false,
		Message:     "未检测到七日杀服务端",
		MissingHint: "请通过 SteamCMD 自动下载或导入本地 7DaysToDieServer.x86_64 所在目录",
	}
}

type steamBranchInfo struct {
	BuildID     json.RawMessage `json:"buildid"`
	Description string          `json:"description"`
	PwdRequired json.RawMessage `json:"pwdrequired"`
	TimeUpdated json.RawMessage `json:"timeupdated"`
}

func rawJSONString(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var out string
		if json.Unmarshal(raw, &out) == nil {
			return out
		}
	}
	return s
}

func (a *Adapter) ListVersions(ctx context.Context) ([]adapter.VersionOption, error) {
	qCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	apiURL := a.AppInfoAPIURL
	if apiURL == "" {
		apiURL = defaultAppInfoAPIURL
	}
	client := a.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(qCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return a.Spec().Setup.Versions, nil
	}
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	resp, err := client.Do(req)
	if err != nil {
		return a.Spec().Setup.Versions, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return a.Spec().Setup.Versions, nil
	}

	var payload struct {
		Data map[string]struct {
			Depots struct {
				Branches map[string]steamBranchInfo `json:"branches"`
			} `json:"depots"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return a.Spec().Setup.Versions, nil
	}
	branches := payload.Data[AppID].Depots.Branches
	if len(branches) == 0 {
		return a.Spec().Setup.Versions, nil
	}

	type ranked struct {
		opt     adapter.VersionOption
		updated int64
		rank    int
	}
	var items []ranked
	for name, b := range branches {
		if name == "" || rawJSONString(b.PwdRequired) == "1" || rawJSONString(b.PwdRequired) == "true" {
			continue
		}
		buildID := rawJSONString(b.BuildID)
		upd, _ := strconv.ParseInt(rawJSONString(b.TimeUpdated), 10, 64)
		desc := strings.TrimSpace(b.Description)
		label := name
		rank := 1
		switch name {
		case "public":
			rank = 0
			label = "正式版 (public)"
		case "latest_experimental":
			rank = 2
			label = "实验版 (latest_experimental)"
		default:
			if desc != "" {
				label = fmt.Sprintf("%s — %s", name, desc)
			}
		}
		if buildID != "" {
			label += fmt.Sprintf(" [Build %s]", buildID)
		}
		items = append(items, ranked{
			opt:     adapter.VersionOption{ID: name, Label: label, Description: desc},
			updated: upd,
			rank:    rank,
		})
	}
	if len(items) == 0 {
		return a.Spec().Setup.Versions, nil
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].rank != items[j].rank {
			return items[i].rank < items[j].rank
		}
		if items[i].updated != items[j].updated {
			return items[i].updated > items[j].updated
		}
		return items[i].opt.ID > items[j].opt.ID
	})
	out := make([]adapter.VersionOption, 0, len(items))
	for _, it := range items {
		out = append(out, it.opt)
	}
	return out, nil
}

func (a *Adapter) InstallServer(ctx context.Context, inst *config.Instance, instDir string, opts adapter.InstallOptions, progress func(pct int, msg string)) error {
	srvDir := inst.ResolvedServerDir(instDir)
	if opts.Source == "link" {
		src := strings.TrimSpace(opts.LocalDir)
		if src == "" {
			return fmt.Errorf("local_dir is required")
		}
		if err := validateLocalServerDir(src); err != nil {
			return err
		}
		progress(100, "已关联本机七日杀服务端目录（零拷贝）")
		return nil
	}
	if opts.Source == "local" {
		src := strings.TrimSpace(opts.LocalDir)
		if src == "" {
			return fmt.Errorf("local_dir is required")
		}
		if err := validateLocalServerDir(src); err != nil {
			return err
		}
		progress(15, "正在从本地目录导入七日杀服务端文件…")
		skip := map[string]bool{"saves": true, "logs": true}
		if err := installer.CopyDirSafe(src, srvDir, skip); err != nil {
			return fmt.Errorf("import local 7dtd server: %w", err)
		}
		if st := a.CheckInstalled(inst, instDir); !st.Installed {
			return fmt.Errorf("imported directory missing server executable")
		}
		progress(100, "本地服务端导入完成")
		return nil
	}

	if opts.DataDir == "" {
		return fmt.Errorf("data_dir is required for steamcmd install")
	}
	steamBin, err := a.ensureSteamCMD(ctx, opts.DataDir, progress)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(srvDir, 0o750); err != nil {
		return err
	}

	branch := strings.TrimSpace(opts.Version)
	if branch == "" {
		branch = inst.Version
	}
	if branch == "" {
		branch = "public"
	}
	args := buildSteamCMDArgs(srvDir, branch, opts.SteamUser, opts.SteamPass)
	progress(20, fmt.Sprintf("正在通过 SteamCMD 下载七日杀服务端（分支 %s）…", branch))

	cmd := exec.CommandContext(ctx, steamBin, args...)
	cmd.Dir = filepath.Dir(steamBin)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start steamcmd: %w", err)
	}

	sc := bufio.NewScanner(stdout)
	lastPct := 20
	var tail []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if len(tail) >= 6 {
			tail = tail[1:]
		}
		tail = append(tail, line)
		if m := reSteamProgress.FindStringSubmatch(line); len(m) == 2 {
			if f, err := strconv.ParseFloat(m[1], 64); err == nil {
				pct := 20 + int(f*0.75)
				if pct > 95 {
					pct = 95
				}
				if pct > lastPct {
					lastPct = pct
				}
				progress(lastPct, line)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("steamcmd failed (%w): %s", err, strings.Join(tail, " | "))
	}
	if st := a.CheckInstalled(inst, instDir); !st.Installed {
		return fmt.Errorf("steamcmd finished but server executable not found in %s", srvDir)
	}
	progress(100, "七日杀服务端安装完成")
	return nil
}

func (a *Adapter) ensureSteamCMD(ctx context.Context, dataDir string, progress func(pct int, msg string)) (string, error) {
	scDir := filepath.Join(dataDir, "runtimes", "steamcmd")
	exeName := "steamcmd.sh"
	dlURL := steamCMDLinuxURL
	if runtime.GOOS == "windows" {
		exeName = "steamcmd.exe"
		dlURL = steamCMDWinURL
	}
	if a.SteamCMDDownloadURL != "" {
		dlURL = a.SteamCMDDownloadURL
	}
	binPath := filepath.Join(scDir, exeName)
	if _, err := os.Stat(binPath); err == nil {
		return binPath, nil
	}
	progress(5, "首次安装，正在下载 SteamCMD 运行时…")
	ext := ".tar.gz"
	if strings.HasSuffix(strings.ToLower(dlURL), ".zip") {
		ext = ".zip"
	}
	archPath := filepath.Join(scDir, "steamcmd-download"+ext)
	defer func() { _ = os.Remove(archPath) }()

	if err := installer.DownloadFile(ctx, a.HTTPClient, dlURL, archPath, func(pct int) {
		progress(5+pct/10, fmt.Sprintf("正在下载 SteamCMD（%d%%）…", pct))
	}); err != nil {
		return "", err
	}
	progress(16, "正在解压 SteamCMD…")
	if ext == ".zip" {
		if err := installer.ExtractZipSafe(archPath, scDir); err != nil {
			return "", err
		}
	} else {
		if err := installer.ExtractTarGzSafe(archPath, scDir); err != nil {
			return "", err
		}
	}
	if _, err := os.Stat(binPath); err != nil {
		return "", fmt.Errorf("steamcmd executable %s missing after extract", exeName)
	}
	return binPath, nil
}

func validateLocalServerDir(dir string) error {
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(filepath.Join(dir, "7DaysToDieServer.exe")); err != nil {
			return fmt.Errorf("目录 %s 下未找到 7DaysToDieServer.exe", dir)
		}
		return nil
	}
	for _, n := range []string{"7DaysToDieServer.x86_64", "startserver.sh"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return nil
		}
	}
	return fmt.Errorf("目录 %s 下未找到 7DaysToDieServer.x86_64 或 startserver.sh", dir)
}

func buildSteamCMDArgs(installDir, branch, user, pass string) []string {
	if strings.TrimSpace(user) == "" {
		return SteamCMDInstallArgs(installDir, branch)
	}
	args := []string{"+force_install_dir", installDir, "+login", user}
	if pass != "" {
		args = append(args, pass)
	}
	args = append(args, "+app_info_update", "1", "+app_update", AppID)
	if branch != "" && branch != "public" {
		args = append(args, "-beta", branch)
	}
	return append(args, "validate", "+quit")
}

var extraSettingKeys = []string{
	"WorldGenSize",
	"WorldGenSeed",
	"GameDifficulty",
	"DayNightLength",
	"DayLightLength",
	"BloodMoonFrequency",
	"ServerName",
	"ServerDescription",
	"ServerVisibility",
	"ServerMaxPlayerCount",
	"EACEnabled",
	"LootAbundance",
	"XPMultiplier",
	"DropOnDeath",
	"PlayerKillingMode",
}

// ListWorlds scans vanilla Data/Worlds, modpack Worlds, and GeneratedWorlds for selectable maps.
func (a *Adapter) ListWorlds(inst *config.Instance, instDir string) []adapter.FieldOption {
	srvDir := inst.ResolvedServerDir(instDir)
	saveDir := inst.ResolvedSaveDir(instDir)
	seen := map[string]bool{}
	var out []adapter.FieldOption
	addDir := func(parent, tag string) {
		entries, err := os.ReadDir(parent)
		if err != nil {
			return
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, adapter.FieldOption{
				Value: name,
				Label: fmt.Sprintf("%s (%s)", name, tag),
			})
		}
	}

	addDir(filepath.Join(srvDir, "Data", "Worlds"), "内置地图")
	for _, modsRoot := range []string{filepath.Join(instDir, "mods"), filepath.Join(srvDir, "Mods")} {
		modsEntries, err := os.ReadDir(modsRoot)
		if err != nil {
			continue
		}
		for _, me := range modsEntries {
			if me.IsDir() {
				addDir(filepath.Join(modsRoot, me.Name(), "Worlds"), "模组: "+me.Name())
			}
		}
	}
	addDir(filepath.Join(saveDir, "GeneratedWorlds"), "已生成 RWG")

	if !seen["rwg"] {
		out = append(out, adapter.FieldOption{Value: "RWG", Label: "RWG (随机生成新世界)"})
	}
	return out
}

func (a *Adapter) ReadSettings(inst *config.Instance, instDir string) (map[string]string, error) {
	out := map[string]string{
		"game_world":           inst.GameWorld,
		"game_name":            inst.GameName,
		"WorldGenSize":         "6144",
		"GameDifficulty":       "2",
		"DayNightLength":       "60",
		"DayLightLength":       "18",
		"BloodMoonFrequency":   "7",
		"ServerName":           inst.DisplayName,
		"ServerVisibility":     "2",
		"ServerMaxPlayerCount": "8",
		"EACEnabled":           "true",
		"LootAbundance":        "100",
		"XPMultiplier":         "100",
		"DropOnDeath":          "1",
		"PlayerKillingMode":    "3",
		"memory_threshold_mb":  strconv.Itoa(inst.Guard.MemoryThresholdMB),
	}
	xmlPath := filepath.Join(inst.ResolvedServerDir(instDir), "serverconfig.xml")
	raw, err := os.ReadFile(xmlPath)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	allowed := make(map[string]bool, len(extraSettingKeys))
	for _, k := range extraSettingKeys {
		allowed[k] = true
	}
	for _, m := range reXMLProp.FindAllStringSubmatch(string(raw), -1) {
		k, v := m[1], m[2]
		if allowed[k] {
			out[k] = v
		} else if k == "GameWorld" && out["game_world"] == "" {
			out["game_world"] = v
		} else if k == "GameName" && out["game_name"] == "" {
			out["game_name"] = v
		}
	}
	return out, nil
}

func (a *Adapter) ApplySettings(inst *config.Instance, instDir, saveRoot string, values map[string]string) error {
	xmlPath := filepath.Join(inst.ResolvedServerDir(instDir), "serverconfig.xml")
	if _, err := os.Stat(xmlPath); os.IsNotExist(err) {
		base := "<ServerSettings>\n</ServerSettings>\n"
		if err := writeFileAtomic(xmlPath, []byte(base)); err != nil {
			return err
		}
	}
	if err := ApplyServerConfig(xmlPath, inst, saveRoot); err != nil {
		return err
	}
	raw, err := os.ReadFile(xmlPath)
	if err != nil {
		return err
	}
	text := string(raw)
	for _, key := range extraSettingKeys {
		if v := strings.TrimSpace(values[key]); v != "" {
			if strings.ContainsAny(v, "\"<>\r\n") {
				return fmt.Errorf("invalid characters in %s", key)
			}
			text = setXMLProperty(text, key, v)
		}
	}
	if pw, ok := values["ServerPassword"]; ok && pw != "" {
		if strings.ContainsAny(pw, "\"<>\r\n") {
			return fmt.Errorf("invalid characters in ServerPassword")
		}
		text = setXMLProperty(text, "ServerPassword", pw)
	}
	return writeFileAtomic(xmlPath, []byte(text))
}
