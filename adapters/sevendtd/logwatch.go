package sevendtd

import (
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type LogEventKind string

const (
	EventSectorOffset   LogEventKind = "sector_offset_low"
	EventBadHeader      LogEventKind = "bad_region_header"
	EventFellThrough    LogEventKind = "fell_through_world" // report-only: never auto-delete region
	EventModAPIFailed   LogEventKind = "mod_api_failed"
	EventDuplicateMod   LogEventKind = "duplicate_mod_ignored"
	EventWhitelistBlock LogEventKind = "mod_whitelist_blocked"
	EventWorldReady     LogEventKind = "world_ready"
	EventGameReady      LogEventKind = "game_ready"
	EventEOSRegistered  LogEventKind = "eos_registered"
)

type LogEvent struct {
	Kind       LogEventKind
	RegionFile string
	RawLine    string
}

var (
	reSectorRegion = regexp.MustCompile(`R=(-?\d+)/(-?\d+)`)
	reFellPos      = regexp.MustCompile(`\[FELLTHROUGHWORLD\].*\(\s*(-?\d+(?:\.\d+)?)\s*,\s*-?\d+(?:\.\d+)?\s*,\s*(-?\d+(?:\.\d+)?)\s*\)`)
)

// LogWatcher incrementally scans 7dtd dedicated server logs and deduplicates early-warning triggers.
type LogWatcher struct {
	path        string
	offset      int64
	dedupWindow time.Duration
	lastSnap    map[string]time.Time
}

func NewLogWatcher(logPath string, dedupWindow time.Duration) *LogWatcher {
	if dedupWindow <= 0 {
		dedupWindow = 60 * time.Second
	}
	return &LogWatcher{
		path:        logPath,
		dedupWindow: dedupWindow,
		lastSnap:    make(map[string]time.Time),
	}
}

// Poll reads bytes appended since the last call. If onCorruption is non-nil,
// it is invoked at most once per region per dedupWindow on corruption signatures.
func (w *LogWatcher) Poll(now time.Time, onCorruption func(ev LogEvent)) ([]LogEvent, error) {
	f, err := os.Open(w.path)
	if err != nil {
		return nil, fmt.Errorf("open log %s: %w", w.path, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat log %s: %w", w.path, err)
	}
	if info.Size() < w.offset {
		w.offset = 0 // log rotated or truncated
	}
	if info.Size() == w.offset {
		return nil, nil
	}
	if _, err := f.Seek(w.offset, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek log %s: %w", w.path, err)
	}
	chunk, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read log %s: %w", w.path, err)
	}
	w.offset += int64(len(chunk))

	var events []LogEvent
	for _, raw := range strings.Split(string(chunk), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		ev, ok := ParseLogLine(line)
		if !ok {
			continue
		}
		events = append(events, ev)

		if (ev.Kind == EventSectorOffset || ev.Kind == EventBadHeader) && onCorruption != nil {
			key := ev.RegionFile
			if key == "" {
				key = string(ev.Kind)
			}
			if last, seen := w.lastSnap[key]; !seen || now.Sub(last) >= w.dedupWindow {
				w.lastSnap[key] = now
				onCorruption(ev)
			}
		}
	}
	return events, nil
}

func ParseLogLine(line string) (LogEvent, bool) {
	switch {
	case strings.Contains(line, "Sector offset < 3"):
		return LogEvent{Kind: EventSectorOffset, RegionFile: regionFromSectorLine(line), RawLine: line}, true
	case strings.Contains(line, "Incorrect region file header"):
		return LogEvent{Kind: EventBadHeader, RegionFile: regionFromSectorLine(line), RawLine: line}, true
	case strings.Contains(line, "[FELLTHROUGHWORLD]"):
		return LogEvent{Kind: EventFellThrough, RegionFile: regionFromFellLine(line), RawLine: line}, true
	case strings.Contains(line, "Failed initializing ModAPI"):
		return LogEvent{Kind: EventModAPIFailed, RawLine: line}, true
	case strings.Contains(line, "Mod with same name") && strings.Contains(line, "already loaded, ignoring"):
		return LogEvent{Kind: EventDuplicateMod, RawLine: line}, true
	case strings.Contains(line, "[白名单系统]") && (strings.Contains(line, "拦截") || strings.Contains(line, "跳过")):
		return LogEvent{Kind: EventWhitelistBlock, RawLine: line}, true
	case strings.Contains(line, "createWorld() done"):
		return LogEvent{Kind: EventWorldReady, RawLine: line}, true
	case strings.Contains(line, "StartGame done"):
		return LogEvent{Kind: EventGameReady, RawLine: line}, true
	case strings.Contains(line, "[EOS] Server registered"):
		return LogEvent{Kind: EventEOSRegistered, RawLine: line}, true
	default:
		return LogEvent{}, false
	}
}

func regionFromSectorLine(line string) string {
	m := reSectorRegion.FindStringSubmatch(line)
	if len(m) != 3 {
		return ""
	}
	return fmt.Sprintf("r.%s.%s.7rg", m[1], m[2])
}

func regionFromFellLine(line string) string {
	m := reFellPos.FindStringSubmatch(line)
	if len(m) != 3 {
		return ""
	}
	x, err1 := strconv.ParseFloat(m[1], 64)
	z, err2 := strconv.ParseFloat(m[2], 64)
	if err1 != nil || err2 != nil {
		return ""
	}
	rx := int(math.Floor(x / 512.0))
	rz := int(math.Floor(z / 512.0))
	return fmt.Sprintf("r.%d.%d.7rg", rx, rz)
}
