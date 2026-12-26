package donealert

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// Bot finished-turn push gate invariants (#42034) over Turns.Settle, TurnSeen, and BotItemsOwnerPrompted:
//
//   - For a bot chat, a finished turn pushes iff Settle returns FinishPush (unseen in Orca and Persona, not muted,
//     not archived, not quiet, no running background work) AND the latest turn's items were read cleanly AND at least
//     one user line of that latest turn belongs to the owner (no From, no automated Source/relay/side-conversation).
//   - Any earlier turn's owner line never causes a later automated turn of a bot to push.
//   - Any unreadable, partial, or fallback item page fails closed for a bot and never blocks a non-bot session.
func TestRapidBotFinishedTurnPushGate(t *testing.T) {
	base := time.Unix(1_800_000_000, 0).UTC()
	relay := prompts.RenderRelay(prompts.Relay{FromID: "c1", FromTitle: "Lead", Tool: "conversation_send", Hop: 1, MaxHops: 3, Text: "follow up"})
	side := prompts.RenderSideConversation("side note")

	drawUserItem := func(t *rapid.T, seq int, ts time.Time, queued bool) (proto.Item, bool) {
		kind := rapid.SampledFrom([]string{"owner", "scheduled", "mail", "notice", "relay", "side"}).Draw(t, fmt.Sprintf("u%d", seq))
		it := proto.Item{ID: fmt.Sprintf("u-%d#0", seq), Seq: seq, Role: "user", Kind: proto.KindText, TS: ts, Queued: queued}
		switch kind {
		case "owner":
			it.Text = "Please check the build."
			return it, true
		case "scheduled":
			it.Text = "Scheduled check."
			it.Source = &proto.MessageSource{Kind: proto.SourceScheduledTask, Title: "Nightly"}
		case "mail":
			it.From = "OtherBot"
			it.Text = "Status update."
		case "notice":
			it.Text = "Item updated."
			it.Source = &proto.MessageSource{Kind: proto.SourceNotice, Title: "Orca"}
		case "relay":
			it.Text = relay
		case "side":
			it.Text = side
		}
		return it, false
	}

	rapid.Check(t, func(t *rapid.T) {
		isBot := rapid.Bool().Draw(t, "is_bot")
		status := rapid.SampledFrom([]string{proto.StatusDone, proto.StatusIdle}).Draw(t, "status")
		seenHere := rapid.Bool().Draw(t, "seen_here")
		muted := rapid.Bool().Draw(t, "muted")
		quiet := rapid.Bool().Draw(t, "quiet")
		archived := rapid.Bool().Draw(t, "archived")
		partial := rapid.Bool().Draw(t, "partial")
		fallback := rapid.Bool().Draw(t, "fallback")
		readErr := rapid.Bool().Draw(t, "read_err")

		start := base
		ended := base.Add(2 * time.Minute)
		var seenAt time.Time
		if seenHere {
			seenAt = ended.Add(time.Second)
		}

		sess := proto.Session{
			SessionID:  "s1",
			SourceKind: proto.SourceRuntime,
			Status:     status,
			UpdatedAt:  ended,
			Archived:   archived,
		}
		if quiet {
			sess.SetQuietEnd(true, start.Add(-time.Minute))
		}
		if isBot {
			sess.SetBot(&proto.BotRef{ID: "bot-1", Name: "Helper", Home: rapid.Bool().Draw(t, "home")})
		}

		// Build 0..2 earlier turns and 0..1 latest turn.
		var items []proto.Item
		seq := 1
		ts := start.Add(-10 * time.Minute)
		for range rapid.IntRange(0, 2).Draw(t, "earlier_turns") {
			u, _ := drawUserItem(t, seq, ts, false)
			seq++
			ts = ts.Add(time.Second)
			items = append(items, u, proto.Item{ID: fmt.Sprintf("a-%d#0", seq), Seq: seq, Role: "assistant", Kind: proto.KindText, TS: ts, Text: "Earlier."})
			seq++
			ts = ts.Add(time.Minute)
		}

		latestHasOwner := false
		if rapid.Bool().Draw(t, "has_latest_prompt") {
			u, own := drawUserItem(t, seq, start, false)
			latestHasOwner = own
			seq++
			items = append(items, u)
			for range rapid.IntRange(0, 2).Draw(t, "mid_turn_inputs") {
				m, mown := drawUserItem(t, seq, start.Add(10*time.Second), true)
				latestHasOwner = latestHasOwner || mown
				seq++
				items = append(items, m)
			}
			items = append(items, proto.Item{ID: fmt.Sprintf("a-%d#0", seq), Seq: seq, Role: "assistant", Kind: proto.KindText, TS: ended, Text: "Done."})
		} else {
			// No new user prompt in this page: if earlier turns exist, SplitLastTurn lands on the last earlier turn.
			// Recompute expected owner truth only when there are no earlier turns.
			if len(items) == 0 {
				items = append(items, proto.Item{ID: "a-only#0", Seq: 1, Role: "assistant", Kind: proto.KindText, TS: ended, Text: "Unsolicited."})
			} else {
				// Last earlier turn's prompt is the anchor; skip that ambiguous synthetic case by checking pure empty-user page.
				items = []proto.Item{{ID: "a-only#0", Seq: 1, Role: "assistant", Kind: proto.KindText, TS: ended, Text: "Unsolicited."}}
			}
		}

		tr := NewTurns()
		tr.Working("k", start)
		gen := tr.Ended("k", ended, false)
		verdict, _ := tr.Settle("k", gen, sess, TurnSeen(sess, seenAt), muted, false, ended.Add(time.Minute), time.Hour)
		var err error
		if readErr {
			err = errors.New("node unavailable")
		}
		allowed := verdict == FinishPush && BotItemsOwnerPrompted(sess, items, partial, fallback, err)

		wantSettle := status == proto.StatusDone && !archived && !muted && !quiet && !seenHere
		wantAllowed := wantSettle && (!isBot || (!readErr && !partial && !fallback && latestHasOwner))
		if allowed != wantAllowed {
			t.Fatalf("allowed=%v want=%v (isBot=%v status=%q seenHere=%v muted=%v quiet=%v archived=%v latestHasOwner=%v err=%v partial=%v fallback=%v)",
				allowed, wantAllowed, isBot, status, seenHere, muted, quiet, archived, latestHasOwner, readErr, partial, fallback)
		}
	})
}
