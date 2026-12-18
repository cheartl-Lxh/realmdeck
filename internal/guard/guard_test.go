package guard

import (
	"errors"
	"testing"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func TestEvaluateCrashMemoryDailyAndFallback(t *testing.T) {
	now := time.Date(2026, 12, 18, 5, 10, 0, 0, time.Local)
	cfg := config.GuardCfg{
		CrashRestart:       true,
		MemoryThresholdMB:  6144,
		DailyRestartTime:   "05:10",
		RequireEmptyServer: true,
	}

	if d := Evaluate(cfg, State{Crashed: true, Now: now}, nil); d.Action != ActionRestart {
		t.Fatalf("crash should restart immediately, got %+v", d)
	}

	// Memory threshold with players online -> block.
	d := Evaluate(cfg, State{MemoryUsedMB: 7000, Now: now}, func() (int, error) { return 2, nil })
	if d.Action != ActionBlockOnline {
		t.Fatalf("expected block when online>0, got %+v", d)
	}

	// Memory threshold with query failure -> degrade to manual confirmation.
	d = Evaluate(cfg, State{MemoryUsedMB: 7000, Now: now}, func() (int, error) { return 0, errors.New("telnet timeout") })
	if d.Action != ActionManualConfirmNeed {
		t.Fatalf("expected manual confirm on query failure, got %+v", d)
	}

	// Daily restart when empty -> restart once per day.
	d = Evaluate(cfg, State{MemoryUsedMB: 2048, Now: now}, func() (int, error) { return 0, nil })
	if d.Action != ActionRestart {
		t.Fatalf("expected daily restart when empty, got %+v", d)
	}
	d = Evaluate(cfg, State{MemoryUsedMB: 2048, Now: now, LastDailyDate: "2026-12-18"}, func() (int, error) { return 0, nil })
	if d.Action != ActionNone {
		t.Fatalf("expected no duplicate daily restart, got %+v", d)
	}
}
