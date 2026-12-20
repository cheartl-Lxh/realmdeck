package tshock

import (
	"context"
	"encoding/json"
	"fmt"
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

const defaultReleasesAPI = "https://api.github.com/repos/Pryaxis/TShock/releases?per_page=15"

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

func (a *Adapter) CheckInstalled(inst *config.Instance, instDir string) adapter.InstallStatus {
	srvDir := inst.ResolvedServerDir(instDir)
	for _, name := range binaryCandidates() {
		p := filepath.Join(srvDir, name)
		if _, err := os.Stat(p); err == nil {
			return adapter.InstallStatus{Installed: true, Executable: p, Message: "服务端已就绪（" + name + "）"}
		}
	}
	return adapter.InstallStatus{
		Installed:   false,
		Message:     "未检测到 TShock 服务端",
		MissingHint: "请点击自动下载 TShock Release 或导入本地服务端目录",
	}
}

func (a *Adapter) ListVersions(ctx context.Context) ([]adapter.VersionOption, error) {
	qCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	releases, err := a.fetchReleases(qCtx)
	if err != nil || len(releases) == 0 {
		return a.Spec().Setup.Versions, nil
	}
	opts := []adapter.VersionOption{
		{ID: "latest", Label: "最新稳定版 (latest)", Description: "自动选择最新正式 Release"},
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
			label += " [测试版]"
		}
		opts = append(opts, adapter.VersionOption{ID: r.TagName, Label: label})
	}
	return opts, nil
}

func (a *Adapter) InstallServer(ctx context.Context, inst *config.Instance, instDir string, opts adapter.InstallOptions, progress func(pct int, msg string)) error {
	srvDir := inst.ResolvedServerDir(instDir)
	if opts.Source == "link" {
		src := strings.TrimSpace(opts.LocalDir)
		if src == "" {
			return fmt.Errorf("local_dir is required")
		}
		found := false
		for _, name := range binaryCandidates() {
			if _, err := os.Stat(filepath.Join(src, name)); err == nil {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("目录 %s 下未找到 TShock.Server / TerrariaServer.exe", src)
		}
		if _, err := EnsureConfig(filepath.Join(src, "tshock", "config.json"), inst); err != nil {
			return err
		}
		progress(100, "已关联本机 TShock 目录（零拷贝）")
		return nil
	}
	if opts.Source == "local" {
		src := strings.TrimSpace(opts.LocalDir)
		if src == "" {
			return fmt.Errorf("local_dir is required")
		}
		found := false
		for _, name := range binaryCandidates() {
			if _, err := os.Stat(filepath.Join(src, name)); err == nil {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("目录 %s 下未找到 TShock.Server / TerrariaServer.exe", src)
		}
		progress(20, "正在从本地目录导入 TShock 服务端…")
		skip := map[string]bool{"saves": true, "logs": true}
		if err := installer.CopyDirSafe(src, srvDir, skip); err != nil {
			return fmt.Errorf("import local tshock: %w", err)
		}
		if _, err := EnsureConfig(filepath.Join(srvDir, "tshock", "config.json"), inst); err != nil {
			return err
		}
		progress(100, "本地 TShock 服务端导入完成")
		return nil
	}

	progress(10, "正在查询 TShock Release 下载地址…")
	releases, err := a.fetchReleases(ctx)
	if err != nil {
		return err
	}
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = inst.Version
	}
	asset, tag, err := pickReleaseAsset(releases, ver, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(srvDir, 0o750); err != nil {
		return err
	}
	tmpZip := filepath.Join(srvDir, ".tshock-release.zip")
	defer func() { _ = os.Remove(tmpZip) }()

	progress(20, fmt.Sprintf("正在下载 %s (%s)…", tag, asset.Name))
	if err := installer.DownloadFile(ctx, a.HTTPClient, asset.BrowserDownloadURL, tmpZip, func(pct int) {
		progress(20+int(float64(pct)*0.6), fmt.Sprintf("正在下载 %s（%d%%）…", asset.Name, pct))
	}); err != nil {
		return err
	}

	progress(85, "正在解压 TShock 服务端…")
	if err := installer.ExtractZipSafe(tmpZip, srvDir); err != nil {
		return err
	}
	// Official TShock Linux Release zips wrap a .tar inside the zip to preserve POSIX permissions.
	if matches, _ := filepath.Glob(filepath.Join(srvDir, "*.tar")); len(matches) == 1 {
		progress(92, "正在解包内部归档文件…")
		if err := installer.ExtractTarSafe(matches[0], srvDir); err != nil {
			return err
		}
		_ = os.Remove(matches[0])
	}

	if _, err := EnsureConfig(filepath.Join(srvDir, "tshock", "config.json"), inst); err != nil {
		return err
	}
	if st := a.CheckInstalled(inst, instDir); !st.Installed {
		return fmt.Errorf("downloaded archive missing TShock executable in %s", srvDir)
	}
	progress(100, fmt.Sprintf("TShock %s 安装完成", tag))
	return nil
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
		return nil, fmt.Errorf("query tshock releases: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tshock releases API returned HTTP %d", resp.StatusCode)
	}
	var releases []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("decode tshock releases: %w", err)
	}
	return releases, nil
}

