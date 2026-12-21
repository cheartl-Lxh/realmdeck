package steamcmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const configFilename = "steam_config.json"

// Auth holds optional Steam credentials and Web API key stored locally with 0600 permissions.
type Auth struct {
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
	WebAPIKey string `json:"web_api_key,omitempty"`
}

// PublicAuthStatus is the redacted view safe to return over HTTP.
type PublicAuthStatus struct {
	Username    string `json:"username,omitempty"`
	HasPassword bool   `json:"has_password"`
	HasAPIKey   bool   `json:"has_api_key"`
	Mode        string `json:"mode"` // anonymous | account
}

func configPath(dataDir string) string {
	return filepath.Join(dataDir, configFilename)
}

func LoadAuth(dataDir string) Auth {
	raw, err := os.ReadFile(configPath(dataDir))
	if err != nil {
		return Auth{}
	}
	var a Auth
	if err := json.Unmarshal(raw, &a); err != nil {
		return Auth{}
	}
	return a
}

func (a Auth) Public() PublicAuthStatus {
	mode := "anonymous"
	if strings.TrimSpace(a.Username) != "" {
		mode = "account"
	}
	return PublicAuthStatus{
		Username:    strings.TrimSpace(a.Username),
		HasPassword: a.Password != "",
		HasAPIKey:   a.WebAPIKey != "",
		Mode:        mode,
	}
}

// SaveAuth persists Steam settings atomically. Empty password/apiKey preserves existing values unless clear flags are set.
func SaveAuth(dataDir string, username, password, webAPIKey string, clearPass, clearAPIKey bool) (Auth, error) {
	cur := LoadAuth(dataDir)
	next := Auth{
		Username:  strings.TrimSpace(username),
		Password:  cur.Password,
		WebAPIKey: cur.WebAPIKey,
	}
	if clearPass {
		next.Password = ""
	} else if password != "" {
		next.Password = password
	}
	if clearAPIKey {
		next.WebAPIKey = ""
	} else if strings.TrimSpace(webAPIKey) != "" {
		next.WebAPIKey = strings.TrimSpace(webAPIKey)
	}
	if next.Username == "" {
		next.Password = ""
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return Auth{}, err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return Auth{}, err
	}
	tmp, err := os.CreateTemp(dataDir, ".steam-cfg-*.tmp")
	if err != nil {
		return Auth{}, err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return Auth{}, err
	}
	_ = tmp.Close()
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, configPath(dataDir)); err != nil {
		_ = os.Remove(tmpPath)
		return Auth{}, fmt.Errorf("save steam config: %w", err)
	}
	return next, nil
}
