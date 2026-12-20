package tshock

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

// LogWatcher incrementally tails the newest TShock log file across rotations.
type LogWatcher struct {
	instDir string
	srvDir  string
	path    string
	offset  int64
}

func NewLogWatcher(instDir string) *LogWatcher {
	return NewLogWatcherIn(instDir, filepath.Join(instDir, "server"))
}

func NewLogWatcherIn(instDir, srvDir string) *LogWatcher {
	return &LogWatcher{instDir: instDir, srvDir: srvDir}
}

func (w *LogWatcher) Poll(_ time.Time) []adapter.RuntimeEvent {
	logPath := findNewestLog(w.instDir, w.srvDir)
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
		w.offset = 0 // log truncated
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
	case strings.Contains(lower, "server started") || strings.Contains(lower, "listening on port"):
		return adapter.RuntimeEvent{EventType: EventGameReady, Message: line, GameReady: true}, true
	case strings.Contains(lower, "world saved") || strings.Contains(lower, "saving world"):
		return adapter.RuntimeEvent{EventType: EventWorldSaved, Message: line}, true
	case strings.Contains(lower, "failed to load plugin") ||
		(strings.Contains(lower, "plugin") && strings.Contains(lower, "exception")):
		return adapter.RuntimeEvent{EventType: EventPluginError, Message: line}, true
	case strings.Contains(lower, "plugin") && strings.Contains(lower, "loaded"):
		return adapter.RuntimeEvent{EventType: EventPluginLoaded, Message: line}, true
	default:
		return adapter.RuntimeEvent{}, false
	}
}

func findNewestLog(instDir, srvDir string) string {
	dirs := []string{
		filepath.Join(instDir, "logs"),
		filepath.Join(srvDir, "tshock", "logs"),
	}
	var bestPath string
	var bestMod time.Time
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".log") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			if bestPath == "" || info.ModTime().After(bestMod) {
				bestPath = filepath.Join(dir, e.Name())
				bestMod = info.ModTime()
			}
		}
	}
	return bestPath
}
