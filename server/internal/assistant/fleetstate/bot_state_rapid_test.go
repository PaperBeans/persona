package fleetstate_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// Bot chat state invariants (#42034) over the real fleetstate functions (AgentState, ResultSeen, PendingUnseenResult,
// DecorateAwaits, AwaitsReply, AwaitingReplyRows, MayAsk):
//
//   - Whatever a bot's chat says (including closing questions and triage WaitUser) and however long it is left alone
//     without being opened, its state is needs_you iff a card or blocked prompt waits (PendingInteractions > 0 or
//     Status == StatusBlocked, or interrupted with needs_you); it is never unread without an explicit manual reminder,
//     never carries PendingUnseenResult, never sets Asks or AwaitsReply, and never enters AwaitingReplyRows or MayAsk.
//   - An explicit manual reminder set in the runtime (RuntimeMarkedUnread on a non-archived, non-quiet done turn with
//     no pending card) still surfaces as unread, while AwaitsReply stays false.
//   - Every non-bot chat's state, ResultSeen, PendingUnseenResult, AwaitsReply, DecorateAwaits, AwaitingReplyRows and
//     MayAsk stay identical to what they were before (including becoming unread on an unseen done turn and awaiting a
//     reply on a closing question).

func drawSessionStatus(t *rapid.T, label string) string {
	return rapid.SampledFrom([]string{
		proto.StatusDone,
		proto.StatusIdle,
		proto.StatusWorking,
		proto.StatusBlocked,
		proto.StatusOffline,
		proto.StatusUnknown,
		proto.StatusInterrupted,
	}).Draw(t, label)
}

func drawLastText(t *rapid.T, label string) string {
	return rapid.SampledFrom([]string{
		"",
		"Build is green.",
		"Should I merge the pull request today?",
		"Want me to push to beta now?",
		"要不要现在发布？",
		"Ready to deploy. Proceed?",
		"Cut off line…",
	}).Draw(t, label)
}

func drawWorkState(t *rapid.T, label string) *proto.WorkState {
	kind := rapid.IntRange(0, 4).Draw(t, label)
	switch kind {
	case 0:
		return nil
	case 1:
		return &proto.WorkState{Phase: proto.WorkDone, Line: "Finished."}
	case 2:
		return &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, Line: "Waiting on your choice"}
	case 3:
		return &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, Line: "Deferred choice", Deferred: true}
	default:
		return &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, Line: "Waiting on CI"}
	}
}

