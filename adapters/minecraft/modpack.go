package minecraft

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/installer"
)

const maxRemoteModBytes = 256 << 20 // 256 MiB per remote mod file

// ModClassification summarizes side compatibility of a single Minecraft .jar mod.
type ModClassification struct {
	File    string `json:"file"`
	ModID   string `json:"mod_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Loader  string `json:"loader,omitempty"` // fabric | quilt | forge | neoforge | unknown
	Side    string `json:"side"`             // client | server | both | unknown
	Reason  string `json:"reason"`
}

// ModpackConvertReport is returned after importing a server modpack or converting a client modpack.
type ModpackConvertReport struct {
	Mode              string              `json:"mode"` // server | client
	Format            string              `json:"format"` // zip | mrpack
	LoaderDetected      string              `json:"loader_detected,omitempty"`
	MCVersionDetected   string              `json:"mc_version_detected,omitempty"`
	RecommendedMemoryMB int                 `json:"recommended_memory_mb,omitempty"`
	TotalMods           int                 `json:"total_mods"`
	KeptMods          int                 `json:"kept_mods"`
	RemovedClientOnly []ModClassification `json:"removed_client_only"`
	KeptList          []ModClassification `json:"kept_list,omitempty"`
	UnknownCount      int                 `json:"unknown_count"`
	OverridesCopied   int                 `json:"overrides_copied"`
	RemoteDownloaded  int                 `json:"remote_downloaded,omitempty"`
	RemoteFailed      int                 `json:"remote_failed,omitempty"`
	Warnings          []string            `json:"warnings,omitempty"`
}

type mrpackIndex struct {
	Name         string            `json:"name"`
	Dependencies map[string]string `json:"dependencies"`
	Files        []mrpackFile      `json:"files"`
}

type mrpackEnv struct {
	Client string `json:"client"`
	Server string `json:"server"`
}

type mrpackFile struct {
	Path      string            `json:"path"`
	Hashes    map[string]string `json:"hashes"`
	Env       mrpackEnv         `json:"env"`
	Downloads []string          `json:"downloads"`
	FileSize  int64             `json:"fileSize"`
}

// Unambiguously client-only rendering/audio/HUD/menu mod IDs (lowercased, normalized).
var knownClientOnlyModIDs = map[string]string{
	"oculus":                  "光影渲染模组（仅客户端）",
	"iris":                    "光影渲染模组（仅客户端）",
	"sodium":                  "客户端渲染优化",
	"embeddium":               "客户端渲染优化",
	"rubidium":                "客户端渲染优化",
	"optifine":                "客户端画质/光影优化",
	"indium":                  "Sodium 兼容层（仅客户端）",
	"entityculling":           "实体剔除渲染优化",
	"entity_texture_features": "客户端实体纹理特性",
	"entity_model_features":   "客户端实体模型特性",
	"immediatelyfast":         "客户端渲染批处理优化",
	"replaymod":               "回放录制（仅客户端）",
	"modmenu":                 "模组菜单 UI（仅客户端）",
	"blur":                    "界面模糊效果（仅客户端）",
	"sound_physics_remastered": "客户端声学物理效果",
	"ambientsounds":           "环境音效（仅客户端）",
	"drippyloadingscreen":     "加载界面美化",
	"fancymenu":               "主菜单美化",
	"legendarytooltips":       "物品提示框美化",
	"itemborders":             "物品边框美化",
	"subtle_effects":          "粒子视觉特效",
	"visuality":               "视觉粒子增强",
	"continuity":              "连接纹理（仅客户端）",
	"cullleaves":              "树叶渲染剔除",
	"betterf3":                "F3 调试界面美化",
	"fpsreducer":              "后台降帧工具",
	"distanthorizons":         "远景 LOD 渲染",
	"chat_heads":              "聊天头像显示",
	"dynamiclights":           "动态光照（仅客户端）",
	"lambdynlights":           "动态光照（仅客户端）",
	"mousetweaks":             "鼠标背包操作增强",
	"controlling":             "按键绑定搜索 UI",
	"searchables":             "搜索框 UI 库（仅客户端）",
	"toastcontrol":            "弹窗通知控制",
	"advancementplaques":      "成就弹窗美化",
	"biomesoplenty_client":    "客户端特效",
	"modernfix_client":        "客户端修复",
	"xaerominimap_fair":       "小地图（仅客户端）",
	"tooltipfix":              "提示框防溢出",
	"itemscroller":            "物品滚轮操作",
	"litematica":              "投影蓝图（仅客户端）",
	"tweakeroo":               "客户端微调增强",
	"minihud":                 "客户端信息 HUD",
	"freecam":                 "自由视角（仅客户端）",
	"bobby":                   "远景区块缓存（仅客户端）",
	"ebe":                     "增强方块实体渲染",
	"enhancedblockentities":   "增强方块实体渲染",
	"notenoughanimations":     "第一/三人称动画增强",
	"3dskinlayers":            "3D 皮肤层渲染",
	"eatinganimationid":       "进食动画",
	"presencefootsteps":       "脚步声增强",
	"roughlyenoughitems_client": "REI 客户端界面",
	"configured":              "模组配置界面",
	"catalogue":               "模组目录界面",
}

// Client-only filename substrings as a fallback when metadata lacks side declarations.
var knownClientNameHints = []string{
	"optifine", "oculus", "iris-", "sodium-", "embeddium", "rubidium",
	"entityculling", "immediatelyfast", "replaymod", "modmenu", "fancymenu",
	"drippyloadingscreen", "betterf3", "fpsreducer", "ambientsounds",
	"sound-physics", "sound_physics", "3dskinlayers", "notenoughanimations",
	"chat_heads", "lambdynlights", "dynamiclights", "litematica", "tweakeroo",
	"minihud", "freecam", "continuity", "indium", "cullleaves", "blur-",
}

// Skip these directories when importing a client modpack into a dedicated server directory.
var skipClientDirs = map[string]bool{
	"saves":         true,
	"screenshots":   true,
	"shaderpacks":   true,
	"logs":          true,
	"crash-reports": true,
	"replay_recordings": true,
	".fabric":       true,
	"downloads":     true,
	"backups":       true,
}

var (
	reTomlModID   = regexp.MustCompile(`(?m)^\s*modId\s*=\s*["']([^"']+)["']`)
	reTomlName    = regexp.MustCompile(`(?m)^\s*displayName\s*=\s*["']([^"']+)["']`)
	reTomlVersion = regexp.MustCompile(`(?m)^\s*version\s*=\s*["']([^"']+)["']`)
	reTomlSide     = regexp.MustCompile(`(?im)^\s*side\s*=\s*["'](CLIENT|SERVER|BOTH)["']`)
	reClientClass  = regexp.MustCompile(`(?i)net[./]minecraft[./]client|com[./]mojang[./]blaze3d`)
	reFabricJarVer = regexp.MustCompile(`(?i)fabric-server-mc\.([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)
	reJVMXmx       = regexp.MustCompile(`(?im)^\s*-Xmx\s*([0-9]+)\s*([gGmM])\b`)
)

// ClassifyModJar inspects a Minecraft .jar archive's metadata and determines whether it is client-only.
func ClassifyModJar(jarPath string) ModClassification {
	base := filepath.Base(jarPath)
	c := ModClassification{
		File:   base,
		Loader: "unknown",
		Side:   "unknown",
		Reason: "未声明运行端，默认保留",
	}

	zr, err := zip.OpenReader(jarPath)
	if err != nil {
		c.Reason = "无法读取 JAR，默认保留"
		return c
	}
	defer func() { _ = zr.Close() }()

	readEntry := func(name string) ([]byte, bool) {
		for _, f := range zr.File {
			if strings.EqualFold(f.Name, name) {
				rc, oErr := f.Open()
				if oErr != nil {
					return nil, false
				}
				b, _ := io.ReadAll(io.LimitReader(rc, 256*1024))
				_ = rc.Close()
				return b, true
			}
		}
		return nil, false
	}

	// 1. Fabric metadata
	if raw, ok := readEntry("fabric.mod.json"); ok {
		c.Loader = "fabric"
		var fm struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Environment string `json:"environment"`
		}
		if json.Unmarshal(raw, &fm) == nil {
			c.ModID = strings.TrimSpace(fm.ID)
			c.Name = strings.TrimSpace(fm.Name)
			c.Version = strings.TrimSpace(fm.Version)
			env := strings.ToLower(strings.TrimSpace(fm.Environment))
			switch env {
			case "client":
				c.Side = "client"
				c.Reason = "fabric.mod.json 声明 environment=client"
				return c
			case "server":
				c.Side = "server"
				c.Reason = "fabric.mod.json 声明 environment=server"
			case "*":
				c.Side = "both"
				c.Reason = "fabric.mod.json 声明 environment=*"
			}
		}
	}

	// 2. Quilt metadata
	if raw, ok := readEntry("quilt.mod.json"); ok && c.Loader == "unknown" {
		c.Loader = "quilt"
		var qm struct {
			QuiltLoader struct {
				ID       string `json:"id"`
				Version  string `json:"version"`
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
			} `json:"quilt_loader"`
		}
		if json.Unmarshal(raw, &qm) == nil {
			c.ModID = strings.TrimSpace(qm.QuiltLoader.ID)
			c.Name = strings.TrimSpace(qm.QuiltLoader.Metadata.Name)
			c.Version = strings.TrimSpace(qm.QuiltLoader.Version)
		}
	}

	// 3. NeoForge / Forge TOML metadata
	for _, entry := range []struct {
		path   string
		loader string
	}{
		{"META-INF/neoforge.mods.toml", "neoforge"},
		{"META-INF/mods.toml", "forge"},
	} {
		if raw, ok := readEntry(entry.path); ok {
			c.Loader = entry.loader
			txt := string(raw)
			if m := reTomlModID.FindStringSubmatch(txt); len(m) == 2 && c.ModID == "" {
				c.ModID = strings.TrimSpace(m[1])
			}
			if m := reTomlName.FindStringSubmatch(txt); len(m) == 2 && c.Name == "" {
				c.Name = strings.TrimSpace(m[1])
			}
			if m := reTomlVersion.FindStringSubmatch(txt); len(m) == 2 && c.Version == "" {
				c.Version = strings.TrimSpace(m[1])
			}
			// Check mod-level displayTest or explicit client-only sides without BOTH/SERVER.
			sides := reTomlSide.FindAllStringSubmatch(txt, 16)
			hasClientOnly := strings.Contains(strings.ToUpper(txt), `IGNORE_SERVER_VERSION`)
			hasBoth := false
			hasServer := false
			for _, sm := range sides {
				switch strings.ToUpper(sm[1]) {
				case "BOTH":
					hasBoth = true
				case "SERVER":
					hasServer = true
				}
			}
			if hasClientOnly && !hasBoth && !hasServer && len(sides) > 0 {
				c.Side = "client"
				c.Reason = entry.path + " 仅声明客户端依赖"
				return c
			}
			break
		}
	}

	// 4. Legacy Forge mcmod.info
	if raw, ok := readEntry("mcmod.info"); ok && c.Loader == "unknown" {
		c.Loader = "forge"
		var items []struct {
			ModID          string `json:"modid"`
			Name           string `json:"name"`
			Version        string `json:"version"`
			ClientSideOnly bool   `json:"clientSideOnly"`
		}
		if json.Unmarshal(raw, &items) == nil && len(items) > 0 {
			c.ModID = strings.TrimSpace(items[0].ModID)
			c.Name = strings.TrimSpace(items[0].Name)
			c.Version = strings.TrimSpace(items[0].Version)
			if items[0].ClientSideOnly {
				c.Side = "client"
				c.Reason = "mcmod.info 声明 clientSideOnly=true"
				return c
			}
		}
	}

	// 5. Known client-only ModID blocklist (catches mislabeled mods like Oculus/Sodium/Iris/OptiFine)
	if c.ModID != "" {
		norm := strings.ToLower(strings.ReplaceAll(c.ModID, "-", "_"))
		if reason, hit := knownClientOnlyModIDs[norm]; hit {
			c.Side = "client"
			c.Reason = reason
			return c
		}
		if reason, hit := knownClientOnlyModIDs[strings.ToLower(c.ModID)]; hit {
			c.Side = "client"
			c.Reason = reason
			return c
		}
	}

	// 6. Known client-only filename hints
	lowerFile := strings.ToLower(base)
	for _, hint := range knownClientNameHints {
		if strings.Contains(lowerFile, hint) {
			c.Side = "client"
			c.Reason = fmt.Sprintf("文件名命中客户端模组规则 (%s)", strings.Trim(hint, "-_"))
			return c
		}
	}

	return c
}

// ImportModpackZip extracts either a server modpack zip or converts a client modpack (.zip / .mrpack)
// into serverDir, moving detected client-only mods into <serverDir>/mods_client_removed/.
func ImportModpackZip(zipPath, serverDir, mode string) (ModpackConvertReport, error) {
	return ImportModpackZipWithContext(context.Background(), zipPath, serverDir, mode, nil)
}

// ImportModpackZipWithContext is like ImportModpackZip and additionally downloads remote files declared
// in Modrinth modrinth.index.json (skipping env.server=unsupported and verifying SHA-512/SHA-1 hashes).
func ImportModpackZipWithContext(ctx context.Context, zipPath, serverDir, mode string, client *http.Client) (ModpackConvertReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if mode != "client" {
		mode = "server"
	}
	report := ModpackConvertReport{
		Mode:              mode,
		Format:            "zip",
		RemovedClientOnly: []ModClassification{},
		KeptList:          []ModClassification{},
	}
	if strings.EqualFold(filepath.Ext(zipPath), ".mrpack") {
		report.Format = "mrpack"
	}

	if err := os.MkdirAll(serverDir, 0o750); err != nil {
		return report, err
	}
	// Stage on the same volume as serverDir so multi-GB packs move via rename instead of hammering system temp.
	stageParent := filepath.Dir(filepath.Clean(serverDir))
	stageDir, err := os.MkdirTemp(stageParent, ".rd-mcpack-*")
	if err != nil {
		stageDir, err = os.MkdirTemp("", "rd-mcpack-*")
		if err != nil {
			return report, err
		}
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	if err := installer.ExtractZipSafe(zipPath, stageDir); err != nil {
		return report, fmt.Errorf("解压整合包失败: %w", err)
	}

	// Parse Modrinth .mrpack metadata if present.
	var parsedIndex *mrpackIndex
	if raw, err := os.ReadFile(filepath.Join(stageDir, "modrinth.index.json")); err == nil {
		report.Format = "mrpack"
		var idx mrpackIndex
		if json.Unmarshal(raw, &idx) == nil {
			parsedIndex = &idx
			if v := idx.Dependencies["minecraft"]; v != "" {
				report.MCVersionDetected = v
			}
			for _, l := range []string{"fabric-loader", "neoforge", "forge", "quilt-loader"} {
				if v := idx.Dependencies[l]; v != "" {
					report.LoaderDetected = strings.TrimSuffix(l, "-loader")
					break
				}
			}
		} else {
			report.Warnings = append(report.Warnings, "modrinth.index.json 解析失败，仅提取了 overrides/server-overrides。")
		}
	}

	// Locate effective content root (strip single wrapping folder or .minecraft / overrides).
	contentRoot := findModpackRoot(stageDir)

	// Move (instant rename on same volume) or copy server-safe directories and root files.
	copied, err := moveOrCopyModpackTree(contentRoot, serverDir, mode == "client")
	if err != nil {
		return report, err
	}
	report.OverridesCopied = copied

	// In .mrpack, also merge server-overrides on top if present.
	srvOv := filepath.Join(stageDir, "server-overrides")
	if st, sErr := os.Stat(srvOv); sErr == nil && st.IsDir() {
		if n, cErr := moveOrCopyModpackTree(srvOv, serverDir, false); cErr == nil {
			report.OverridesCopied += n
		}
	}

	// Download remote mods/files declared in Modrinth modrinth.index.json before classifying mods/.
	if parsedIndex != nil && len(parsedIndex.Files) > 0 {
		downloadMrpackFiles(ctx, client, serverDir, parsedIndex.Files, &report)
	}

	// In client mode, scan mods/*.jar and isolate client-only mods safely into mods_client_removed/.
	modsDir := filepath.Join(serverDir, "mods")
	entries, _ := os.ReadDir(modsDir)
	loaderCounts := map[string]int{}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".jar") {
			continue
		}
		report.TotalMods++
		jarPath := filepath.Join(modsDir, e.Name())
		cl := ClassifyModJar(jarPath)
		if cl.Loader != "" && cl.Loader != "unknown" {
			loaderCounts[cl.Loader]++
		}
		if mode == "client" && cl.Side == "client" {
			rmDir := filepath.Join(serverDir, "mods_client_removed")
			if err := os.MkdirAll(rmDir, 0o750); err == nil {
				if err := os.Rename(jarPath, filepath.Join(rmDir, e.Name())); err == nil {
					report.RemovedClientOnly = append(report.RemovedClientOnly, cl)
					continue
				}
			}
		}
		if cl.Side == "unknown" {
			report.UnknownCount++
		}
		report.KeptMods++
		report.KeptList = append(report.KeptList, cl)
	}

	if report.LoaderDetected == "" && len(loaderCounts) > 0 {
		best, bestN := "", 0
		for k, n := range loaderCounts {
			if n > bestN {
				best, bestN = k, n
			}
		}
		report.LoaderDetected = best
	}
	if jar := findServerJar(serverDir); jar != "" {
		baseJar := filepath.Base(jar)
		if report.MCVersionDetected == "" {
			if m := reFabricJarVer.FindStringSubmatch(baseJar); len(m) == 2 {
				report.MCVersionDetected = m[1]
				if report.LoaderDetected == "" {
					report.LoaderDetected = "fabric"
				}
			}
		}
		lowerJar := strings.ToLower(baseJar)
		if report.LoaderDetected == "" {
			for _, l := range []string{"neoforge", "forge", "fabric", "quilt"} {
				if strings.Contains(lowerJar, l) {
					report.LoaderDetected = l
					break
				}
			}
		}
	}
	if report.RecommendedMemoryMB == 0 {
		report.RecommendedMemoryMB = parseUserJVMMaxMB(serverDir)
	}
	if mode == "server" && findServerJar(serverDir) == "" && findStartScript(serverDir, "windows") == "" && findStartScript(serverDir, "linux") == "" {
		report.Warnings = append(report.Warnings, "未在压缩包根目录检测到服务端核心 JAR 或 run.bat/run.sh；若这是纯模组包，请先在向导第 2 步下载 Fabric 核心后再导入。")
	}

	sort.Slice(report.RemovedClientOnly, func(i, j int) bool {
		return strings.ToLower(report.RemovedClientOnly[i].File) < strings.ToLower(report.RemovedClientOnly[j].File)
	})
	return report, nil
}

func findModpackRoot(stageDir string) string {
	// Direct overrides/ (.mrpack / CurseForge)
	if st, err := os.Stat(filepath.Join(stageDir, "overrides")); err == nil && st.IsDir() {
		return filepath.Join(stageDir, "overrides")
	}
	if st, err := os.Stat(filepath.Join(stageDir, ".minecraft")); err == nil && st.IsDir() {
		return filepath.Join(stageDir, ".minecraft")
	}
	// If stageDir already has mods/ or server.jar, use it directly.
	if _, err := os.Stat(filepath.Join(stageDir, "mods")); err == nil {
		return stageDir
	}
	if findServerJar(stageDir) != "" {
		return stageDir
	}
	// Otherwise unwrap one top-level folder.
	entries, err := os.ReadDir(stageDir)
	if err == nil && len(entries) == 1 && entries[0].IsDir() {
		sub := filepath.Join(stageDir, entries[0].Name())
		if st, sErr := os.Stat(filepath.Join(sub, "overrides")); sErr == nil && st.IsDir() {
			return filepath.Join(sub, "overrides")
		}
		if st, sErr := os.Stat(filepath.Join(sub, ".minecraft")); sErr == nil && st.IsDir() {
			return filepath.Join(sub, ".minecraft")
		}
		return sub
	}
	return stageDir
}

func parseUserJVMMaxMB(serverDir string) int {
	raw, err := os.ReadFile(filepath.Join(serverDir, "user_jvm_args.txt"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if m := reJVMXmx.FindStringSubmatch(trim); len(m) == 3 {
			n, err := strconv.Atoi(m[1])
			if err != nil || n <= 0 {
				continue
			}
			if strings.EqualFold(m[2], "g") {
				return n * 1024
			}
			return n
		}
	}
	return 0
}

func moveOrCopyModpackTree(src, dst string, filterClient bool) (int, error) {
	count := 0
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rErr := filepath.Rel(src, p)
		if rErr != nil || rel == "." {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if filterClient && len(parts) > 0 && skipClientDirs[strings.ToLower(parts[0])] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if filterClient && !d.IsDir() && strings.EqualFold(filepath.Base(p), "options.txt") {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		// Fast zero-copy rename on same volume; replace existing destination file cleanly.
		_ = os.Remove(target)
		if err := os.Rename(p, target); err != nil {
			if err := copyFile(p, target); err != nil {
				return err
			}
		}
		count++
		return nil
	})
	return count, err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cErr := out.Close(); err == nil {
		err = cErr
	}
	return err
}

func resolveSafeModpackPath(serverDir, relRaw string) (string, error) {
	relSlash := strings.ReplaceAll(strings.TrimSpace(relRaw), "\\", "/")
	if relSlash == "" || strings.HasPrefix(relSlash, "/") || filepath.VolumeName(relRaw) != "" {
		return "", fmt.Errorf("非法路径 %q", relRaw)
	}
	for _, seg := range strings.Split(relSlash, "/") {
		if seg == ".." {
			return "", fmt.Errorf("禁止路径穿越 %q", relRaw)
		}
	}
	base := filepath.Clean(serverDir)
	dest := filepath.Clean(filepath.Join(base, filepath.FromSlash(relSlash)))
	prefix := base + string(filepath.Separator)
	if !strings.HasPrefix(strings.ToLower(dest), strings.ToLower(prefix)) {
		return "", fmt.Errorf("目标路径越出服务端目录 %q", relRaw)
	}
	return dest, nil
}

func verifyFileHashes(path, wantSHA512, wantSHA1 string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h512 := sha512.New()
	h1 := sha1.New()
	if _, err := io.Copy(io.MultiWriter(h512, h1), f); err != nil {
		return err
	}
	if wantSHA512 != "" && !strings.EqualFold(hex.EncodeToString(h512.Sum(nil)), wantSHA512) {
		return fmt.Errorf("SHA-512 校验不匹配")
	}
	if wantSHA512 == "" && wantSHA1 != "" && !strings.EqualFold(hex.EncodeToString(h1.Sum(nil)), wantSHA1) {
		return fmt.Errorf("SHA-1 校验不匹配")
	}
	return nil
}

func downloadMrpackFile(ctx context.Context, client *http.Client, f mrpackFile, dest string) error {
	want512 := strings.TrimSpace(f.Hashes["sha512"])
	want1 := strings.TrimSpace(f.Hashes["sha1"])
	if _, err := os.Stat(dest); err == nil && (want512 != "" || want1 != "") {
		if verifyFileHashes(dest, want512, want1) == nil {
			return nil
		}
	}
	if len(f.Downloads) == 0 {
		return fmt.Errorf("无可用下载链接")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	var lastErr error
	for _, rawURL := range f.Downloads {
		u, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			lastErr = fmt.Errorf("无效下载协议 %q", rawURL)
			continue
		}
		if err := fetchAndVerifyMod(ctx, client, u.String(), dest, want512, want1); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return lastErr
}

func fetchAndVerifyMod(ctx context.Context, client *http.Client, dlURL, dest, want512, want1 string) error {
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RealmDeck/0.5")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".rd-mrpack-*.tmp")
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
	h512 := sha512.New()
	h1 := sha1.New()
	n, err := io.Copy(io.MultiWriter(tmp, h512, h1), io.LimitReader(resp.Body, maxRemoteModBytes+1))
	_ = tmp.Close()
	if err != nil {
		return err
	}
	if n > maxRemoteModBytes {
		return fmt.Errorf("文件超出 256 MiB 上限")
	}
	if want512 != "" && !strings.EqualFold(hex.EncodeToString(h512.Sum(nil)), want512) {
		return fmt.Errorf("SHA-512 校验不匹配")
	}
	if want512 == "" && want1 != "" && !strings.EqualFold(hex.EncodeToString(h1.Sum(nil)), want1) {
		return fmt.Errorf("SHA-1 校验不匹配")
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func downloadMrpackFiles(ctx context.Context, client *http.Client, serverDir string, files []mrpackFile, report *ModpackConvertReport) {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	type task struct {
		file mrpackFile
		dest string
	}
	var queue []task
	for _, f := range files {
		if strings.EqualFold(strings.TrimSpace(f.Env.Server), "unsupported") {
			report.RemovedClientOnly = append(report.RemovedClientOnly, ModClassification{
				File:   filepath.Base(strings.ReplaceAll(f.Path, "\\", "/")),
				Side:   "client",
				Reason: "modrinth.index.json 声明 env.server=unsupported",
			})
			continue
		}
		dest, err := resolveSafeModpackPath(serverDir, f.Path)
		if err != nil {
			report.RemoteFailed++
			report.Warnings = append(report.Warnings, fmt.Sprintf("跳过不安全远程条目 %s：%s", f.Path, err.Error()))
			continue
		}
		queue = append(queue, task{file: f, dest: dest})
	}
	if len(queue) == 0 {
		return
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, t := range queue {
		wg.Add(1)
		go func(tk task) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := downloadMrpackFile(ctx, client, tk.file, tk.dest); err != nil {
				mu.Lock()
				report.RemoteFailed++
				report.Warnings = append(report.Warnings, fmt.Sprintf("远程模组下载失败 %s：%s", tk.file.Path, err.Error()))
				mu.Unlock()
				return
			}
			mu.Lock()
			report.RemoteDownloaded++
			mu.Unlock()
		}(t)
	}
	wg.Wait()
}

// AnalyzeCrashLines detects common Minecraft modpack startup errors and returns Chinese hints.
func AnalyzeCrashLines(lines []string) []string {
	joined := strings.Join(lines, "\n")
	var hints []string
	if strings.Contains(joined, "UnsupportedClassVersionError") {
		hints = append(hints, "Java 版本过低或不匹配（MC 1.20.5+ 需要 JDK 21，1.17–1.20.4 需要 JDK 17）。")
	}
	if reClientClass.MatchString(joined) && (strings.Contains(joined, "NoClassDefFoundError") || strings.Contains(joined, "ClassNotFoundException") || strings.Contains(joined, "invalid dist DEDICATED_SERVER")) {
		hints = append(hints, "检测到仅客户端模组混入服务端（net.minecraft.client / DEDICATED_SERVER），请将该模组移至 mods_client_removed/。")
	}
	if strings.Contains(joined, "Failed to bind to port") || strings.Contains(joined, "Address already in use") {
		hints = append(hints, "端口已被占用，请检查是否已有其他服务端进程或更换端口。")
	}
	if strings.Contains(joined, "OutOfMemoryError") {
		hints = append(hints, "JVM 内存不足，请在向导第 3 步提高内存上限（建议大型整合包 6144–8192 MB）。")
	}
	if strings.Contains(joined, "agree to the EULA") {
		hints = append(hints, "尚未同意 Minecraft EULA，请在向导第 3 步确认同意后重启。")
	}
	return hints
}
