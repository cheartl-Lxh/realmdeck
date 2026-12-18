package guard

import (
	"fmt"
	"time"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

type DecisionAction string

const (
	ActionNone              DecisionAction = "none"
	ActionRestart           DecisionAction = "restart"
	ActionBlockOnline       DecisionAction = "block_players_online"
	ActionManualConfirmNeed DecisionAction = "manual_confirm_required"
)

type Decision struct {
	Action DecisionAction
	Reason string
}

type State struct {
	Crashed       bool
	MemoryUsedMB  int
	Now           time.Time
	LastDailyDate string // YYYY-MM-DD (local time)
}

// PlayerCounter returns online player count or an error when querying fails/is unsupported.
type PlayerCounter func() (int, error)

// Evaluate decides whether to restart an instance.
// For planned/memory restarts with RequireEmptyServer=true, online>0 blocks and query failure
// degrades safely to manual_confirm_required (never blindly kicking players).
func Evaluate(cfg config.GuardCfg, st State, countPlayers PlayerCounter) Decision {
	if st.Crashed {
		if cfg.CrashRestart {
			return Decision{Action: ActionRestart, Reason: "process crashed"}
		}
		return Decision{Action: ActionNone, Reason: "crash restart disabled"}
	}

	triggerReason := ""
	if cfg.MemoryThresholdMB > 0 && st.MemoryUsedMB >= cfg.MemoryThresholdMB {
		triggerReason = fmt.Sprintf("memory %dMB >= threshold %dMB", st.MemoryUsedMB, cfg.MemoryThresholdMB)
	} else if cfg.DailyRestartTime != "" {
		today := st.Now.Format("2006-01-02")
		hhmm := st.Now.Format("15:04")
		if hhmm == cfg.DailyRestartTime && st.LastDailyDate != today {
			triggerReason = fmt.Sprintf("scheduled daily restart %s", cfg.DailyRestartTime)
		}
	}
	if triggerReason == "" {
		return Decision{Action: ActionNone, Reason: "within thresholds"}
	}

	if !cfg.RequireEmptyServer {
		return Decision{Action: ActionRestart, Reason: triggerReason}
	}
	if countPlayers == nil {
		return Decision{Action: ActionManualConfirmNeed, Reason: triggerReason + "; player query unsupported"}
	}
	n, err := countPlayers()
	if err != nil {
		return Decision{Action: ActionManualConfirmNeed, Reason: triggerReason + "; player query failed: " + err.Error()}
	}
	if n > 0 {
		return Decision{Action: ActionBlockOnline, Reason: fmt.Sprintf("%s; %d player(s) online", triggerReason, n)}
	}
	return Decision{Action: ActionRestart, Reason: triggerReason + "; server empty"}
}
