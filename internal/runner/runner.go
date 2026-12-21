package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

type Hooks struct {
	PreStart     func(ctx context.Context) error
	GracefulStop func(ctx context.Context) error
	OnExit       func(pid int, err error, graceful bool)
	EnableStdin  bool
	LogPath      string
}

// Manager tracks a single managed game server subprocess with disk-space and graceful-stop guards.
type Manager struct {
	mu           sync.Mutex
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	stdinMu      sync.Mutex
	outMu        sync.Mutex
	outLines     []string
	lineSeq      uint64
	pid          int
	running      bool
	stopping     bool
	stopTimeout  time.Duration
	minFreeBytes int64
	dataDir      string
	hooks        Hooks
}

func New(dataDir string, minFreeBytes int64, stopTimeout time.Duration, hooks Hooks) *Manager {
	if stopTimeout <= 0 {
		stopTimeout = 60 * time.Second
	}
	return &Manager{
		dataDir:      dataDir,
		minFreeBytes: minFreeBytes,
		stopTimeout:  stopTimeout,
		hooks:        hooks,
	}
}

func (m *Manager) Status() (running bool, pid int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running, m.pid
}

func (m *Manager) Start(ctx context.Context, bin string, args []string, workDir string) (int, error) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return 0, fmt.Errorf("process already running (pid=%d)", m.pid)
	}
	m.mu.Unlock()

	if m.dataDir != "" {
		if err := space.EnsureCanStart(m.dataDir, m.minFreeBytes); err != nil {
			return 0, err
		}
	}
	if m.hooks.PreStart != nil {
		if err := m.hooks.PreStart(ctx); err != nil {
			return 0, fmt.Errorf("pre-start hook: %w", err)
		}
	}

	cmd := exec.Command(bin, args...)
	cmd.Dir = workDir
	hideConsoleWindow(cmd)

	var stdinPipe io.WriteCloser
	var err error
	closeStdin := func() {
		if stdinPipe != nil {
			_ = stdinPipe.Close()
			stdinPipe = nil
		}
	}
	if m.hooks.EnableStdin {
		stdinPipe, err = cmd.StdinPipe()
		if err != nil {
			return 0, fmt.Errorf("stdin pipe %s: %w", bin, err)
		}
	}

	var logFile *os.File
	var pipeReader io.ReadCloser
	if m.hooks.EnableStdin || m.hooks.LogPath != "" {
		if m.hooks.LogPath != "" {
			if err := os.MkdirAll(filepath.Dir(m.hooks.LogPath), 0o750); err != nil {
				closeStdin()
				return 0, fmt.Errorf("mkdir console log: %w", err)
			}
			f, fErr := os.OpenFile(m.hooks.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
			if fErr != nil {
				closeStdin()
				return 0, fmt.Errorf("open console log: %w", fErr)
			}
			logFile = f
		}
		pr, pw, pErr := os.Pipe()
		if pErr != nil {
			if logFile != nil {
				_ = logFile.Close()
			}
			closeStdin()
			return 0, fmt.Errorf("stdout pipe %s: %w", bin, pErr)
		}
		pipeReader = pr
		cmd.Stdout = pw
		cmd.Stderr = pw
		if err := cmd.Start(); err != nil {
			_ = pw.Close()
			_ = pr.Close()
			if logFile != nil {
				_ = logFile.Close()
			}
			closeStdin()
			return 0, fmt.Errorf("start %s: %w", bin, err)
		}
		_ = pw.Close()
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			closeStdin()
			return 0, fmt.Errorf("start %s: %w", bin, err)
		}
	}

	pid := cmd.Process.Pid
	m.mu.Lock()
	m.cmd = cmd
	m.stdin = stdinPipe
	m.pid = pid
	m.running = true
	m.stopping = false
	m.mu.Unlock()

	var pumpDone chan struct{}
	if pipeReader != nil {
		pumpDone = make(chan struct{})
		go func() {
			defer close(pumpDone)
			defer func() {
				_ = pipeReader.Close()
				if logFile != nil {
					_ = logFile.Close()
				}
			}()
			sc := bufio.NewScanner(pipeReader)
			sc.Buffer(make([]byte, 4096), 256*1024)
			for sc.Scan() {
				line := sc.Text()
				if logFile != nil {
					_, _ = fmt.Fprintln(logFile, line)
				}
				m.outMu.Lock()
				if len(m.outLines) >= 256 {
					m.outLines = append(m.outLines[1:], line)
				} else {
					m.outLines = append(m.outLines, line)
				}
				m.lineSeq++
				m.outMu.Unlock()
			}
		}()
	}

	go func() {
		waitErr := cmd.Wait()
		if pumpDone != nil {
			<-pumpDone
		}
		m.mu.Lock()
		graceful := m.stopping
		if m.stdin != nil {
			_ = m.stdin.Close()
			m.stdin = nil
		}
		m.running = false
		m.pid = 0
		m.cmd = nil
		m.stopping = false
		m.mu.Unlock()
		if m.hooks.OnExit != nil {
			m.hooks.OnExit(pid, waitErr, graceful)
		}
	}()
	return pid, nil
}