func pickReleaseAsset(releases []ghRelease, version, goos, goarch string) (ghAsset, string, error) {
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
		return ghAsset{}, "", fmt.Errorf("tshock release %q not found", version)
	}
	osToken := goos
	if goos == "windows" {
		osToken = "win"
	} else if goos == "darwin" {
		osToken = "osx"
	}
	archTokens := []string{goarch}
	if goarch == "amd64" {
		// TShock 6.x uses -x64- while TShock 5.x (e.g. v5.2.4) uses -amd64-.
		archTokens = []string{"x64", "amd64"}
	}
	for _, archToken := range archTokens {
		needle := "-" + osToken + "-" + archToken + "-"
		for _, a := range chosen.Assets {
			lower := strings.ToLower(a.Name)
			if strings.Contains(lower, needle) && strings.HasSuffix(lower, ".zip") {
				return a, chosen.TagName, nil
			}
		}
	}
	return ghAsset{}, "", fmt.Errorf("no %s/%s zip asset found in TShock %s", goos, goarch, chosen.TagName)
}

func (a *Adapter) ReadSettings(inst *config.Instance, instDir string) (map[string]string, error) {
	out := map[string]string{
		"game_name":           inst.GameName,
		"ServerName":          inst.DisplayName,
		"MaxSlots":            "8",
		"memory_threshold_mb": strconv.Itoa(inst.Guard.MemoryThresholdMB),
	}
	cfgPath := filepath.Join(inst.ResolvedServerDir(instDir), "tshock", "config.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return out, nil
	}
	if settings, ok := root["Settings"].(map[string]any); ok {
		if v, ok := settings["ServerName"].(string); ok && v != "" {
			out["ServerName"] = v
		}
		if v, ok := settings["MaxSlots"].(float64); ok && v > 0 {
			out["MaxSlots"] = strconv.Itoa(int(v))
		}
	}
	return out, nil
}

func (a *Adapter) ApplySettings(inst *config.Instance, instDir, _ string, values map[string]string) error {
	cfgPath := filepath.Join(inst.ResolvedServerDir(instDir), "tshock", "config.json")
	if _, err := EnsureConfig(cfgPath, inst); err != nil {
		return err
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	root := map[string]any{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return err
	}
	settings, ok := root["Settings"].(map[string]any)
	if !ok {
		settings = map[string]any{}
		root["Settings"] = settings
	}
	if name := strings.TrimSpace(values["ServerName"]); name != "" {
		settings["ServerName"] = name
	}
	if maxRaw := strings.TrimSpace(values["MaxSlots"]); maxRaw != "" {
		slots, err := strconv.Atoi(maxRaw)
		if err != nil || slots <= 0 {
			return fmt.Errorf("MaxSlots must be a positive integer")
		}
		settings["MaxSlots"] = slots
	}
	if pw, ok := values["ServerPassword"]; ok && pw != "" {
		settings["ServerPassword"] = pw
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(cfgPath, append(out, '\n'), 0o600)
}
