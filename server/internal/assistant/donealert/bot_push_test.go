package donealert

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTurnSeenBotVsOrdinary(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	bot := proto.Session{SessionID: "b1", SourceKind: proto.SourceRuntime, Status: proto.StatusDone, UpdatedAt: at}
	bot.SetBot(&proto.BotRef{ID: "bot-1", Name: "Helper", Home: true})

	if TurnSeen(bot, time.Time{}) {
		t.Fatal("unseen bot turn must not count as seen for push settlement")
	}
	if TurnSeen(bot, at.Add(-time.Minute)) {
		t.Fatal("earlier seen time must not mark newer bot turn seen")
	}
	if !TurnSeen(bot, at.Add(time.Second)) {
		t.Fatal("seen time covering UpdatedAt must mark bot turn seen")
	}
	botIdle := bot
	botIdle.Status = proto.StatusIdle
	if !TurnSeen(botIdle, time.Time{}) {
		t.Fatal("StatusIdle (seen in runtime) must mark bot turn seen")
	}
	botArchived := bot
	botArchived.Archived = true
	if !TurnSeen(botArchived, time.Time{}) {
		t.Fatal("archived bot turn must count as seen")
	}

	// Ordinary session keeps AgentState == StateIdle semantics, including manual runtime unread reminder.
	plain := proto.Session{
		SessionID:  "p1",
		SourceKind: proto.SourceRuntime,
		Status:     proto.StatusDone,
		UpdatedAt:  at,
		Hierarchy:  &proto.SessionHierarchy{RuntimeReadTurn: "turn-1", RuntimeMarkedUnread: true},
	}
	if TurnSeen(plain, at.Add(time.Minute)) {
		t.Fatal("ordinary session with RuntimeMarkedUnread must stay unseen")
	}
	plain.Hierarchy = nil
	if !TurnSeen(plain, at.Add(time.Minute)) {
		t.Fatal("seen ordinary session must count as seen")
	}
}

func TestBotTurnOwnerPrompted(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	bot := proto.Session{SessionID: "bot-home", Status: proto.StatusDone, UpdatedAt: at}
	bot.SetBot(&proto.BotRef{ID: "bot-1", Name: "Helper", Home: true})
	plain := proto.Session{SessionID: "plain-1", Status: proto.StatusDone, UpdatedAt: at}

	calls := 0
	if !BotTurnOwnerPrompted(plain, "mac", func(context.Context, string, string, any, any) error {
		calls++
		return errors.New("must not be called")
	}) || calls != 0 {
		t.Fatalf("non-bot session must pass without calling node (calls=%d)", calls)
	}

	if BotTurnOwnerPrompted(bot, "mac", nil) {
		t.Fatal("nil call must fail closed for bot session")
	}

	reply := proto.Item{ID: "r1#0", Seq: 10, Role: "assistant", Kind: proto.KindText, TS: at, Text: "All done."}
	ownerLine := proto.Item{ID: "u1#0", Seq: 9, Role: "user", Kind: proto.KindText, TS: at.Add(-time.Minute), Text: "Check the release status."}
	scheduledLine := proto.Item{
		ID: "u2#0", Seq: 9, Role: "user", Kind: proto.KindText, TS: at.Add(-time.Minute),
		Text: "Run hourly check.", Source: &proto.MessageSource{Kind: proto.SourceScheduledTask, Title: "Hourly check"},
	}
	mailLine := proto.Item{
		ID: "u3#0", Seq: 9, Role: "user", Kind: proto.KindText, TS: at.Add(-time.Minute),
		From: "Reviewer", Text: "Please inspect PR #9.",
	}
	noticeLine := proto.Item{
		ID: "u4#0", Seq: 9, Role: "user", Kind: proto.KindText, TS: at.Add(-time.Minute),
		Text: "Item updated.", Source: &proto.MessageSource{Kind: proto.SourceNotice, Title: "Orca"},
	}
	relayLine := proto.Item{
		ID: "u5#0", Seq: 9, Role: "user", Kind: proto.KindText, TS: at.Add(-time.Minute),
		Text: prompts.RenderRelay(prompts.Relay{FromID: "conv-1", FromTitle: "Lead", Tool: "conversation_send", Hop: 1, MaxHops: 3, Text: "check this"}),
	}
	ownerSteer := proto.Item{
		ID: "u6#0", Seq: 10, Role: "user", Kind: proto.KindText, TS: at.Add(-30 * time.Second),
		Queued: true, Text: "Also check staging.",
	}

	for _, tc := range []struct {
		name              string
		items             []proto.Item
		partial, fallback bool
		err               error
		want              bool
	}{
		{"owner prompt", []proto.Item{ownerLine, reply}, false, false, nil, true},
		{"scheduled run", []proto.Item{scheduledLine, reply}, false, false, nil, false},
		{"agent mail", []proto.Item{mailLine, reply}, false, false, nil, false},
		{"orca notice", []proto.Item{noticeLine, reply}, false, false, nil, false},
		{"persona relay", []proto.Item{relayLine, reply}, false, false, nil, false},
		{"owner earlier then scheduled latest", []proto.Item{ownerLine, reply, scheduledLine, reply}, false, false, nil, false},
		{"scheduled earlier then owner latest", []proto.Item{scheduledLine, reply, ownerLine, reply}, false, false, nil, true},
		{"scheduled with mid-turn owner steer", []proto.Item{scheduledLine, ownerSteer, reply}, false, false, nil, true},
		{"assistant only no user prompt", []proto.Item{reply}, false, false, nil, false},
		{"empty page", nil, false, false, nil, false},
		{"partial page fails closed", []proto.Item{ownerLine, reply}, true, false, nil, false},
		{"fallback page fails closed", []proto.Item{ownerLine, reply}, false, true, nil, false},
		{"rpc error fails closed", []proto.Item{ownerLine, reply}, false, false, errors.New("offline"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod string
			var gotParams botPromptReadParams
			got := BotTurnOwnerPrompted(bot, "mac", func(_ context.Context, machine, method string, params, out any) error {
				if machine != "mac" {
					t.Errorf("machine = %q, want mac", machine)
				}
				gotMethod = method
				gotParams = params.(botPromptReadParams)
				if tc.err != nil {
					return tc.err
				}
				p := out.(*botPromptReadPage)
				p.Items, p.Partial, p.Fallback = tc.items, tc.partial, tc.fallback
				return nil
			})
			if gotMethod != assistantwire.DeviceSessionItems || gotParams.SessionID != bot.SessionID || gotParams.Turns != 1 || !gotParams.LazyImages {
				t.Fatalf("unexpected RPC call: method=%q params=%+v", gotMethod, gotParams)
			}
			if got != tc.want {
				t.Fatalf("BotTurnOwnerPrompted = %v, want %v", got, tc.want)
			}
		})
	}
}
