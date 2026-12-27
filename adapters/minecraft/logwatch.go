package minecraft

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

type LogWatcher struct {
	logPath string
	offset  int64
}

func NewLogWatcher(srvDir string) *LogWatcher {
	return &LogWatcher{
		logPath: filepath.Join(srvDir, "logs", "latest.log"),
	}
}

func (w *LogWatcher) Poll(_ time.Time) []adapter.RuntimeEvent {
	f, err := os.Open(w.logPath)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	if st.Size() < w.offset {
		w.offset = 0
	}
	if _, err := f.Seek(w.offset, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 128*1024))
	if err != nil || len(data) == 0 {
		return nil
	}
	w.offset += int64(len(data))

	var events []adapter.RuntimeEvent
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.Contains(line, "Done (") {
			events = append(events, adapter.RuntimeEvent{EventType: EventGameReady, Message: line, Result: "ok", GameReady: true})
		} else if strings.Contains(line, "Saved the game") {
			events = append(events, adapter.RuntimeEvent{EventType: EventWorldSaved, Message: line, Result: "ok"})
		} else if strings.Contains(line, "Failed to bind to port") || strings.Contains(line, "ERROR]:") {
			events = append(events, adapter.RuntimeEvent{EventType: EventServerErr, Message: line, Result: "error"})
		}
	}
	return events
}
