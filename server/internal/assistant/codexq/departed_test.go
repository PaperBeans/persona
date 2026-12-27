package codexq

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A session is over when the ledger archived it, or when the node both left the question out of its listing and
// lists the session as ended. Neither half of the second alone ends a card: a listing leaves a question out while
// its inventory is partial, and a session can be listed as ended while its question is still listed.
func TestDepartedNeedsTheLedgerOrBothNodeReports(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		archived, unlisted, ended bool
		want                      bool
	}{
		{name: "pending and listed"},
		{name: "left out of a partial inventory", unlisted: true},
		{name: "session ended, question still listed", ended: true},
		{name: "left out and session ended", unlisted: true, ended: true, want: true},
		{name: "archived while listed", archived: true, want: true},
		{name: "archived and gone", archived: true, unlisted: true, ended: true, want: true},
	} {
		if got := Departed(tc.archived, tc.unlisted, tc.ended); got != tc.want {
			t.Errorf("%s: Departed(%t, %t, %t) = %t, want %t", tc.name, tc.archived, tc.unlisted, tc.ended, got, tc.want)
		}
	}
}

// Only native questions end with their session, the ledger is asked with the time the question was asked, and the
// node's session list is asked only about a question the listing left out.
func TestEndDepartedAsksTheLedgerAndTheNodeAboutNativeQuestions(t *testing.T) {
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	card := func(session string, native bool) proto.Interaction {
		ix := sampleNativeIx(at)
		ix.ID, ix.SessionID = "cxq_"+session, session
		if !native {
			ix.ToolName, ix.NativeQuestionIndices = "request_user_input", nil
		}
		return ix
	}
	held := []Held[string]{
		Holding("archived", card("archived", true), false),
		Holding("exited", card("exited", true), true),
		Holding("partial", card("partial", true), true),
		Holding("listed", card("exited", true), false),
		Holding("blocking", card("archived", false), true),
	}
	var ended, asked []string
	EndDeparted(held, func(machine, session string, since time.Time) bool {
		if machine != "mac-a" || !since.Equal(at) {
			t.Errorf("the ledger was asked about %s/%s at %v, want mac-a at %v", machine, session, since, at)
		}
		return session == "archived"
	}, func(ix proto.Interaction) bool {
		asked = append(asked, ix.ID)
		return ix.SessionID == "exited"
	}, func(c string) { ended = append(ended, c) })
	if got, want := strings.Join(ended, ","), "archived,exited"; got != want {
		t.Errorf("ended %q, want %q", got, want)
	}
	if got, want := strings.Join(asked, ","), "cxq_exited,cxq_partial"; got != want {
		t.Errorf("the node's session list was asked about %q, want %q", got, want)
	}
}

// The end pass holds the Codex cards of the machine it was called for, every machine's for "", and no other card.
func TestHeldOnTakesTheCodexCardsOfTheMachine(t *testing.T) {
	ix := sampleNativeIx(time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC))
	for _, tc := range []struct {
		name, machine string
		codex, want   bool
	}{
		{"its machine", "mac-a", true, true},
		{"every machine", "", true, true},
		{"another machine", "mac-b", true, false},
		{"not a Codex card", "mac-a", false, false},
	} {
		held, ok := HeldOn(tc.machine, "card", tc.codex, &ix, true)
		if ok != tc.want || ok && (held.card != "card" || held.ix.ID != ix.ID || !held.unlisted) {
			t.Errorf("%s: HeldOn = %+v, %t, want held=%t", tc.name, held, ok, tc.want)
		}
	}
}

// The outcome of a session that is over is a withdrawal with no answer, and it alone waits for an attempt that is
// at the node: rollout facts and a confirmed answer settle a card whatever its slot holds.
func TestSessionOverYieldsToAnAttemptAtTheNode(t *testing.T) {
	over := SessionOver()
	if over.Status() != "cancelled" || over.By() != db.EndedByWithdrawn || over.Resolution() != nil || over.TurnAborted() {
		t.Fatalf("SessionOver = %q by %q with %+v, turn aborted %t", over.Status(), over.By(), over.Resolution(), over.TurnAborted())
	}
	answer := proto.Resolution{Answers: map[string]string{"Color?": "Blue"}}
	receipt := Settled("resolved", "owner", &answer)

	free := NewAttemptSlot()
	release, ok := over.Hold(free)
	if !ok || len(free) != 1 {
		t.Fatalf("a free slot: ok=%t held=%d, want the slot taken while the end is saved", ok, len(free))
	}
	release()
	if len(free) != 0 {
		t.Fatal("the slot stayed held after the end was saved: the delivery worker could never look again")
	}
	if release, ok := over.Hold(nil); !ok {
		t.Fatal("a card with no queued answer has no attempt to wait for")
	} else {
		release()
	}

	busy := NewAttemptSlot()
	busy <- struct{}{} // an attempt is at the node
	release, ok = over.Hold(busy)
	release()
	if ok || len(busy) != 1 {
		t.Fatalf("an attempt at the node: ok=%t held=%d, want the end refused and the attempt's slot untouched", ok, len(busy))
	}
	release, ok = receipt.Hold(busy)
	release()
	if !ok || len(busy) != 1 {
		t.Fatalf("a receipt during an attempt: ok=%t held=%d, want it to settle without touching the slot", ok, len(busy))
	}
}

