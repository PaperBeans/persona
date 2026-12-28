package integration_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/proto"
)

// olderAgentRound is a supervised task whose first agent ended round 1 and stays open and idle, and whose second
// agent was linked for round 2, started it and was interrupted before it ended (#42817).
type olderAgentRound struct {
	s       *assistant.Service
	hub     *rrHub
	todoID  string
	firstID string
	second  proto.Session // the second agent's row at rest, interrupted
	t1, t2  time.Time     // round 1's end, the interruption
	judged  int32         // judge calls before the interruption
}

// olderAgentFirstRow is the first agent's row: open and idle since at.
func olderAgentFirstRow(id string, at time.Time, rev int64) proto.Session {
	return proto.Session{
		SessionID: id, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
		Title: "Codex parent", Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/code/app",
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: at, Rev: rev,
	}
}

// startOlderAgentRound runs round 1 to its judgment on the first agent, links a second agent on machine, starts it and
// interrupts it. stopped: the second agent's runtime ended with the interruption (a read-only row); else its session
// stays open and idle too.
func startOlderAgentRound(t *testing.T, machine string, stopped bool) *olderAgentRound {
	t.Helper()
	s, hub, _, todoID, firstID := setupCrossMachineRRTask(t)
	w := &olderAgentRound{s: s, hub: hub, todoID: todoID, firstID: firstID, t1: time.Now().UTC()}
	hub.setItems(firstID, closedCodexItems(w.t1, "older-r1", "Round 1 reply.")...)
	first := olderAgentFirstRow(firstID, w.t1, 10)
	hub.setSessions("box", first)
	rr5NodeSessions(s, "box", first)
	runDoneCheck(t, s, todoID)
	waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
	})

	secondID := "01a27903-second-agent"
	working := proto.Session{
		SessionID: secondID, MachineID: machine, Agent: "codex", SourceKind: "codex_app_server",
		Title: "Round 2 worker", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: time.Now().UTC(), Rev: 1,
	}
	w.setRows(machine, first, working)
	if code, body := resumeHTTPJSON(t, s, http.MethodPut, "/api/v1/todos/"+todoID+"/agents/"+machine+"/"+secondID, nil); code != http.StatusOK {
		t.Fatalf("PUT link the second agent = %d: %s", code, body)
	}
	s.TurnStarted(t.Context(), assistant.SessionRef{MachineID: machine, SessionID: secondID})
	waitSettleUntil(t, "round 2 open", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
	})

	w.t2 = time.Now().UTC().Add(time.Second)
	hub.setItems(secondID, abortedCodexItems(w.t2, "older-r2", "Round 2 interrupted halfway")...)
	w.second = working
	w.second.Status, w.second.State, w.second.UpdatedAt, w.second.Rev = proto.StatusIdle, proto.StateIdle, w.t2, 8
	if stopped {
		w.second = stoppedRow(machine, secondID, "Round 2 worker", "codex", false, "", w.t2, 8)
	}
	w.judged = hub.judgeCalls.Load()
	w.setRows(machine, first, w.second)
	return w
}

// setRows publishes the first agent's row on "box" and the second agent's on machine, as the hub lists them and as
// the nodes report them.
func (w *olderAgentRound) setRows(machine string, first, second proto.Session) {
	if machine == "box" {
		w.hub.setSessions("box", first, second)
		rr5NodeSessions(w.s, "box", first, second)
		return
	}
	w.hub.setSessions("box", first)
	rr5NodeSessions(w.s, "box", first)
	w.hub.setSessions(machine, second)
	rr5NodeSessions(w.s, machine, second)
}

// toldInterrupted counts the supervision messages that told the supervisor the task's round was interrupted.
func (w *olderAgentRound) toldInterrupted() (n int) {
	w.hub.resumeFakeHub.mu.Lock()
	defer w.hub.resumeFakeHub.mu.Unlock()
	for _, m := range w.hub.resumeFakeHub.sends {
		if text := fmt.Sprint(m["text"]); m["session_id"] == "main0001" && strings.Contains(text, w.todoID) && strings.Contains(text, "signal=interrupted") {
			n++
		}
	}
	return n
}

// TestInterruptedSecondAgentIsNotJudgedOnTheFirstAgentsEarlierTurn: the first agent ended round 1 and stays open and
// idle; a second agent is linked for round 2, starts and is interrupted. Whether the manager hears the interrupted end
// or only its sweep finds the second agent at rest, the first agent's turn from before round 2 does not end round 2:
// nothing is judged, the round stays open, and the acceptance is refused (#42817, case 1).
func TestInterruptedSecondAgentIsNotJudgedOnTheFirstAgentsEarlierTurn(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, tc := range []struct {
		name    string
		machine string
		stopped bool
		heard   bool
	}{
		{name: "same_computer/left_idle/sweep_only", machine: "box"},
		{name: "same_computer/left_idle/end_heard", machine: "box", heard: true},
		{name: "same_computer/stopped/sweep_only", machine: "box", stopped: true},
		{name: "same_computer/stopped/end_heard", machine: "box", stopped: true, heard: true},
		{name: "other_computer/left_idle/sweep_only", machine: "box2"},
		{name: "other_computer/stopped/sweep_only", machine: "box2", stopped: true},
		{name: "other_computer/stopped/end_heard", machine: "box2", stopped: true, heard: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := startOlderAgentRound(t, tc.machine, tc.stopped)
			if tc.heard {
				w.s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: tc.machine, SessionID: w.second.SessionID})
			}
			runSupervisionSweeps(t, w.s, w.hub.settleIntegrationHub, 8)

			cur := readStaleTodo(t, w.s, w.todoID)
			if cur.DoneAt != nil || cur.Supervision == nil || cur.Supervision.ResumedAt == nil {
				t.Fatalf("round 2 was closed although its only worker was interrupted: %+v", cur.Supervision)
			}
			if got := w.hub.judgeCalls.Load() - w.judged; got != 0 {
				t.Fatalf("round 2 was judged %d time(s) on a turn from before it: %s", got, lastJudgeBody(w.hub))
			}
			if got := w.toldInterrupted(); got != 1 {
				t.Fatalf("the supervisor was told of the interruption %d time(s), want once", got)
			}
			if err := acceptTask(t, w.s, w.todoID); err == nil {
				t.Fatal("task_review(accepted) succeeded on a round nobody finished")
			}
			if cur = readStaleTodo(t, w.s, w.todoID); cur.DoneAt != nil || cur.Supervision == nil || cur.Supervision.ResumedAt == nil {
				t.Fatalf("the refused acceptance closed the task or dropped round 2: %+v", cur.Supervision)
			}
		})
	}
}
