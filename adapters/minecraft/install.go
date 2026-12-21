package minecraft

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/installer"
	"github.com/cheartl-Lxh/realmdeck/internal/javaruntime"
)

const defaultFabricMetaAPI = "https://meta.fabricmc.net/v2"

func findServerJar(srvDir string) string {
	for _, name := range []string{"server.jar", "fabric-server-launch.jar", "fabric-server.jar"} {
		p := filepath.Join(srvDir, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	entries, err := os.ReadDir(srvDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		lower := strings.ToLower(e.Name())
		if strings.HasSuffix(lower, ".jar") &&
			(strings.Contains(lower, "fabric") ||
				strings.Contains(lower, "forge") ||
				strings.Contains(lower, "neoforge") ||
				strings.Contains(lower, "quilt") ||
				strings.Contains(lower, "server")) {
			return filepath.Join(srvDir, e.Name())
		}
	}
	return ""
}

func findStartScript(srvDir, goOS string) string {
	names := []string{"run.sh", "start.sh"}
	if goOS == "windows" {
		names = []string{"run.bat", "start.bat"}
	}
	for _, n := range names {
		p := filepath.Join(srvDir, n)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func (a *Adapter) CheckInstalled(inst *config.Instance, instDir string) adapter.InstallStatus {
	srvDir := inst.ResolvedServerDir(instDir)
	if jar := findServerJar(srvDir); jar != "" {
		return adapter.InstallStatus{
			Installed:  true,
			Executable: jar,
			Message:    fmt.Sprintf("Minecraft 模组服务端已就绪（%s）", filepath.Base(jar)),
		}
	}
	for _, sc := range []string{"run.bat", "run.sh", "start.bat", "start.sh"} {
		p := filepath.Join(srvDir, sc)
		if _, err := os.Stat(p); err == nil {
			return adapter.InstallStatus{
				Installed:  true,
				Executable: p,
				Message:    fmt.Sprintf("Minecraft 整合包服务端脚本已就绪（%s）", sc),
			}
		}
	}
	return adapter.InstallStatus{
		Installed:   false,
		Message:     "未检测到 Minecraft 模组服务端核心",
		MissingHint: "可一键下载 Fabric 服务端核心，或导入整合包服务端 / 上传客户端整合包自动转换",
	}
}

func (a *Adapter) metaBase() string {
	if strings.TrimSpace(a.FabricMetaBase) != "" {
		return strings.TrimRight(a.FabricMetaBase, "/")
	}
	return defaultFabricMetaAPI
}

func (a *Adapter) httpClient() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (a *Adapter) fetchFabricGameVersions(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.metaBase()+"/versions/game", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Fabric Meta API returned HTTP %d", resp.StatusCode)
	}
	var payload []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	var out []string
	for _, it := range payload {
		if it.Stable && strings.TrimSpace(it.Version) != "" {
			out = append(out, strings.TrimSpace(it.Version))
		}
	}
	return out, nil
}

func (a *Adapter) ListVersions(ctx context.Context) ([]adapter.VersionOption, error) {
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	vers, err := a.fetchFabricGameVersions(qCtx)
	if err != nil || len(vers) == 0 {
		return a.Spec().Setup.Versions, nil
	}
	opts := []adapter.VersionOption{
		{ID: "latest", Label: "最新稳定版 (Fabric · latest)", Description: "自动选择 Fabric 官方最新正式 MC 版本"},
	}
	limit := 20
	if len(vers) < limit {
		limit = len(vers)
	}
	for i := 0; i < limit; i++ {
		opts = append(opts, adapter.VersionOption{ID: vers[i], Label: "Fabric · MC " + vers[i]})
	}
	return opts, nil
}

func (a *Adapter) resolveFabricVersions(ctx context.Context, version string) (mcVer, loaderVer, installerVer string, err error) {
	mcVer = strings.TrimSpace(version)
	if mcVer == "" || mcVer == "latest" || mcVer == "public" {
		vers, fErr := a.fetchFabricGameVersions(ctx)
		if fErr != nil || len(vers) == 0 {
			return "", "", "", fmt.Errorf("获取 Fabric 游戏版本失败: %v", fErr)
		}
		mcVer = vers[0]
	}

	getLatest := func(path string) (string, error) {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, a.metaBase()+path, nil)
		if rErr != nil {
			return "", rErr
		}
		req.Header.Set("User-Agent", "RealmDeck/0.5")
		resp, dErr := a.httpClient().Do(req)
		if dErr != nil {
			return "", dErr
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("Fabric Meta API %s returned HTTP %d", path, resp.StatusCode)
		}
		var list []struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
			return "", err
		}
		for _, it := range list {
			if it.Stable && it.Version != "" {
				return it.Version, nil
			}
		}
		if len(list) > 0 {
			return list[0].Version, nil
		}
		return "", fmt.Errorf("empty version list from %s", path)
	}

	loaderVer, err = getLatest("/versions/loader")
	if err != nil {
		return "", "", "", err
	}
	installerVer, err = getLatest("/versions/installer")
	if err != nil {
		return "", "", "", err
	}
	return mcVer, loaderVer, installerVer, nil
}

func (a *Adapter) InstallServer(ctx context.Context, inst *config.Instance, instDir string, opts adapter.InstallOptions, progress func(pct int, msg string)) error {
	if progress == nil {
		progress = func(int, string) {}
	}
	srvDir := inst.ResolvedServerDir(instDir)
	if opts.Source == "link" {
		if findServerJar(opts.LocalDir) == "" && findStartScript(opts.LocalDir, "windows") == "" && findStartScript(opts.LocalDir, "linux") == "" {
			return fmt.Errorf("目录 %s 中未找到服务端核心 JAR 或 run.bat/run.sh", opts.LocalDir)
		}
		progress(100, "已关联本地 Minecraft 模组服务端目录")
		return nil
	}
	if opts.Source == "local" {
		if findServerJar(opts.LocalDir) == "" && findStartScript(opts.LocalDir, "windows") == "" && findStartScript(opts.LocalDir, "linux") == "" {
			return fmt.Errorf("目录 %s 中未找到服务端核心 JAR 或 run.bat/run.sh", opts.LocalDir)
		}
		progress(25, "正在复制导入本地 Minecraft 模组服务端…")
		if err := installer.CopyDirSafe(opts.LocalDir, srvDir, nil); err != nil {
			return err
		}
		progress(100, "本地 Minecraft 模组服务端导入完成")
		return nil
	}

	progress(10, "正在查询 Fabric 官方最新加载器版本…")
	mcVer, loaderVer, installerVer, err := a.resolveFabricVersions(ctx, opts.Version)
	if err != nil {
		return err
	}
	minJDK := javaruntime.RequiredMajor(mcVer)
	if a.EnsureJavaFn != nil {
		if _, err := a.EnsureJavaFn(ctx, opts.DataDir, minJDK, progress); err != nil {
			return err
		}
	} else if _, err := javaruntime.Ensure(ctx, opts.DataDir, minJDK, a.httpClient(), progress); err != nil {
		return err
	}
	if err := os.MkdirAll(srvDir, 0o750); err != nil {
		return err
	}
	dlURL := fmt.Sprintf("%s/versions/loader/%s/%s/%s/server/jar", a.metaBase(), mcVer, loaderVer, installerVer)
	progress(55, fmt.Sprintf("正在下载 Fabric 服务端核心（MC %s · Loader %s）…", mcVer, loaderVer))
	dest := filepath.Join(srvDir, "server.jar")
	if err := installer.DownloadFile(ctx, a.httpClient(), dlURL, dest, func(pct int) {
		progress(55+int(float64(pct)*0.4), fmt.Sprintf("正在下载 Fabric 核心（%d%%）…", pct))
	}); err != nil {
		return err
	}
	if err := WriteProperties(filepath.Join(srvDir, "server.properties"), inst, nil); err != nil {
		return err
	}
	progress(100, fmt.Sprintf("Fabric 服务端核心（MC %s · Loader %s）已就绪", mcVer, loaderVer))
	return nil
}

func (a *Adapter) ReadSettings(inst *config.Instance, instDir string) (map[string]string, error) {
	srvDir := inst.ResolvedServerDir(instDir)
	props := ReadProperties(filepath.Join(srvDir, "server.properties"))
	eula := "false"
	if ReadEULAAccepted(srvDir) {
		eula = "true"
	}
	out := map[string]string{
		"game_name":           firstNonEmpty(inst.GameName, props["level-name"], "world"),
		"level-seed":          props["level-seed"],
		"gamemode":            firstNonEmpty(props["gamemode"], "survival"),
		"difficulty":          firstNonEmpty(props["difficulty"], "normal"),
		"ServerName":          firstNonEmpty(props["motd"], inst.DisplayName, "RealmDeck Minecraft Modpack Server"),
		"MaxSlots":            firstNonEmpty(props["max-players"], "20"),
		"online-mode":         firstNonEmpty(props["online-mode"], "true"),
		"white-list":          firstNonEmpty(props["white-list"], "false"),
		"memory_threshold_mb": strconv.Itoa(inst.Guard.MemoryThresholdMB),
		"eula_accepted":       eula,
	}
	return out, nil
}

func (a *Adapter) ApplySettings(inst *config.Instance, instDir, _ string, values map[string]string) error {
	if maxRaw := strings.TrimSpace(values["MaxSlots"]); maxRaw != "" {
		slots, err := strconv.Atoi(maxRaw)
		if err != nil || slots <= 0 {
			return fmt.Errorf("MaxSlots 必须是正整数")
		}
	}
	srvDir := inst.ResolvedServerDir(instDir)
	if v, ok := values["eula_accepted"]; ok {
		if !strings.EqualFold(strings.TrimSpace(v), "true") {
			return fmt.Errorf("必须先将「Minecraft EULA 协议确认」切换为同意，才能保存并启动服务端")
		}
		if err := WriteEULA(srvDir, true); err != nil {
			return err
		}
	}
	return WriteProperties(filepath.Join(srvDir, "server.properties"), inst, values)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
