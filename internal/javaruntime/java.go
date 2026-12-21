package javaruntime

import (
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

var reJavaMajor = regexp.MustCompile(`version "([0-9]+)(?:\.([0-9]+))?`)

// RequiredMajor returns the minimum JDK major version required for a Minecraft Java version string.
func RequiredMajor(mcVersion string) int {
	v := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(mcVersion), "v"))
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 21
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 21
	}
	patch := 0
	if len(parts) >= 3 {
		patch, _ = strconv.Atoi(parts[2])
	}
	if minor >= 21 || (minor == 20 && patch >= 5) {
		return 21
	}
	if minor >= 17 {
		return 17
	}
	return 8
}

// ProbeMajor executes `<javaBin> -version` and returns the detected major version.
func ProbeMajor(javaBin string) (int, error) {
	cmd := exec.Command(javaBin, "-version")
	runner.HideConsoleWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return 0, err
	}
	m := reJavaMajor.FindStringSubmatch(string(out))
	if len(m) < 2 {
		return 0, fmt.Errorf("cannot parse java version from %q", strings.TrimSpace(string(out)))
	}
	major, _ := strconv.Atoi(m[1])
	if major == 1 && len(m) >= 3 {
		// Legacy "1.8.0_xxx" format.
		major, _ = strconv.Atoi(m[2])
	}
	return major, nil
}

func FindLocal(minMajor int, dataDir string) (string, int, bool) {
	exeName := "java"
	if runtime.GOOS == "windows" {
		exeName = "java.exe"
	}
	// 1. Check RealmDeck-managed portable JDKs first.
	if dataDir != "" {
		for _, maj := range []int{21, 17} {
			if maj < minMajor {
				continue
			}
			rtDir := filepath.Join(dataDir, "runtimes", fmt.Sprintf("java-%d", maj))
			if found := findJavaInDir(rtDir, exeName); found != "" {
				if v, err := ProbeMajor(found); err == nil && v >= minMajor {
					return found, v, true
				}
			}
		}
	}
	// 2. Check system PATH.
	if p, err := exec.LookPath(exeName); err == nil {
		if v, err := ProbeMajor(p); err == nil && v >= minMajor {
			return p, v, true
		}
	}
	return "", 0, false
}

func findJavaInDir(root, exeName string) string {
	direct := filepath.Join(root, "bin", exeName)
	if _, err := os.Stat(direct); err == nil {
		return direct
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		cand := filepath.Join(root, e.Name(), "bin", exeName)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return ""
}

// AdoptiumURL builds the Eclipse Temurin portable JRE download URL for the current OS/arch.
func AdoptiumURL(major int) string {
	osName := runtime.GOOS
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	if osName == "darwin" {
		osName = "mac"
	}
	return fmt.Sprintf("https://api.adoptium.net/v3/binary/latest/%d/ga/%s/%s/jre/hotspot/normal/eclipse", major, osName, arch)
}

// Ensure finds a compatible Java runtime or downloads a portable Adoptium JRE under <dataDir>/runtimes/java-<major>.
func Ensure(ctx context.Context, dataDir string, minMajor int, client *http.Client, progress func(pct int, msg string)) (string, error) {
	if p, _, ok := FindLocal(minMajor, dataDir); ok {
		return p, nil
	}
	if minMajor < 17 {
		minMajor = 17
	}
	if progress != nil {
		progress(10, fmt.Sprintf("未检测到 Java %d+，正在下载便携版 Eclipse Temurin JRE %d…", minMajor, minMajor))
	}
	rtDir := filepath.Join(dataDir, "runtimes", fmt.Sprintf("java-%d", minMajor))
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	archPath := filepath.Join(rtDir, "temurin-jre"+ext)
	defer func() { _ = os.Remove(archPath) }()

	if err := installer.DownloadFile(ctx, client, AdoptiumURL(minMajor), archPath, func(pct int) {
		if progress != nil {
			progress(10+int(float64(pct)*0.35), fmt.Sprintf("正在下载 Java %d（%d%%）…", minMajor, pct))
		}
	}); err != nil {
		return "", fmt.Errorf("download java %d: %w", minMajor, err)
	}
	if progress != nil {
		progress(46, fmt.Sprintf("正在解压 Java %d…", minMajor))
	}
	if ext == ".zip" {
		if err := installer.ExtractZipSafe(archPath, rtDir); err != nil {
			return "", err
		}
	} else {
		if err := installer.ExtractTarGzSafe(archPath, rtDir); err != nil {
			return "", err
		}
	}
	exeName := "java"
	if runtime.GOOS == "windows" {
		exeName = "java.exe"
	}
	found := findJavaInDir(rtDir, exeName)
	if found == "" {
		return "", fmt.Errorf("java executable missing after extracting JRE %d", minMajor)
	}
	return found, nil
}
