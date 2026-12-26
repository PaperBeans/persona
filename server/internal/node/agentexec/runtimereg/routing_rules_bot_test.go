package runtimereg

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestLastTextBotNormalizesMarkAndSuppressesAsks(t *testing.T) {
	long := make([]byte, maxLastText+40)
	for i := range long {
		long[i] = 'a'
	}
	longText := string(long) + " Should I deploy?"

	bot := proto.Session{SessionID: "b1", LastText: longText, Asks: "Deploy?"}
	bot.Hierarchy = &proto.SessionHierarchy{Bot: &proto.BotRef{ID: " bot-1 ", Name: " Helper ", Home: true}}
	askCalls := 0
	LastText(&bot, func(s string) string { return s[:10] + "…" }, func(string) string {
		askCalls++
		return "Should I deploy?"
	})
	if askCalls != 0 || bot.Asks != "" || !bot.AsksRead {
		t.Fatalf("bot row should not infer asks: calls=%d asks=%q read=%v", askCalls, bot.Asks, bot.AsksRead)
	}
	if b := bot.Bot(); b == nil || *b != (proto.BotRef{ID: "bot-1", Name: "Helper", Home: true}) {
		t.Fatalf("bot mark not sanitized: %+v", b)
	}

	// Empty bot ref clears Hierarchy and keeps ordinary ask parsing.
	plain := proto.Session{SessionID: "p1", LastText: longText}
	plain.Hierarchy = &proto.SessionHierarchy{Bot: &proto.BotRef{ID: " ", Name: " ", Home: true}}
	LastText(&plain, func(s string) string { return s[:10] + "…" }, func(string) string {
		askCalls++
		return "Should I deploy?"
	})
	if plain.IsBot() || plain.Hierarchy != nil {
		t.Fatalf("empty bot ref should be cleared: %+v", plain.Hierarchy)
	}
	if askCalls != 1 || plain.Asks != "Should I deploy?" || !plain.AsksRead {
		t.Fatalf("ordinary row lost ask inference: calls=%d asks=%q read=%v", askCalls, plain.Asks, plain.AsksRead)
	}
}
