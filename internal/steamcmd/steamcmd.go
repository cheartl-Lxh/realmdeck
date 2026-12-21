package steamcmd

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/installer"
	"github.com/cheartl-Lxh/realmdeck/internal/runner"
)

const (
	DefaultWinURL   = "https://steamcdn-a.akamaihd.net/client/installer/steamcmd.zip"
	DefaultLinuxURL = "https://steamcdn-a.akamaihd.net/client/installer/steamcmd_linux.tar.gz"
)

var reProgress = regexp.MustCompile(`progress:\s*([0-9]+(?:\.[0-9]+)?)`)

// Ensure locates or downloads the SteamCMD runtime under <dataDir>/runtimes/steamcmd.
func Ensure(ctx context.Context, dataDir, customURL string, client *http.Client, progress func(pct int, msg string)) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("data_dir is required for steamcmd")
	}
	scDir := filepath.Join(dataDir, "runtimes", "steamcmd")
	exeName := "steamcmd.sh"
	dlURL := DefaultLinuxURL
	if runtime.GOOS == "windows" {
		exeName = "steamcmd.exe"
		dlURL = DefaultWinURL
	}
	if strings.TrimSpace(customURL) != "" {
		dlURL = customURL
	}
	binPath := filepath.Join(scDir, exeName)
	if _, err := os.Stat(binPath); err == nil {
		return binPath, nil
	}
	if progress != nil {
		progress(5, "首次使用，正在下载 SteamCMD 运行时…")
	}
	ext := ".tar.gz"
	if strings.HasSuffix(strings.ToLower(dlURL), ".zip") {
		ext = ".zip"
	}
	archPath := filepath.Join(scDir, "steamcmd-download"+ext)
	defer func() { _ = os.Remove(archPath) }()

	if err := installer.DownloadFile(ctx, client, dlURL, archPath, func(pct int) {
		if progress != nil {
			progress(5+pct/10, fmt.Sprintf("正在下载 SteamCMD（%d%%）…", pct))
		}
	}); err != nil {
		return "", err
	}
	if progress != nil {
		progress(16, "正在解压 SteamCMD…")
	}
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

// ParseProgressPercent extracts the SteamCMD progress percentage from an output line if present.
func ParseProgressPercent(line string) (float64, bool) {
	m := reProgress.FindStringSubmatch(line)
	if len(m) != 2 {
		return 0, false
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

// Run executes steamcmd with the given arguments and streams progress lines.
func Run(ctx context.Context, steamBin string, args []string, onLine func(line string)) error {
	cmd := exec.CommandContext(ctx, steamBin, args...)
	cmd.Dir = filepath.Dir(steamBin)
	runner.HideConsoleWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start steamcmd: %w", err)
	}
	sc := bufio.NewScanner(stdout)
	var tail []string
	var errLines []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error!") || strings.Contains(lower, "failed") || strings.Contains(lower, "timeout") {
			if len(errLines) < 6 {
				errLines = append(errLines, line)
			}
		}
		if len(tail) >= 8 {
			tail = tail[1:]
		}
		tail = append(tail, line)
		if onLine != nil {
			onLine(line)
		}
	}
	if err := cmd.Wait(); err != nil {
		detail := strings.Join(errLines, " | ")
		if detail == "" {
			detail = strings.Join(tail, " | ")
		}
		return fmt.Errorf("steamcmd failed (%w): %s", err, detail)
	}
	return nil
}
