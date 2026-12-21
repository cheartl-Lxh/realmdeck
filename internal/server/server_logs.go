package server

import (
	"bufio"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/adapters/minecraft"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
)

func findInstanceLogFile(instDir, serverDir string) string {
	candidates := []string{
		filepath.Join(instDir, "logs", "console.log"),
		filepath.Join(serverDir, "logs", "latest.log"),
		filepath.Join(serverDir, "tModLoader-Logs", "server.log"),
		filepath.Join(serverDir, "output_log_dedi.txt"),
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
			return p
		}
	}
	// Fallback: newest .log file in <instDir>/logs or <serverDir>/tModLoader-Logs.
	var best string
	var bestTime time.Time
	for _, dir := range []string{filepath.Join(instDir, "logs"), filepath.Join(serverDir, "tModLoader-Logs"), filepath.Join(serverDir, "logs")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".log") {
				continue
			}
			info, iErr := e.Info()
			if iErr != nil {
				continue
			}
			if info.ModTime().After(bestTime) {
				bestTime = info.ModTime()
				best = filepath.Join(dir, e.Name())
			}
		}
	}
	return best
}

func readTailLines(path string, maxLines int) ([]string, int64, string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, 0, "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, st.Size(), st.ModTime().UTC().Format(time.RFC3339), err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 256*1024)
	lines := make([]string, 0, maxLines)
	for sc.Scan() {
		line := sc.Text()
		if len(lines) >= maxLines {
			lines = append(lines[1:], line)
		} else {
			lines = append(lines, line)
		}
	}
	return lines, st.Size(), st.ModTime().UTC().Format(time.RFC3339), nil
}

func (s *Server) handleInstanceLogs(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	inst, _, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	tail := 200
	if raw := r.URL.Query().Get("tail"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 1000 {
			tail = n
		}
	}

	srvDir := inst.ResolvedServerDir(instDir)
	logPath := findInstanceLogFile(instDir, srvDir)

	rt := s.getRuntime(id)
	rt.mu.Lock()
	running := rt.starting
	if !running && rt.mgr != nil {
		running, _ = rt.mgr.Status()
	}
	rt.mu.Unlock()

	if logPath == "" {
		// List available log files for transparency.
		writeJSON(w, http.StatusOK, map[string]any{
			"path":       "",
			"lines":      []string{},
			"size_bytes": 0,
			"updated_at": "",
			"running":    running,
		})
		return
	}

	lines, sz, modTime, err := readTailLines(logPath, tail)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	// Ensure deterministic empty slice JSON.
	if lines == nil {
		lines = []string{}
	}
	var crashHints []string
	if inst.Game == "minecraft" {
		crashHints = minecraft.AnalyzeCrashLines(lines)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":        logPath,
		"lines":       lines,
		"size_bytes":  sz,
		"updated_at":  modTime,
		"running":     running,
		"crash_hints": crashHints,
	})
}