func TestRapidBotChatStateInvariants(t *testing.T) {
	base := time.Unix(1_800_000_000, 0).UTC()
	rapid.Check(t, func(t *rapid.T) {
		status := drawSessionStatus(t, "status")
		pending := rapid.IntRange(0, 3).Draw(t, "pending")
		archived := rapid.Bool().Draw(t, "archived")
		quietEnd := rapid.Bool().Draw(t, "quiet_end")
		home := rapid.Bool().Draw(t, "home")
		lastText := drawLastText(t, "last_text")
		asks := rapid.SampledFrom([]string{"", "Ship it today?", "Choose A or B?"}).Draw(t, "asks")
		asksRead := rapid.Bool().Draw(t, "asks_read")
		work := drawWorkState(t, "work")
		triage := rapid.Bool().Draw(t, "triage")
		priorState := rapid.SampledFrom([]string{"", proto.StateNeedsYou, proto.StateWorking, proto.StateOffline, proto.StateUnknown}).Draw(t, "prior_state")
		updated := base.Add(time.Duration(rapid.IntRange(0, 7*24*3600).Draw(t, "updated_offset_s")) * time.Second)
		var seenAt time.Time
		if rapid.Bool().Draw(t, "has_seen") {
			seenAt = base.Add(time.Duration(rapid.IntRange(-3600, 8*24*3600).Draw(t, "seen_offset_s")) * time.Second)
		}

		s := proto.Session{
			SessionID:           "bot-chat-1",
			SourceKind:          proto.SourceRuntime,
			Status:              status,
			State:               priorState,
			PendingInteractions: pending,
			Archived:            archived,
			UpdatedAt:           updated,
			SeenAt:              seenAt,
			LastText:            lastText,
			Asks:                asks,
			AsksRead:            asksRead,
			Work:                work,
		}
		if quietEnd {
			said := time.Time{}
			if rapid.Bool().Draw(t, "has_said") {
				said = updated.Add(-time.Hour)
			}
			s.SetQuietEnd(true, said)
		}
		// Keep a bot identity with at least id or name set (both, id-only, or name-only).
		botID := proto.BotID(rapid.SampledFrom([]string{"bot-1", ""}).Draw(t, "bot_id"))
		botName := rapid.SampledFrom([]string{"Helper", ""}).Draw(t, "bot_name")
		if botID == "" && botName == "" {
			botName = "Helper"
		}
		s.SetBot(&proto.BotRef{ID: botID, Name: botName, Home: home})

		// State without any manual runtime reminder.
		gotState := fleetstate.AgentState(s, seenAt)
		waitsOnCardOrDialog := pending > 0 || status == proto.StatusBlocked || (status == proto.StatusInterrupted && priorState == proto.StateNeedsYou)
		if (gotState == proto.StateNeedsYou) != waitsOnCardOrDialog {
			t.Fatalf("bot state=%q, want needs_you=%v (status=%q pending=%d prior=%q)", gotState, waitsOnCardOrDialog, status, pending, priorState)
		}
		if gotState == proto.StateUnread {
			t.Fatalf("bot chat became unread without manual reminder: status=%q seen=%v updated=%v", status, seenAt, updated)
		}
		if !fleetstate.ResultSeen(&s, seenAt) {
			t.Fatalf("bot ResultSeen returned false")
		}
		if fleetstate.PendingUnseenResult(&s, false, false) {
			t.Fatalf("bot PendingUnseenResult returned true")
		}

		// AwaitsReply and DecorateAwaits must never mark a bot chat as awaiting reply or leave prose asks behind.
		s.State = gotState
		if fleetstate.AwaitsReply(s) {
			t.Fatalf("bot AwaitsReply returned true before DecorateAwaits: %+v", s)
		}
		if fleetstate.MayAsk(&s, triage) {
			t.Fatalf("bot MayAsk returned true (triage=%v): %+v", triage, s)
		}
		askCalls := 0
		decorated := s
		fleetstate.DecorateAwaits(&decorated, fleetstate.AskTextFunc(func(_, text string) string {
			askCalls++
			return closeout.AskOf(text)
		}))
		if askCalls != 0 {
			t.Fatalf("DecorateAwaits invoked ask parser %d times on a bot chat", askCalls)
		}
		if decorated.Asks != "" || !decorated.AsksRead || decorated.AwaitsReply {
			t.Fatalf("bot DecorateAwaits left asks=%q asks_read=%v awaits=%v", decorated.Asks, decorated.AsksRead, decorated.AwaitsReply)
		}

		// Even if a stale row arrived with AwaitsReply=true, AwaitingReplyRows must drop it.
		stale := decorated
		stale.State = proto.StateIdle
		stale.AwaitsReply = true
		if rows := fleetstate.AwaitingReplyRows([]proto.Session{stale}); len(rows) != 0 {
			t.Fatalf("AwaitingReplyRows included bot chat: %+v", rows)
		}
	})
}

func TestRapidBotManualUnreadMarkStands(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := time.Unix(1_800_000_000, 0).UTC()
		var ended, seen time.Time
		quiet, reminded, card, archived := false, false, false, false
		story := ""

		stateOf := func() (proto.Session, string) {
			s := proto.Session{
				SessionID:  "bot-home",
				SourceKind: proto.SourceRuntime,
				Status:     proto.StatusDone,
				UpdatedAt:  ended,
				Archived:   archived,
				LastText:   "Should I deploy now?",
			}
			s.SetBot(&proto.BotRef{ID: "bot-1", Name: "Helper", Home: true})
			if ended.IsZero() {
				s.Status = proto.StatusIdle
			} else {
				s.Hierarchy.RuntimeReadTurn = "turn-" + ended.Format(time.RFC3339Nano)
				s.Hierarchy.RuntimeMarkedUnread = reminded
			}
			if card {
				s.PendingInteractions = 1
			}
			if quiet {
				s.SetQuietEnd(true, ended.Add(-time.Minute))
			}
			st := fleetstate.AgentState(s, seen)
			s.State = st
			fleetstate.DecorateAwaits(&s, fleetstate.AskTextFunc(func(_, text string) string { return closeout.AskOf(text) }))
			return s, st
		}

		for range rapid.IntRange(1, 14).Draw(t, "steps") {
			clock = clock.Add(time.Duration(rapid.IntRange(10, 86400).Draw(t, "dt_s")) * time.Second)
			ev := rapid.SampledFrom([]string{"reply", "quiet", "read_here", "remind_in_orca", "clear_in_orca", "card_on", "card_off", "archive", "unarchive"}).Draw(t, "event")
			story += fmt.Sprintf("%s %s\n", clock.Format(time.TimeOnly), ev)
			switch ev {
			case "reply":
				ended, quiet, reminded = clock, false, false
			case "quiet":
				ended, quiet, reminded = clock, true, false
			case "read_here":
				seen = clock
				if rapid.Bool().Draw(t, "orca_acked") {
					reminded = false
				}
			case "remind_in_orca":
				if !ended.IsZero() {
					reminded = true
				}
			case "clear_in_orca":
				reminded = false
			case "card_on":
				card = true
			case "card_off":
				card = false
			case "archive":
				archived = true
			case "unarchive":
				archived = false
			}

			s, got := stateOf()
			var want string
			switch {
			case card:
				want = proto.StateNeedsYou
			case ended.IsZero():
				want = proto.StateIdle
			case !archived && !quiet && reminded:
				want = proto.StateUnread
			default:
				want = proto.StateIdle
			}
			if got != want {
				t.Fatalf("got %q, want %q after:\n%s", got, want, story)
			}
			if s.AwaitsReply || s.Asks != "" {
				t.Fatalf("bot chat awaited reply (%v, %q) after:\n%s", s.AwaitsReply, s.Asks, story)
			}
		}
	})
}

