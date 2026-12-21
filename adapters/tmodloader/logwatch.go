package tmodloader

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

// LogWatcher tails <instDir>/logs/console.log (and server logs) incrementally.
type LogWatcher struct {
	instDir string
	srvDir  string
	path    string
	offset  int64
}

func NewLogWatcher(instDir, srvDir string) *LogWatcher {
	return &LogWatcher{instDir: instDir, srvDir: srvDir}
}

func (w *LogWatcher) Poll(_ time.Time) []adapter.RuntimeEvent {
	logPath := findLogFile(w.instDir, w.srvDir)
	if logPath == "" {
		return nil
	}
	if logPath != w.path {
		w.path = logPath
		w.offset = 0
	}
	f, err := os.Open(w.path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil
	}
	if info.Size() < w.offset {
		w.offset = 0
	}
	if info.Size() == w.offset {
		return nil
	}
	if _, err := f.Seek(w.offset, io.SeekStart); err != nil {
		return nil
	}
	chunk, err := io.ReadAll(f)
	if err != nil {
		return nil
	}
	w.offset += int64(len(chunk))

	var events []adapter.RuntimeEvent
	for _, raw := range strings.Split(string(chunk), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if ev, ok := ParseLogLine(line); ok {
			events = append(events, ev)
		}
	}
	return events
}

func ParseLogLine(line string) (adapter.RuntimeEvent, bool) {
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "listening on port") || strings.Contains(lower, "server started"):
		return adapter.RuntimeEvent{EventType: EventGameReady, Message: line, GameReady: true}, true
	case strings.Contains(lower, "world saved") || strings.Contains(lower, "backing up world"):
		return adapter.RuntimeEvent{EventType: EventWorldSaved, Message: line}, true
	case strings.Contains(lower, "failed to load") ||
		strings.Contains(lower, "modloadexception") ||
		strings.Contains(lower, "missing mod"):
		return adapter.RuntimeEvent{EventType: EventModError, Message: line}, true
	case strings.Contains(lower, "finding mods") || strings.Contains(lower, "loading mods"):
		return adapter.RuntimeEvent{EventType: EventModLoaded, Message: line}, true
	default:
		return adapter.RuntimeEvent{}, false
	}
}

func findLogFile(instDir, srvDir string) string {
	consoleLog := filepath.Join(instDir, "logs", "console.log")
	if _, err := os.Stat(consoleLog); err == nil {
		return consoleLog
	}
	logDir := filepath.Join(srvDir, "tModLoader-Logs")
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return ""
	}
	var best string
	var bestTime time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".log") {
			continue
		}
		if info, err := e.Info(); err == nil {
			if best == "" || info.ModTime().After(bestTime) {
				best = filepath.Join(logDir, e.Name())
				bestTime = info.ModTime()
			}
		}
	}
	return best
}