// SendCommand writes one line to the managed process stdin and waits briefly for console output lines.
func (m *Manager) SendCommand(ctx context.Context, line string) (string, error) {
	line = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(line, "\r", ""), "\n", ""))
	if line == "" {
		return "", fmt.Errorf("command is empty")
	}
	m.mu.Lock()
	running := m.running
	stdin := m.stdin
	m.mu.Unlock()
	if !running || stdin == nil {
		return "", fmt.Errorf("instance stdin console unavailable")
	}

	m.outMu.Lock()
	startSeq := m.lineSeq
	m.outMu.Unlock()

	m.stdinMu.Lock()
	_, err := io.WriteString(stdin, line+"\n")
	m.stdinMu.Unlock()
	if err != nil {
		return "", fmt.Errorf("write stdin command: %w", err)
	}

	// Wait briefly for interactive stdout response lines to settle.
	deadline := time.Now().Add(350 * time.Millisecond)
	lastSeq := startSeq
	lastChange := time.Now()
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return m.linesAfter(startSeq), ctx.Err()
		case <-time.After(35 * time.Millisecond):
		}
		m.outMu.Lock()
		curSeq := m.lineSeq
		m.outMu.Unlock()
		if curSeq != lastSeq {
			lastSeq = curSeq
			lastChange = time.Now()
			continue
		}
		if curSeq > startSeq && time.Since(lastChange) >= 80*time.Millisecond {
			break
		}
	}
	return m.linesAfter(startSeq), nil
}

func (m *Manager) linesAfter(startSeq uint64) string {
	m.outMu.Lock()
	defer m.outMu.Unlock()
	if m.lineSeq <= startSeq || len(m.outLines) == 0 {
		return ""
	}
	delta := int(m.lineSeq - startSeq)
	if delta > len(m.outLines) {
		delta = len(m.outLines)
	}
	return strings.Join(m.outLines[len(m.outLines)-delta:], "\n")
}

// Stop invokes GracefulStop first, waits up to stopTimeout, and kills the process only if it refuses to exit.
func (m *Manager) Stop(ctx context.Context) (forced bool, err error) {
	m.mu.Lock()
	if !m.running || m.cmd == nil || m.cmd.Process == nil {
		m.mu.Unlock()
		return false, nil
	}
	m.stopping = true
	proc := m.cmd.Process
	m.mu.Unlock()

	if m.hooks.GracefulStop != nil {
		_ = m.hooks.GracefulStop(ctx)
	}

	deadline := time.Now().Add(m.stopTimeout)
	for time.Now().Before(deadline) {
		if running, _ := m.Status(); !running {
			return false, nil
		}
		select {
		case <-ctx.Done():
			break
		case <-time.After(50 * time.Millisecond):
		}
	}
	if err := proc.Kill(); err != nil {
		if running, _ := m.Status(); !running {
			return false, nil
		}
		return true, fmt.Errorf("force kill pid %d: %w", proc.Pid, err)
	}
	// Wait briefly for reaper goroutine to clear state.
	for i := 0; i < 40; i++ {
		if running, _ := m.Status(); !running {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	return true, nil
}
