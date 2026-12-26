package botcard

import (
	"cmp"
	"slices"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const pendingScopeCap = 256

// PendingScopeQueue holds Feishu card delivery scope decisions and bounded occurrence-keyed
// deferral state for interactions waiting on delayed session provenance verification under
// persona_cards. All fields are unexported; the zero value is ready for use.
type PendingScopeQueue struct {
	mu      sync.Mutex
	pending map[string]proto.Interaction
}

// Admit evaluates Feishu interaction-card delivery scope. When track is true and persona_cards
// defers an unverified non-private session interaction, it queues the occurrence and rechecks
// provenance after recording so concurrent verification updates cannot be lost.
func (q *PendingScopeQueue) Admit(
	ix proto.Interaction,
	f assistantwire.FeishuFeatures,
	ready, track bool,
	botDrives, askDirect, askPersonaStarted, askSensitive, interactionEnded func() bool,
) bool {
	if !ready || !f.Cards || ix.Private {
		if track {
			q.Clear(ix)
		}
		return false
	}
	if botDrives() {
		if track {
			q.Clear(ix)
		}
		return true
	}
	if askDirect() || f.AllCards {
		if track {
			q.Clear(ix)
		}
		return !askSensitive()
	}
	if !f.PersonaCards {
		if track {
			q.Clear(ix)
		}
		return false
	}
	if askPersonaStarted() {
		if track {
			q.Clear(ix)
		}
		return !askSensitive()
	}
	if !track {
		return false
	}
	q.Note(ix)
	if interactionEnded() {
		q.Clear(ix)
		return false
	}
	if askPersonaStarted() {
		q.Clear(ix)
		return !askSensitive()
	}
	return false
}

// Note records a non-private, session-bearing interaction awaiting delayed provenance verification.
func (q *PendingScopeQueue) Note(ix proto.Interaction) {
	if ix.ID == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if ix.Private || ix.MachineID == "" || ix.SessionID == "" {
		delete(q.pending, ix.ID)
		return
	}
	if cur, ok := q.pending[ix.ID]; ok && !cur.CreatedAt.IsZero() && !ix.CreatedAt.IsZero() && ix.CreatedAt.Before(cur.CreatedAt) {
		return
	}
	if q.pending == nil {
		q.pending = map[string]proto.Interaction{}
	}
	if _, exists := q.pending[ix.ID]; !exists && len(q.pending) >= pendingScopeCap {
		var oldestID string
		first := true
		for id, cur := range q.pending {
			if first || cur.CreatedAt.Before(q.pending[oldestID].CreatedAt) ||
				(cur.CreatedAt.Equal(q.pending[oldestID].CreatedAt) && id < oldestID) {
				oldestID, first = id, false
			}
		}
		if !first {
			delete(q.pending, oldestID)
		}
	}
	q.pending[ix.ID] = ix
}

// Clear drops ix's queued entry if it belongs to the same occurrence.
func (q *PendingScopeQueue) Clear(ix proto.Interaction) {
	if ix.ID == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if cur, ok := q.pending[ix.ID]; ok && samePendingScopeOccurrence(cur, ix) {
		delete(q.pending, ix.ID)
	}
}

// Prune drops queued entries that are absent from live or belong to a superseded occurrence.
func (q *PendingScopeQueue) Prune(live map[string]proto.Interaction) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return
	}
	for id, cur := range q.pending {
		got, ok := live[id]
		if !ok || !samePendingScopeOccurrence(cur, got) {
			delete(q.pending, id)
		}
	}
}

// Take pops and returns queued non-private interactions matching machine and any session in sessionIDs,
// sorted deterministically by (CreatedAt, ID).
func (q *PendingScopeQueue) Take(machine string, sessionIDs []string, sameMachine func(string, string) bool) []proto.Interaction {
	if machine == "" || len(sessionIDs) == 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return nil
	}
	want := make(map[string]struct{}, len(sessionIDs))
	for _, sid := range sessionIDs {
		if sid != "" {
			want[sid] = struct{}{}
		}
	}
	if len(want) == 0 {
		return nil
	}
	var out []proto.Interaction
	for id, ix := range q.pending {
		if _, ok := want[ix.SessionID]; !ok {
			continue
		}
		if ix.MachineID != machine && (sameMachine == nil || !sameMachine(ix.MachineID, machine)) {
			continue
		}
		delete(q.pending, id)
		if !ix.Private {
			out = append(out, ix)
		}
	}
	slices.SortFunc(out, func(a, b proto.Interaction) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func samePendingScopeOccurrence(a, b proto.Interaction) bool {
	return a.CreatedAt.IsZero() || b.CreatedAt.IsZero() || a.CreatedAt.Equal(b.CreatedAt)
}
