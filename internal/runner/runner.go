package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

type Hooks struct {
	PreStart     func(ctx context.Context) error
	GracefulStop func(ctx context.Context) error
	OnExit       func(pid int, err error, graceful bool)
}

// Manager tracks a single managed game server subprocess with disk-space and graceful-stop guards.
type Manager struct {
	mu           sync.Mutex
	cmd          *exec.Cmd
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
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", bin, err)
	}

	pid := cmd.Process.Pid
	m.mu.Lock()
	m.cmd = cmd
	m.pid = pid
	m.running = true
	m.stopping = false
	m.mu.Unlock()

	go func() {
		waitErr := cmd.Wait()
		m.mu.Lock()
		graceful := m.stopping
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
