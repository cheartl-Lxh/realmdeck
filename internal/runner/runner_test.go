package runner

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("REALMDECK_HELPER") != "1" {
		return
	}
	if os.Getenv("REALMDECK_HELPER_ECHO") == "1" {
		fmt.Println("Listening on port 7777")
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			txt := strings.TrimSpace(sc.Text())
			if txt == "exit" {
				fmt.Println("Saving world...")
				os.Exit(0)
			}
			fmt.Println("ECHO:" + txt)
		}
		os.Exit(0)
	}
	time.Sleep(5 * time.Second)
	os.Exit(0)
}

func TestStartStopAndLowSpaceBlock(t *testing.T) {
	t.Setenv("REALMDECK_HELPER", "1")
	dataDir := t.TempDir()

	low := New(dataDir, math.MaxInt64, time.Second, Hooks{})
	if _, err := low.Start(context.Background(), os.Args[0], []string{"-test.run=TestHelperProcess"}, dataDir); err == nil {
		t.Fatal("expected Start to refuse launch under low disk space")
	}

	var preCalled, stopCalled, exited atomic.Bool
	mgr := New(dataDir, 1024, 300*time.Millisecond, Hooks{
		PreStart: func(context.Context) error {
			preCalled.Store(true)
			return nil
		},
		GracefulStop: func(context.Context) error {
			stopCalled.Store(true)
			return nil
		},
		OnExit: func(int, error, bool) {
			exited.Store(true)
		},
	})

	pid, err := mgr.Start(context.Background(), os.Args[0], []string{"-test.run=TestHelperProcess"}, dataDir)
	if err != nil || pid <= 0 {
		t.Fatalf("Start failed: pid=%d err=%v", pid, err)
	}
	if !preCalled.Load() {
		t.Fatal("PreStart hook was not invoked")
	}
	if running, gotPID := mgr.Status(); !running || gotPID != pid {
		t.Fatalf("unexpected status: running=%v pid=%d", running, gotPID)
	}

	forced, err := mgr.Stop(context.Background())
	if err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if !stopCalled.Load() || !forced || !exited.Load() {
		t.Fatalf("expected graceful attempt + timeout kill + OnExit, got stop=%v forced=%v exited=%v",
			stopCalled.Load(), forced, exited.Load())
	}
	if running, _ := mgr.Status(); running {
		t.Fatal("process should be marked stopped after Stop")
	}
}

func TestStdinCommandAndLogTee(t *testing.T) {
	t.Setenv("REALMDECK_HELPER", "1")
	t.Setenv("REALMDECK_HELPER_ECHO", "1")
	dataDir := t.TempDir()
	logPath := filepath.Join(dataDir, "logs", "console.log")

	var exited atomic.Bool
	var mgr *Manager
	mgr = New(dataDir, 1024, time.Second, Hooks{
		EnableStdin: true,
		LogPath:     logPath,
		GracefulStop: func(ctx context.Context) error {
			_, err := mgr.SendCommand(ctx, "exit")
			return err
		},
		OnExit: func(int, error, bool) {
			exited.Store(true)
		},
	})
	if _, err := mgr.Start(context.Background(), os.Args[0], []string{"-test.run=TestHelperProcess"}, dataDir); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	out, err := mgr.SendCommand(context.Background(), "say hello")
	if err != nil || !strings.Contains(out, "ECHO:say hello") {
		t.Fatalf("SendCommand unexpected: out=%q err=%v", out, err)
	}
	forced, err := mgr.Stop(context.Background())
	if err != nil || forced || !exited.Load() {
		t.Fatalf("expected clean exit via stdin exit, got forced=%v err=%v exited=%v", forced, err, exited.Load())
	}
	raw, err := os.ReadFile(logPath)
	if err != nil || !strings.Contains(string(raw), "Listening on port 7777") || !strings.Contains(string(raw), "ECHO:say hello") {
		t.Fatalf("unexpected console log: %q err=%v", raw, err)
	}
}