func TestRapidNonBotChatBehaviorUnchanged(t *testing.T) {
	base := time.Unix(1_800_000_000, 0).UTC()
	rapid.Check(t, func(t *rapid.T) {
		status := rapid.SampledFrom([]string{proto.StatusDone, proto.StatusIdle, proto.StatusWorking, proto.StatusBlocked, proto.StatusOffline}).Draw(t, "status")
		pending := rapid.IntRange(0, 2).Draw(t, "pending")
		archived := rapid.Bool().Draw(t, "archived")
		updated := base.Add(time.Duration(rapid.IntRange(100, 10000).Draw(t, "updated")) * time.Second)
		seen := rapid.Bool().Draw(t, "seen")
		var seenAt time.Time
		if seen {
			seenAt = updated.Add(time.Minute)
		}
		text := drawLastText(t, "last_text")

		s := proto.Session{
			SessionID:           "agent-1",
			Status:              status,
			PendingInteractions: pending,
			Archived:            archived,
			UpdatedAt:           updated,
			SeenAt:              seenAt,
			LastText:            text,
		}
		// Empty BotRef must behave identically to nil BotRef.
		if rapid.Bool().Draw(t, "empty_bot_ref") {
			s.Hierarchy = &proto.SessionHierarchy{Bot: &proto.BotRef{}}
		}
		got := fleetstate.AgentState(s, seenAt)
		switch {
		case pending > 0 || status == proto.StatusBlocked:
			if got != proto.StateNeedsYou {
				t.Fatalf("non-bot needs_you: got %q", got)
			}
		case status == proto.StatusWorking:
			if got != proto.StateWorking {
				t.Fatalf("non-bot working: got %q", got)
			}
		case status == proto.StatusDone:
			want := proto.StateUnread
			if archived || seen {
				want = proto.StateIdle
			}
			if got != want {
				t.Fatalf("non-bot done: got %q, want %q (archived=%v seen=%v)", got, want, archived, seen)
			}
		case status == proto.StatusIdle:
			if got != proto.StateIdle {
				t.Fatalf("non-bot idle: got %q", got)
			}
		case status == proto.StatusOffline:
			if got != proto.StateOffline {
				t.Fatalf("non-bot offline: got %q", got)
			}
		}

		// A stopped non-bot session ending in a plain question must still await a reply.
		s.State = got
		fleetstate.DecorateAwaits(&s, fleetstate.AskTextFunc(func(_, txt string) string { return closeout.AskOf(txt) }))
		if (got == proto.StateIdle || got == proto.StateUnread) && pending == 0 && text == "Should I merge the pull request today?" {
			if !s.AwaitsReply || s.Asks == "" {
				t.Fatalf("non-bot question lost AwaitsReply: asks=%q awaits=%v", s.Asks, s.AwaitsReply)
			}
			if got == proto.StateIdle {
				if rows := fleetstate.AwaitingReplyRows([]proto.Session{s}); len(rows) != 1 {
					t.Fatalf("non-bot awaiting row missing: %+v", rows)
				}
			}
		}
	})
}
