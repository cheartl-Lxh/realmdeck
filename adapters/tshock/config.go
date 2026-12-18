package tshock

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

const managedTokenUser = "realmdeck"

// EnsureConfig updates TShock 5's tshock/config.json in place (preserving unknown keys)
// so REST API port, game port, and a persistent application token are ready before launch.
func EnsureConfig(cfgPath string, inst *config.Instance) (string, error) {
	root := map[string]any{}
	if raw, err := os.ReadFile(cfgPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			return "", fmt.Errorf("parse tshock config %s: %w", cfgPath, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("read tshock config %s: %w", cfgPath, err)
	}

	settings, ok := root["Settings"].(map[string]any)
	if !ok {
		settings = map[string]any{}
		root["Settings"] = settings
	}
	if inst.Ports.GameTCP > 0 {
		settings["ServerPort"] = inst.Ports.GameTCP
	}
	if inst.Ports.WebDashboardTCP > 0 {
		settings["RestApiEnabled"] = true
		settings["RestApiPort"] = inst.Ports.WebDashboardTCP
	}

	tokens, ok := settings["ApplicationRestTokens"].(map[string]any)
	if !ok {
		tokens = map[string]any{}
		settings["ApplicationRestTokens"] = tokens
	}
	token := pickExistingToken(tokens)
	if token == "" {
		var err error
		token, err = generateToken()
		if err != nil {
			return "", err
		}
		// shortcut: defaults to superadmin; admins may bind a narrower TShock group in config.json.
		tokens[token] = map[string]any{
			"Username":      managedTokenUser,
			"UserGroupName": "superadmin",
		}
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal tshock config: %w", err)
	}
	out = append(out, '\n')
	if err := writeFileAtomic(cfgPath, out, 0o600); err != nil {
		return "", err
	}
	return token, nil
}

// ReadRestToken returns the persistent REST API token from tshock/config.json without logging it.
func ReadRestToken(cfgPath string) string {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return ""
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return ""
	}
	settings, ok := root["Settings"].(map[string]any)
	if !ok {
		return ""
	}
	tokens, ok := settings["ApplicationRestTokens"].(map[string]any)
	if !ok {
		return ""
	}
	return pickExistingToken(tokens)
}

func pickExistingToken(tokens map[string]any) string {
	fallback := ""
	for tok, v := range tokens {
		if strings.TrimSpace(tok) == "" {
			continue
		}
		if entry, ok := v.(map[string]any); ok {
			if user, _ := entry["Username"].(string); user == managedTokenUser {
				return tok
			}
		}
		if fallback == "" {
			fallback = tok
		}
	}
	return fallback
}

func generateToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate tshock rest token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// SyncPlugins copies enabled *.dll files from <instDir>/mods/*/ into ServerPlugins/
// and removes *.dll files belonging to <instDir>/mods_disabled/*/, leaving unmanaged DLLs untouched.
func SyncPlugins(instDir, serverPluginsDir string) (synced, removed int, err error) {
	if err := os.MkdirAll(serverPluginsDir, 0o750); err != nil {
		return 0, 0, fmt.Errorf("mkdir ServerPlugins: %w", err)
	}
	enabledDLLs, err := collectPluginDLLs(filepath.Join(instDir, "mods"))
	if err != nil {
		return 0, 0, err
	}
	for name, src := range enabledDLLs {
		dst := filepath.Join(serverPluginsDir, name)
		data, err := os.ReadFile(src)
		if err != nil {
			return synced, removed, fmt.Errorf("read plugin %s: %w", name, err)
		}
		if err := writeFileAtomic(dst, data, 0o640); err != nil {
			return synced, removed, fmt.Errorf("sync plugin %s: %w", name, err)
		}
		synced++
	}
	disabledDLLs, err := collectPluginDLLs(filepath.Join(instDir, "mods_disabled"))
	if err != nil {
		return synced, removed, err
	}
	for name := range disabledDLLs {
		if _, stillEnabled := enabledDLLs[name]; stillEnabled {
			continue
		}
		dst := filepath.Join(serverPluginsDir, name)
		if _, statErr := os.Stat(dst); statErr == nil {
			if err := os.Remove(dst); err != nil {
				return synced, removed, fmt.Errorf("remove disabled plugin %s: %w", name, err)
			}
			removed++
		}
	}
	return synced, removed, nil
}

func collectPluginDLLs(root string) (map[string]string, error) {
	out := map[string]string{}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".install-") {
			continue
		}
		modDir := filepath.Join(root, e.Name())
		err := filepath.WalkDir(modDir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".dll") {
				return nil
			}
			base := filepath.Base(d.Name())
			if base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
				return nil
			}
			out[base] = p
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tshock-*.tmp")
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
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
