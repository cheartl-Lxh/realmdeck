package sevendtd

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/installer"
	"github.com/cheartl-Lxh/realmdeck/internal/mods"
	"github.com/cheartl-Lxh/realmdeck/internal/players"
)

const defaultServerKitReleasesURL = "https://api.github.com/repos/IceCoffee1024/7DaysToDie-ServerKit/releases?per_page=10"

type serverKitRelease struct {
	TagName    string `json:"tag_name"`
	Name       string `json:"name"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// SetupInventoryPlugin installs ServerKit from GitHub Releases (when req.Install is true),
// preserves vanilla 0_TFP_Harmony to prevent duplicate conflicts, and saves serverkit_url.
func (a *Adapter) SetupInventoryPlugin(ctx context.Context, inst *config.Instance, instDir string, req adapter.InventorySetupRequest) (adapter.InventoryStatus, error) {
	rawURL := strings.TrimSpace(req.ServerKitURL)
	if rawURL == "" && req.Install {
		rawURL = "http://127.0.0.1:8888"
	}
	if rawURL != "" {
		u, err := url.ParseRequestURI(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return adapter.InventoryStatus{}, fmt.Errorf("serverkit_url 格式无效，需为 http:// 或 https:// 地址")
		}
		rawURL = strings.TrimRight(rawURL, "/")
	}

	if req.Install {
		if err := a.installServerKitArchive(ctx, inst, instDir, req.Version); err != nil {
			return adapter.InventoryStatus{}, err
		}
	}

	if rawURL != "" {
		inst.ServerKitURL = rawURL
	}
	if u := strings.TrimSpace(req.ServerKitUser); u != "" {
		inst.ServerKitUser = u
	}
	if req.ServerKitPass != "" {
		inst.ServerKitPass = req.ServerKitPass
	}

	syncServerKitAppSettings(instDir, inst.ServerKitURL, inst.ServerKitUser, inst.ServerKitPass)

	list, _, err := mods.Scan(instDir, inst.Mods)
	if err == nil {
		inst.Mods = mods.ToConfigEntries(list)
	}
	return a.InventoryStatus(inst, instDir), nil
}

func (a *Adapter) installServerKitArchive(ctx context.Context, inst *config.Instance, instDir, wantedVersion string) error {
	apiURL := a.ServerKitReleasesURL
	if apiURL == "" {
		apiURL = defaultServerKitReleasesURL
	}
	client := a.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	qCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(qCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("查询 ServerKit Release 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("查询 ServerKit Release 返回 HTTP %d", resp.StatusCode)
	}
	var releases []serverKitRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return fmt.Errorf("解析 ServerKit Release 失败: %w", err)
	}

	dlURL, assetName, err := pickServerKitAsset(releases, wantedVersion)
	if err != nil {
		return err
	}

	modsRoot := filepath.Join(instDir, "mods")
	if err := os.MkdirAll(modsRoot, 0o750); err != nil {
		return err
	}
	stageDir, err := os.MkdirTemp(modsRoot, ".install-serverkit-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	zipPath := filepath.Join(stageDir, assetName)
	if err := installer.DownloadFile(ctx, client, dlURL, zipPath, nil); err != nil {
		return fmt.Errorf("下载 ServerKit 失败: %w", err)
	}
	extractDir := filepath.Join(stageDir, "unpacked")
	if err := installer.ExtractZipSafe(zipPath, extractDir); err != nil {
		return fmt.Errorf("解包 ServerKit 失败: %w", err)
	}

	modRoots := findModRoots(extractDir)
	if len(modRoots) == 0 {
		return fmt.Errorf("ServerKit 压缩包内未找到有效 Mod 目录")
	}

	srvDet := players.DetectServerKitIn(instDir, inst.ResolvedServerDir(instDir), "")
	installedAny := false
	for _, srcRoot := range modRoots {
		folder := filepath.Base(srcRoot)
		if folder == "." || folder == "/" || strings.HasPrefix(folder, ".") {
			continue
		}
		if strings.Contains(strings.ToLower(folder), "harmony") && srvDet.HarmonyInstalled {
			continue
		}
		dst := filepath.Join(modsRoot, folder)
		_ = os.RemoveAll(dst)
		if err := installer.CopyDirSafe(srcRoot, dst, nil); err != nil {
			return fmt.Errorf("安装 %s 失败: %w", folder, err)
		}
		installedAny = true
	}
	if !installedAny {
		return fmt.Errorf("未从 ServerKit 安装包写入任何目录")
	}
	return nil
}

func pickServerKitAsset(releases []serverKitRelease, wanted string) (string, string, error) {
	want := strings.TrimSpace(wanted)
	if strings.EqualFold(want, "latest") {
		want = ""
	}
	for _, rel := range releases {
		if want != "" && !strings.EqualFold(rel.TagName, want) {
			continue
		}
		if want == "" && rel.Prerelease {
			continue
		}
		var fallbackURL, fallbackName string
		for _, a := range rel.Assets {
			low := strings.ToLower(a.Name)
			if !strings.HasSuffix(low, ".zip") || strings.Contains(low, "patch_for_game") {
				continue
			}
			if strings.Contains(low, "7daystodie-serverkit") {
				return a.BrowserDownloadURL, a.Name, nil
			}
			if fallbackURL == "" {
				fallbackURL = a.BrowserDownloadURL
				fallbackName = a.Name
			}
		}
		if fallbackURL != "" {
			return fallbackURL, fallbackName, nil
		}
	}
	if want != "" {
		return "", "", fmt.Errorf("未找到版本 %s 的 ServerKit 安装包", want)
	}
	return "", "", fmt.Errorf("未找到可用的 ServerKit Release 安装包")
}

func findModRoots(root string) []string {
	var out []string
	seen := map[string]bool{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.EqualFold(d.Name(), "ModInfo.xml") {
			dir := filepath.Dir(p)
			if dir != root && !seen[dir] {
				seen[dir] = true
				out = append(out, dir)
			}
			return fs.SkipDir
		}
		return nil
	})
	if len(out) > 0 {
		return out
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	return out
}

func syncServerKitAppSettings(instDir, serverKitURL, user, pass string) {
	if serverKitURL == "" && user == "" && pass == "" {
		return
	}
	modsRoot := filepath.Join(instDir, "mods")
	entries, err := os.ReadDir(modsRoot)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.Contains(strings.ToLower(e.Name()), "serverkit") {
			continue
		}
		cfgPath := filepath.Join(modsRoot, e.Name(), "Config", "appsettings.json")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		var cfg map[string]any
		if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
			continue
		}
		changed := false
		if u, err := url.Parse(serverKitURL); err == nil && u.Port() != "" {
			host := strings.ToLower(u.Hostname())
			if host == "127.0.0.1" || host == "localhost" || host == "::1" {
				cfg["WebUrl"] = "http://*:" + u.Port()
				changed = true
			}
		}
		if user != "" {
			cfg["UserName"] = user
			changed = true
		}
		if pass != "" {
			cfg["Password"] = pass
			changed = true
		}
		if !changed {
			continue
		}
		encoded, err := json.MarshalIndent(cfg, "", "  ")
		if err == nil {
			_ = os.WriteFile(cfgPath, encoded, 0o640)
		}
	}
}
