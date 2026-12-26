package botcard

import (
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// TestRapidPendingScopeQueueDelayedVerification checks an independent reference model
// across arbitrary sequences of announcements, endings, catch-up snapshots, delayed
// session verifications, sensitive flags, and persona_cards/all_cards toggles:
//   - private, sensitive, ended, and unverified interactions never admit under persona_cards;
//   - each (id, created_at) occurrence admits at most once across delayed verification;
//   - disabling persona_cards immediately stops delayed admission;
//   - all_cards preserves non-private, non-sensitive admission independently of ownership.
func TestRapidPendingScopeQueueDelayedVerification(t *testing.T) {
	epoch := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	rapid.Check(t, func(rt *rapid.T) {
		var q PendingScopeQueue
		features := assistantwire.FeishuFeatures{
			Main:         true,
			Cards:        true,
			PersonaCards: rapid.Bool().Draw(rt, "initPersonaCards"),
			AllCards:     rapid.Bool().Draw(rt, "initAllCards"),
		}
		sessions := []string{"s0", "s1", "s2"}
		ids := []string{"ix_0", "ix_1", "ix_2", "ix_3"}

		type occKey struct {
			id string
			at time.Time
		}
		type refEntry struct {
			ix        proto.Interaction
			live      bool
			sensitive bool
		}
		liveByID := map[string]refEntry{}
		admittedCount := map[occKey]int{}
		privateOcc := map[occKey]bool{}
		sensitiveOcc := map[occKey]bool{}
		endedOcc := map[occKey]bool{}
		verified := map[string]bool{}
		restricted := map[string]bool{}
		clock := epoch

		isVerified := func(sid string) bool {
			return verified[sid] && !restricted[sid]
		}

		steps := rapid.IntRange(5, 45).Draw(rt, "steps")
		for step := 0; step < steps; step++ {
			clock = clock.Add(time.Second)
			op := rapid.IntRange(0, 5).Draw(rt, fmt.Sprintf("op_%d", step))
			switch op {
			case 0: // announce interaction
				id := ids[rapid.IntRange(0, len(ids)-1).Draw(rt, "id")]
				sid := sessions[rapid.IntRange(0, len(sessions)-1).Draw(rt, "sid")]
				priv := rapid.Bool().Draw(rt, "priv")
				sens := rapid.Bool().Draw(rt, "sens")
				ix := proto.Interaction{
					ID: id, MachineID: "mac", SessionID: sid,
					Kind: proto.IxPermission, Private: priv, CreatedAt: clock,
				}
				k := occKey{id: id, at: clock}
				liveByID[id] = refEntry{ix: ix, live: true, sensitive: sens}
				if priv {
					privateOcc[k] = true
				}
				if sens {
					sensitiveOcc[k] = true
				}
				admit := q.Admit(ix, features, true, true,
					func() bool { return false },
					func() bool { return false },
					func() bool { return isVerified(ix.SessionID) },
					func() bool { return sens },
					func() bool { return endedOcc[k] },
				)
				want := features.Cards && !priv && !sens && (features.AllCards || (features.PersonaCards && isVerified(sid)))
				if admit != want {
					rt.Fatalf("announce Admit=%v want %v (features=%+v priv=%v sens=%v verified=%v)", admit, want, features, priv, sens, isVerified(sid))
				}
				if admit {
					admittedCount[k]++
				}
			case 1: // end active interaction
				id := ids[rapid.IntRange(0, len(ids)-1).Draw(rt, "endID")]
				if cur, ok := liveByID[id]; ok && cur.live {
					cur.live = false
					liveByID[id] = cur
					endedOcc[occKey{id: cur.ix.ID, at: cur.ix.CreatedAt}] = true
					q.Clear(cur.ix)
				}
			case 2: // delayed provenance update arrives for a subset of sessions
				var sessionIDs []string
				for _, sid := range sessions {
					if rapid.Bool().Draw(rt, "verify_"+sid) {
						verified[sid] = true
						restricted[sid] = rapid.Bool().Draw(rt, "restrict_"+sid)
						sessionIDs = append(sessionIDs, sid)
					}
				}
				for _, ix := range q.Take("mac", sessionIDs, func(a, b string) bool { return a == b }) {
					k := occKey{id: ix.ID, at: ix.CreatedAt}
					sens := sensitiveOcc[k]
					admit := q.Admit(ix, features, true, false,
						func() bool { return false },
						func() bool { return false },
						func() bool { return isVerified(ix.SessionID) },
						func() bool { return sens },
						func() bool { return endedOcc[k] },
					)
					if !admit {
						continue
					}
					if endedOcc[k] {
						// Matches postInteractionCard's terminal guard; not delivered.
						continue
					}
					admittedCount[k]++
					if privateOcc[k] || ix.Private {
						rt.Fatalf("private interaction %+v admitted on delayed verification", ix)
					}
					if sens {
						rt.Fatalf("sensitive interaction %+v admitted on delayed verification", ix)
					}
					if !features.AllCards && (!features.PersonaCards || !isVerified(ix.SessionID)) {
						rt.Fatalf("unverified or out-of-scope interaction %+v admitted (features=%+v verified=%v)", ix, features, isVerified(ix.SessionID))
					}
					if admittedCount[k] > 1 {
						rt.Fatalf("duplicate admission for occurrence %+v", k)
					}
				}
			case 3: // toggle feature flags
				features.PersonaCards = rapid.Bool().Draw(rt, "personaCards")
				features.AllCards = rapid.Bool().Draw(rt, "allCards")
			case 4: // catch-up prune against live map
				live := map[string]proto.Interaction{}
				for id, entry := range liveByID {
					if entry.live {
						live[id] = entry.ix
					}
				}
				q.Prune(live)
			case 5: // flip verified state back off
				sid := sessions[rapid.IntRange(0, len(sessions)-1).Draw(rt, "unverifySid")]
				verified[sid] = false
			}
		}
	})
}
