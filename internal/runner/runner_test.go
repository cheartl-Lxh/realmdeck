package runner

import (
	"context"
	"math"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("REALMDECK_HELPER") != "1" {
		return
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
