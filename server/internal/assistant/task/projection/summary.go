// Package projection adapts the canonical to-do view to the flat Core Task read model.
//
//persona:layer library
package projection

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Summary maps the shared execution and supervision projection to the Core wire vocabulary.
func Summary(manager assistantwire.TaskManagerID, id assistantwire.TaskID, title assistantwire.TaskTitle, updated time.Time,
	view assistantwire.TodoSummary, section string, wait *assistantwire.TodoWait, gate bool, coreGateWait *assistantwire.CoreTaskWait,
) assistantwire.TaskSummary {
	phase := phaseOf(view, section)
	if coreGateWait != nil {
		phase = assistantwire.CoreTaskPhaseWaiting
	} else {
		coreGateWait = waitOf(wait, gate)
	}
	return assistantwire.TaskSummary{
		ID: id, Manager: manager, Title: title, UpdatedAt: updated.UTC(),
		Phase: phase, Wait: coreGateWait,
	}
}

func phaseOf(view assistantwire.TodoSummary, section string) assistantwire.CoreTaskPhase {
	if section == string(assistantwire.TodoBoardSectionKeyPendingReview) {
		return assistantwire.CoreTaskPhasePendingReview
	}
	switch view.Phase {
	case assistantwire.TodoPhaseNeedsYou:
		return assistantwire.CoreTaskPhaseNeedsYou
	case assistantwire.TodoPhaseWorking:
		return assistantwire.CoreTaskPhaseWorking
	case assistantwire.TodoPhaseWaiting:
		return assistantwire.CoreTaskPhaseWaiting
	case assistantwire.TodoPhaseReady:
		return assistantwire.CoreTaskPhasePendingReview
	case assistantwire.TodoPhaseDone:
		if view.Reason == assistantwire.TodoReasonCanceled {
			return assistantwire.CoreTaskPhaseCancelled
		}
		return assistantwire.CoreTaskPhaseDone
	default:
		return assistantwire.CoreTaskPhaseIdle
	}
}

func waitOf(wait *assistantwire.TodoWait, gate bool) *assistantwire.CoreTaskWait {
	if wait == nil {
		return nil
	}
	kind := assistantwire.TaskWaitKind(wait.Kind)
	switch {
	case gate || wait.Kind == assistantwire.TodoWaitKindTodoHandoff:
		kind = assistantwire.TaskWaitKindDependency
	case wait.Kind == assistantwire.TodoWaitKindPersonReply:
		kind = assistantwire.TaskWaitKindUser
	case wait.Kind == assistantwire.TodoWaitKindExternalEvent || wait.Kind == assistantwire.TodoWaitKindMergeReview ||
		wait.Kind == assistantwire.TodoWaitKindPrMerge:
		kind = assistantwire.TaskWaitKindExternal
	}
	return &assistantwire.CoreTaskWait{
		Kind: kind, Reason: assistantwire.TaskWaitReason(wait.Reason), WakeAt: wait.WakeAt, Until: wait.Until,
	}
}

// Count adds one visible row to the flat Core list's filter totals.
// TaskListCounts.NeedsYou counts rows in the needs_you phase, including decisions
// that can wait when they have that phase. Navigation badges and /api/v1/todos use
// TodoCounts.NeedsYou (todos_needs_you) for immediate, non-quiet attention.
func Count(c *assistantwire.TaskListCounts, phase assistantwire.CoreTaskPhase) {
	if assistantwire.TaskListFilterClosed.Matches(phase) {
		c.Closed++
		return
	}
	c.Open++
	if phase == assistantwire.CoreTaskPhaseNeedsYou {
		c.NeedsYou++
	}
}

// ExternalRun adapts a stored generic binding to the Core Task contract.
func ExternalRun(run *assistantwire.TodoExternalRun) *assistantwire.TaskExternalRun {
	if run == nil {
		return nil
	}
	return &assistantwire.TaskExternalRun{
		Source: assistantwire.TaskExternalRunSource(run.Source), RunID: assistantwire.TaskExternalRunID(run.RunID),
		Status: assistantwire.TaskExternalRunStatus(run.Status), UpdatedAt: run.UpdatedAt,
		Summary: assistantwire.TaskExternalRunSummary(run.Summary), URL: assistantwire.TaskExternalRunURL(run.URL),
	}
}
