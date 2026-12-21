package tmodloader

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/installer"
)

const defaultReleasesAPI = "https://api.github.com/repos/tModLoader/tModLoader/releases?per_page=15"

type ghRelease struct {
	TagName    string    `json:"tag_name"`
	Name       string    `json:"name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func serverMarkersPresent(dir string) string {
	for _, name := range []string{"tModLoader.dll", "start-tModLoaderServer.bat", "start-tModLoaderServer.sh"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func (a *Adapter) CheckInstalled(inst *config.Instance, instDir string) adapter.InstallStatus {
	srvDir := inst.ResolvedServerDir(instDir)
	if p := serverMarkersPresent(srvDir); p != "" {
		return adapter.InstallStatus{
			Installed:  true,
			Executable: p,
			Message:    fmt.Sprintf("tModLoader 服务端已就绪（%s）", filepath.Base(p)),
		}
	}
	return adapter.InstallStatus{
		Installed:   false,
		Message:     "未检测到 tModLoader 服务端",
		MissingHint: "请点击自动下载 tModLoader Release 或导入本地 tModLoader 目录",
	}
}

func (a *Adapter) ListVersions(ctx context.Context) ([]adapter.VersionOption, error) {
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	releases, err := a.fetchReleases(qCtx)
	if err != nil || len(releases) == 0 {
		return a.Spec().Setup.Versions, nil
	}
	opts := []adapter.VersionOption{
		{ID: "latest", Label: "最新稳定版 (latest)", Description: "自动选择最新正式 tModLoader Release"},
	}
	for _, r := range releases {
		if r.Draft || r.TagName == "" {
			continue
		}
		label := r.TagName
		if r.Name != "" && r.Name != r.TagName {
			label = fmt.Sprintf("%s (%s)", r.TagName, r.Name)
		}
		if r.Prerelease {
			label += " [预览版]"
		}
		opts = append(opts, adapter.VersionOption{ID: r.TagName, Label: label})
	}
	return opts, nil
}

func (a *Adapter) InstallServer(ctx context.Context, inst *config.Instance, instDir string, opts adapter.InstallOptions, progress func(pct int, msg string)) error {
	srvDir := inst.ResolvedServerDir(instDir)
	saveRoot := inst.ResolvedSaveDir(instDir)

	if opts.Source == "link" {
		src := strings.TrimSpace(opts.LocalDir)
		if src == "" {
			return fmt.Errorf("local_dir is required")
		}
		if serverMarkersPresent(src) == "" {
			return fmt.Errorf("目录 %s 下未找到 tModLoader.dll 或 start-tModLoaderServer 启动脚本", src)
		}
		if err := EnsureServerConfig(filepath.Join(src, "serverconfig.txt"), saveRoot, inst, nil); err != nil {
			return err
		}
		progress(100, "已关联本机 tModLoader 目录（零拷贝）")
		return nil
	}
	if opts.Source == "local" {
		src := strings.TrimSpace(opts.LocalDir)
		if src == "" {
			return fmt.Errorf("local_dir is required")
		}
		if serverMarkersPresent(src) == "" {
			return fmt.Errorf("目录 %s 下未找到 tModLoader.dll 或 start-tModLoaderServer 启动脚本", src)
		}
		progress(20, "正在从本地目录导入 tModLoader 服务端…")
		skip := map[string]bool{"saves": true, "logs": true, "Worlds": true, "tModLoader-Logs": true}
		if err := installer.CopyDirSafe(src, srvDir, skip); err != nil {
			return fmt.Errorf("import local tmodloader: %w", err)
		}
		if err := EnsureServerConfig(filepath.Join(srvDir, "serverconfig.txt"), saveRoot, inst, nil); err != nil {
			return err
		}
		progress(100, "本地 tModLoader 服务端导入完成")
		return nil
	}

	progress(10, "正在查询 tModLoader Release 下载地址…")
	releases, err := a.fetchReleases(ctx)
	if err != nil {
		return err
	}
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = inst.Version
	}
	asset, tag, err := pickReleaseAsset(releases, ver)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(srvDir, 0o750); err != nil {
		return err
	}
	tmpZip := filepath.Join(srvDir, ".tmodloader-release.zip")
	defer func() { _ = os.Remove(tmpZip) }()

	progress(20, fmt.Sprintf("正在下载 tModLoader %s (%s)…", tag, asset.Name))
	if err := installer.DownloadFile(ctx, a.HTTPClient, asset.BrowserDownloadURL, tmpZip, func(pct int) {
		progress(20+int(float64(pct)*0.65), fmt.Sprintf("正在下载 %s（%d%%）…", asset.Name, pct))
	}); err != nil {
		return err
	}

	progress(88, "正在解压 tModLoader 服务端…")
	if err := installer.ExtractZipSafe(tmpZip, srvDir); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		_ = markScriptsExecutable(srvDir)
	}
	if err := EnsureServerConfig(filepath.Join(srvDir, "serverconfig.txt"), saveRoot, inst, nil); err != nil {
		return err
	}
	if st := a.CheckInstalled(inst, instDir); !st.Installed {
		return fmt.Errorf("downloaded archive missing tModLoader server files in %s", srvDir)
	}
	progress(100, fmt.Sprintf("tModLoader %s 安装完成", tag))
	return nil
}

func markScriptsExecutable(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".sh") {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
}

func (a *Adapter) fetchReleases(ctx context.Context) ([]ghRelease, error) {
	urlStr := a.ReleasesAPIURL
	if urlStr == "" {
		urlStr = defaultReleasesAPI
	}
	client := a.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query tmodloader releases: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tmodloader releases API returned HTTP %d", resp.StatusCode)
	}
	var releases []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("decode tmodloader releases: %w", err)
	}
	return releases, nil
}

func pickReleaseAsset(releases []ghRelease, version string) (ghAsset, string, error) {
	var chosen *ghRelease
	wantLatest := version == "" || version == "latest" || version == "public"
	for i := range releases {
		r := &releases[i]
		if r.Draft {
			continue
		}
		if wantLatest {
			if !r.Prerelease {
				chosen = r
				break
			}
			continue
		}
		if strings.EqualFold(r.TagName, version) || strings.EqualFold(strings.TrimPrefix(r.TagName, "v"), strings.TrimPrefix(version, "v")) {
			chosen = r
			break
		}
	}
	if chosen == nil {
		return ghAsset{}, "", fmt.Errorf("tmodloader release %q not found", version)
	}
	for _, asset := range chosen.Assets {
		if strings.EqualFold(asset.Name, "tModLoader.zip") {
			return asset, chosen.TagName, nil
		}
	}
	for _, asset := range chosen.Assets {
		lower := strings.ToLower(asset.Name)
		if strings.Contains(lower, "tmodloader") && strings.HasSuffix(lower, ".zip") {
			return asset, chosen.TagName, nil
		}
	}
	return ghAsset{}, "", fmt.Errorf("no tModLoader.zip asset found in release %s", chosen.TagName)
}

func (a *Adapter) ReadSettings(inst *config.Instance, instDir string) (map[string]string, error) {
	out := map[string]string{
		"game_name":           inst.GameName,
		"ServerName":          inst.DisplayName,
		"MaxSlots":            "8",
		"worldsize":           "2",
		"difficulty":          "1",
		"seed":                "",
		"memory_threshold_mb": strconv.Itoa(inst.Guard.MemoryThresholdMB),
	}
	cfgPath := filepath.Join(inst.ResolvedServerDir(instDir), "serverconfig.txt")
	vals := ReadServerConfigFile(cfgPath)
	if v := vals["motd"]; v != "" {
		out["ServerName"] = v
	}
	if v := vals["maxplayers"]; v != "" {
		out["MaxSlots"] = v
	}
	if v := vals["autocreate"]; v != "" {
		out["worldsize"] = v
	}
	if v := vals["difficulty"]; v != "" {
		out["difficulty"] = v
	}
	if v := vals["seed"]; v != "" {
		out["seed"] = v
	}
	if out["game_name"] == "" && vals["worldname"] != "" {
		out["game_name"] = vals["worldname"]
	}
	return out, nil
}

func (a *Adapter) ApplySettings(inst *config.Instance, instDir, saveRoot string, values map[string]string) error {
	if maxRaw := strings.TrimSpace(values["MaxSlots"]); maxRaw != "" {
		slots, err := strconv.Atoi(maxRaw)
		if err != nil || slots <= 0 {
			return fmt.Errorf("MaxSlots must be a positive integer")
		}
	}
	cfgPath := filepath.Join(inst.ResolvedServerDir(instDir), "serverconfig.txt")
	return EnsureServerConfig(cfgPath, saveRoot, inst, values)
}
