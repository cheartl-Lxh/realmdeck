package tmodloader

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

// ServerConfigValues returns key=value pairs parsed from tModLoader serverconfig.txt.
func ReadServerConfigFile(cfgPath string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		k, v, ok := strings.Cut(trim, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if key != "" {
			out[key] = strings.TrimSpace(v)
		}
	}
	return out
}

// EnsureServerConfig updates key settings in serverconfig.txt while preserving comments and other keys.
func EnsureServerConfig(cfgPath, saveRoot string, inst *config.Instance, extra map[string]string) error {
	var lines []string
	if raw, err := os.ReadFile(cfgPath); err == nil {
		lines = strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read tmodloader serverconfig %s: %w", cfgPath, err)
	}

	updates := map[string]string{}
	if inst.Ports.GameTCP > 0 {
		updates["port"] = strconv.Itoa(inst.Ports.GameTCP)
	}
	if name := strings.TrimSpace(inst.DisplayName); name != "" {
		updates["motd"] = name
	}
	if extra != nil {
		if v := strings.TrimSpace(extra["ServerName"]); v != "" {
			updates["motd"] = v
		}
		if v := strings.TrimSpace(extra["MaxSlots"]); v != "" {
			updates["maxplayers"] = v
		}
		if v, ok := extra["ServerPassword"]; ok && v != "" {
			updates["password"] = v
		}
		if v := strings.TrimSpace(extra["difficulty"]); v != "" {
			updates["difficulty"] = v
		}
		if v := strings.TrimSpace(extra["worldsize"]); v != "" {
			updates["autocreate"] = v
		}
		if v := strings.TrimSpace(extra["seed"]); v != "" {
			updates["seed"] = v
		}
	}
	if worldPath, worldStem := resolveWorldTarget(inst, saveRoot); worldPath != "" {
		updates["world"] = worldPath
		updates["worldname"] = worldStem
		if updates["autocreate"] == "" {
			updates["autocreate"] = "2"
		}
	}

	seen := map[string]bool{}
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		k, _, ok := strings.Cut(trim, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if val, exists := updates[key]; exists {
			lines[i] = fmt.Sprintf("%s=%s", key, val)
			seen[key] = true
		}
	}
	order := []string{"port", "maxplayers", "password", "motd", "world", "worldname", "autocreate", "difficulty", "seed"}
	for _, k := range order {
		if val, ok := updates[k]; ok && !seen[k] {
			lines = append(lines, fmt.Sprintf("%s=%s", k, val))
		}
	}
	content := strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
	return writeFileAtomic(cfgPath, []byte(content), 0o600)
}

func resolveWorldTarget(inst *config.Instance, saveRoot string) (worldPath, stem string) {
	raw := strings.TrimSpace(inst.GameName)
	if raw == "" {
		raw = strings.TrimSpace(inst.GameWorld)
	}
	if raw == "" {
		return "", ""
	}
	if filepath.Base(raw) != raw || raw == "." || raw == ".." || strings.ContainsAny(raw, `/\:`) {
		return "", ""
	}
	file := raw
	if !strings.HasSuffix(strings.ToLower(file), ".wld") {
		file += ".wld"
	}
	stem = strings.TrimSuffix(file, filepath.Ext(file))
	worldPath = filepath.Join(saveRoot, "Worlds", file)
	return worldPath, stem
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tml-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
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
	if err := os.Chmod(tmpPath, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
