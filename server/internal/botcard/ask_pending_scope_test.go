package botcard

import (
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPendingScopeQueueAdmitPolicyAndDelayedTake(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	var q PendingScopeQueue

	ixPending := proto.Interaction{ID: "ix_1", MachineID: "mac", SessionID: "s_delayed", Kind: proto.IxPermission, CreatedAt: t0}
	ixPrivate := proto.Interaction{ID: "ix_priv", MachineID: "mac", SessionID: "s_delayed", Kind: proto.IxQuestion, Private: true, CreatedAt: t0}
	ixEnded := proto.Interaction{ID: "ix_end", MachineID: "mac", SessionID: "s_ended", Kind: proto.IxPlan, CreatedAt: t0}

	fOn := assistantwire.FeishuFeatures{Main: true, Cards: true, PersonaCards: true}
	fOff := assistantwire.FeishuFeatures{Main: true, Cards: true, PersonaCards: false}
	never := func() bool { return false }

	// Unverified session defers under persona_cards and enters the pending queue.
	if q.Admit(ixPending, fOn, true, true, never, never, never, never, never) {
		t.Fatal("unverified session must not admit immediately")
	}
	// Private card never admits and never queues.
	if q.Admit(ixPrivate, fOn, true, true, never, never, never, never, never) {
		t.Fatal("private interaction must never admit")
	}
	// Already-ended interaction clears itself instead of lingering in the queue.
	if q.Admit(ixEnded, fOn, true, true, never, never, never, never, func() bool { return true }) {
		t.Fatal("ended interaction must not admit")
	}

	// Delayed verification pops only ixPending once.
	got := q.Take("mac", []string{"s_delayed", "s_ended"}, func(a, b string) bool { return a == b })
	if len(got) != 1 || got[0].ID != "ix_1" {
		t.Fatalf("Take = %+v, want [ix_1]", got)
	}
	// Repeating Take for the same session returns nothing.
	if again := q.Take("mac", []string{"s_delayed"}, func(a, b string) bool { return a == b }); len(again) != 0 {
		t.Fatalf("second Take duplicated %+v", again)
	}

	// Concurrent verification that flips true between initial check and post-Note recheck admits immediately without leaving a queued duplicate.
	calls := 0
	if !q.Admit(ixPending, fOn, true, true, never, never, func() bool {
		calls++
		return calls >= 2
	}, never, never) {
		t.Fatal("post-Note provenance recheck must admit concurrent verification")
	}
	if left := q.Take("mac", []string{"s_delayed"}, func(a, b string) bool { return a == b }); len(left) != 0 {
		t.Fatalf("concurrent admit left stale queued entry: %+v", left)
	}

	// Disabling persona_cards clears any queued entry and does not re-queue.
	q.Note(ixPending)
	if q.Admit(ixPending, fOff, true, true, never, never, never, never, never) {
		t.Fatal("persona_cards=false must not admit unverified session")
	}
	if left := q.Take("mac", []string{"s_delayed"}, func(a, b string) bool { return a == b }); len(left) != 0 {
		t.Fatalf("persona_cards=false should clear queued entry, got %+v", left)
	}
}

func TestPendingScopeQueueOccurrenceMonotonicityAndCap(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	var q PendingScopeQueue

	v1 := proto.Interaction{ID: "ix_same", MachineID: "mac", SessionID: "s1", CreatedAt: t0}
	v2 := proto.Interaction{ID: "ix_same", MachineID: "mac", SessionID: "s1", CreatedAt: t0.Add(5 * time.Second)}
	q.Note(v2)
	// An older out-of-order occurrence must not overwrite v2.
	q.Note(v1)
	// Clearing stale v1 must not remove v2.
	q.Clear(v1)
	got := q.Take("mac", []string{"s1"}, func(a, b string) bool { return a == b })
	if len(got) != 1 || !got[0].CreatedAt.Equal(v2.CreatedAt) {
		t.Fatalf("Take = %+v, want v2 occurrence", got)
	}

	// Bounded cap evicts oldest occurrences deterministically.
	for i := 0; i < pendingScopeCap+10; i++ {
		q.Note(proto.Interaction{
			ID: fmt.Sprintf("ix_%03d", i), MachineID: "mac", SessionID: "s_cap",
			CreatedAt: t0.Add(time.Duration(i) * time.Second),
		})
	}
	all := q.Take("mac", []string{"s_cap"}, func(a, b string) bool { return a == b })
	if len(all) != pendingScopeCap {
		t.Fatalf("len(Take) = %d, want cap %d", len(all), pendingScopeCap)
	}
	if all[0].ID != "ix_010" {
		t.Fatalf("oldest surviving entry = %s, want ix_010", all[0].ID)
	}
}
