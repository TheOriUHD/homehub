package patchpilot

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

// chainLate is how long after its predecessor finished a chained schedule may
// still start. Past it (HomeHub was down, say) the round is skipped: patching
// a cluster node hours after its partner, at a time nobody planned for, is
// worse than waiting for the next round.
const chainLate = 6 * time.Hour

type chainAction int

const (
	chainWait chainAction = iota
	chainRun
	chainSkip
)

// chainStep decides what a chained schedule does about the next scheduled run
// of the schedule it follows: wait for it to end (and the delay to pass), start,
// or skip this round with a reason. Only a run that ended in success is
// followed; failed, partial and cancelled runs all mean the first part did not
// go cleanly, and the second must not start on top of that.
func chainStep(pred *store.PatchpilotRun, predName string, delay time.Duration, now time.Time) (chainAction, string) {
	if pred == nil || pred.Status == "running" {
		return chainWait, ""
	}
	if pred.Status != "success" {
		return chainSkip, fmt.Sprintf("Not started: %s ended %s", predName, pred.Status)
	}
	if pred.FinishedAt == nil {
		return chainWait, ""
	}
	due := pred.FinishedAt.Add(delay)
	if now.Before(due) {
		return chainWait, ""
	}
	if now.After(due.Add(chainLate)) {
		return chainSkip, fmt.Sprintf("Not started: %s finished at %s, too long ago to follow",
			predName, pred.FinishedAt.Local().Format("2006-01-02 15:04"))
	}
	return chainRun, ""
}

// FollowChains starts or skips the chained schedules whose predecessor has a
// scheduled run to act on. It runs on the scheduler's minute tick; every
// decision is stored first (chain_since), so a restart never starts a round
// twice.
func (r *Registry) FollowChains(ctx context.Context, now time.Time) {
	chained, err := r.store.ChainedPatchpilotSchedules(ctx)
	if err != nil {
		r.logger.Error("patchpilot chains", "error", err)
		return
	}
	for _, sc := range chained {
		pred, err := r.store.GetPatchpilotSchedule(ctx, *sc.AfterScheduleID)
		if err != nil || pred.IntegrationID != sc.IntegrationID {
			continue
		}
		run, err := r.store.NextPredecessorRun(ctx, pred.ID, sc.ChainSince)
		if err != nil {
			r.logger.Error("patchpilot chain", "schedule", sc.Name, "error", err)
			continue
		}
		action, reason := chainStep(run, pred.Name, time.Duration(sc.AfterDelayMinutes)*time.Minute, now)
		switch action {
		case chainSkip:
			_ = r.store.MarkPatchpilotChainHandled(ctx, sc.ID, run.StartedAt, nil, reason)
			r.logger.Info("chained schedule skipped", "schedule", sc.Name, "reason", reason)
		case chainRun:
			if err := r.store.MarkPatchpilotChainHandled(ctx, sc.ID, run.StartedAt, &now, ""); err != nil {
				continue
			}
			hostIDs, err := r.store.PatchpilotScheduleHostIDs(ctx, sc.ID)
			if err != nil || len(hostIDs) == 0 {
				continue
			}
			id := sc.ID
			if _, err := r.StartRun(ctx, sc.IntegrationID, "scheduled", &id, hostIDs, sc.SuppressReboot); err != nil {
				// StartRun records overlap and pre-flight skips on the schedule.
				r.logger.Info("chained run not started", "schedule", sc.Name, "reason", err.Error())
			}
		}
	}
}

// ChainProblem reports why schedule id (uuid.Nil for a new one) may not follow
// after, or "". The predecessor must be in the same fleet, and the chain must
// not loop back: schedules that all wait for each other never run.
func ChainProblem(ctx context.Context, st *store.Store, fleetID, id, after uuid.UUID) string {
	seen := map[uuid.UUID]bool{id: true}
	cur := after
	for depth := 0; depth < 32; depth++ {
		if seen[cur] {
			return "a schedule cannot follow itself, directly or through others"
		}
		seen[cur] = true
		sc, err := st.GetPatchpilotSchedule(ctx, cur)
		if err != nil || sc.IntegrationID != fleetID {
			return "the schedule to follow is not in this fleet"
		}
		if sc.AfterScheduleID == nil {
			return ""
		}
		cur = *sc.AfterScheduleID
	}
	return "the chain of schedules is too long"
}