// Ending a card whose session is over drops its saved answer and wakes its worker; a settled answer keeps the
// intent it was matched against and marks the delivery done.
func TestOutcomeCloseDropsTheQueuedAnswerOnlyWhenTheSessionIsOver(t *testing.T) {
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	saved := &db.CodexQuestionIntent{By: "owner", At: at}

	intent, delivery, wait, recheck := saved, proto.QueueAnswer(at), "busy", make(chan struct{}, 1)
	SessionOver().Close(&intent, &delivery, &wait, recheck)
	if intent != nil || !delivery.IsOpen() || wait != "" || len(recheck) != 1 {
		t.Fatalf("session over: intent=%v delivery=%+v wait=%q woken=%d, want the answer dropped and the worker woken",
			intent, delivery, wait, len(recheck))
	}

	intent, delivery, wait, recheck = saved, proto.QueueAnswer(at), "busy", make(chan struct{}, 1)
	Settled("resolved", "owner", nil).Close(&intent, &delivery, &wait, recheck)
	if intent != saved || delivery.IsQueued() || delivery.IsUnconfirmed() || len(recheck) != 0 {
		t.Fatalf("settled: intent=%v delivery=%+v woken=%d, want the intent kept and the delivery done", intent, delivery, len(recheck))
	}
}

// The delivery loop reports after every attempt, with the slot free again: an end that waited for the attempt can
// then take the slot. It reports after a refusal the loop retries and after the attempt that ends the loop.
func TestDeliverReportsEachAttemptOnceItsSlotIsFree(t *testing.T) {
	ix := sampleNativeIx(time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC))
	ix.ExpiresAt = time.Now().Add(time.Hour)
	slot := NewAttemptSlot()
	recheck := make(chan struct{}, 1)
	var calls, rested int
	var heldAtRest []int
	Deliver(context.Background(), ix, proto.Resolution{}, "owner", time.Minute, nil, recheck, slot, deliveryFuncs{
		IsCurrentF: func() bool { return true },
		ShowF:      func() {},
		CallNodeF: func(context.Context, map[string]any) error {
			if len(slot) != 1 {
				t.Error("the attempt went to the node without holding its slot")
			}
			calls++
			if calls == 1 {
				Recheck(recheck) // ask again at once instead of waiting out the retry delay
				return &rpc.Error{Code: proto.CodexAnswerBusy}
			}
			return errors.New("connection lost")
		},
		SetWaitF:     func(string) bool { return false },
		LogWaitF:     func(string) {},
		MarkFailureF: func(context.Context, string) {},
		FinishF:      func(proto.Resolution, string, string) { t.Error("an unconfirmed native answer finished the card") },
		RestedF: func() {
			rested++
			heldAtRest = append(heldAtRest, len(slot))
		},
	})
	if calls != 2 || rested != 2 || heldAtRest[0] != 0 || heldAtRest[1] != 0 {
		t.Fatalf("calls=%d rested=%d slot held at rest=%v, want a report after each of two attempts with the slot free", calls, rested, heldAtRest)
	}
}

// A listing with native evidence says which pending native questions it left out, so the manager can tell a
// question the node no longer lists from one it lists as unreadable. A listing without that evidence ends what it
// leaves out, and reports nothing to keep.
func TestReconcileExistingReportsQuestionsTheListingLeftOut(t *testing.T) {
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	ix := sampleNativeIx(at)
	same := func(a, b proto.Interaction) bool { return a.ID == b.ID && a.CreatedAt.Equal(b.CreatedAt) }
	unreadable := ix
	unreadable.QuestionSourceUnavailable = true
	answered := "Blue"
	fact := proto.CodexQuestionFact{SessionID: proto.CodexSessionID(ix.SessionID), CallID: proto.CodexCallID(ix.ToolUseID), CreatedAt: at, Answer: &answered}
	for _, tc := range []struct {
		name     string
		evidence bool
		listed   []proto.Interaction
		facts    []proto.CodexQuestionFact
		want     map[string]bool
		wantGone int
	}{
		{name: "left out", evidence: true, want: map[string]bool{ix.ID: true}},
		{name: "listed", evidence: true, listed: []proto.Interaction{ix}, want: map[string]bool{ix.ID: false}},
		{name: "listed as unreadable", evidence: true, listed: []proto.Interaction{unreadable}, want: map[string]bool{ix.ID: false}},
		{name: "settled by a rollout fact", evidence: true, facts: []proto.CodexQuestionFact{fact}, want: map[string]bool{}},
		{name: "a node without native evidence", want: map[string]bool{}, wantGone: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listed := map[string]proto.Interaction{}
			for _, l := range tc.listed {
				listed[l.ID] = l
			}
			existing := []ExistingCard{NewExistingCard(ix.ID, ix, true, nil, proto.AnswerDelivery{}, false, false)}
			diff := ReconcileExisting(ix.MachineID, tc.evidence, tc.facts, existing, listed, same)
			got := map[string]bool{}
			diff.EachListing(func(id string, unlisted bool) { got[id] = unlisted })
			if len(got) != len(tc.want) || len(diff.Gone()) != tc.wantGone {
				t.Fatalf("listing report %v with %d gone, want %v with %d gone", got, len(diff.Gone()), tc.want, tc.wantGone)
			}
			for id, unlisted := range tc.want {
				if v, ok := got[id]; !ok || v != unlisted {
					t.Fatalf("listing report %v, want %v", got, tc.want)
				}
			}
		})
	}
	var zero ReconcileOutcome
	zero.EachListing(func(string, bool) { t.Error("the zero outcome reported a listing") })
}
