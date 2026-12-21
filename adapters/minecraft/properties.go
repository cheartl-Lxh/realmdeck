package minecraft

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func ReadProperties(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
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
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func WriteProperties(path string, inst *config.Instance, extra map[string]string) error {
	var lines []string
	if raw, err := os.ReadFile(path); err == nil {
		lines = strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read server.properties: %w", err)
	}

	updates := map[string]string{}
	if inst.Ports.GameTCP > 0 {
		updates["server-port"] = strconv.Itoa(inst.Ports.GameTCP)
	}
	if name := strings.TrimSpace(inst.DisplayName); name != "" {
		updates["motd"] = name
	}
	if world := strings.TrimSpace(inst.GameName); world != "" {
		updates["level-name"] = world
	}
	if extra != nil {
		if v := strings.TrimSpace(extra["ServerName"]); v != "" {
			updates["motd"] = v
		}
		if v := strings.TrimSpace(extra["MaxSlots"]); v != "" {
			updates["max-players"] = v
		}
		for _, k := range []string{"level-seed", "gamemode", "difficulty", "online-mode", "white-list", "pvp", "view-distance"} {
			if v, ok := extra[k]; ok && strings.TrimSpace(v) != "" {
				updates[k] = strings.TrimSpace(v)
			}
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
		key := strings.TrimSpace(k)
		if val, exists := updates[key]; exists {
			lines[i] = key + "=" + val
			seen[key] = true
		}
	}
	order := []string{"server-port", "motd", "max-players", "level-name", "level-seed", "gamemode", "difficulty", "online-mode", "white-list", "pvp", "view-distance"}
	for _, k := range order {
		if val, ok := updates[k]; ok && !seen[k] {
			lines = append(lines, k+"="+val)
		}
	}
	content := strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o640)
}

func ReadEULAAccepted(srvDir string) bool {
	vals := ReadProperties(filepath.Join(srvDir, "eula.txt"))
	return strings.EqualFold(vals["eula"], "true")
}

func WriteEULA(srvDir string, accepted bool) error {
	val := "false"
	if accepted {
		val = "true"
	}
	if err := os.MkdirAll(srvDir, 0o750); err != nil {
		return err
	}
	content := "# By changing the setting below to TRUE you are indicating your agreement to the Minecraft EULA.\n# https://aka.ms/MinecraftEULA\neula=" + val + "\n"
	return os.WriteFile(filepath.Join(srvDir, "eula.txt"), []byte(content), 0o640)
}
