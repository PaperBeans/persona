package donealert

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	"github.com/nwverse/persona/server/internal/assistant/turnread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const botPromptReadTimeout = 5 * time.Second

type botPromptReadParams struct {
	SessionID  string `json:"session_id"`
	Turns      int    `json:"turns"`
	LazyImages bool   `json:"lazy_images"`
}

type botPromptReadPage struct {
	Items    []proto.Item `json:"items"`
	Partial  bool         `json:"partial"`
	Fallback bool         `json:"fallback"`
}

// TurnSeen reports whether the owner has already seen sess's finished turn for push settlement.
// Ordinary sessions follow AgentState == StateIdle (which honors quiet ends and runtime unread reminders).
// Bot chats stay StateIdle in the Agents list by default (#42034), so push settlement checks actual receipts
// (Archived, StatusIdle from the runtime, or SeenFinishedTurn in Persona) so an unseen answer to the owner's
// own message is still eligible for a push.
func TurnSeen(sess proto.Session, seenAt time.Time) bool {
	if sess.Archived {
		return true
	}
	if sess.IsBot() {
		return sess.Status == proto.StatusIdle || (sess.Status == proto.StatusDone && fleetstate.SeenFinishedTurn(sess.UpdatedAt, seenAt))
	}
	return fleetstate.AgentState(sess, seenAt) == proto.StateIdle
}

// BotTurnOwnerPrompted reports whether a finished turn is allowed to push by bot-prompt provenance (#42034):
// non-bot sessions always pass without reading items; a bot session passes only when the node returns its latest
// turn cleanly and turnread.OwnerPrompted confirms the owner's own message began that turn.
func BotTurnOwnerPrompted(sess proto.Session, machine string, call func(ctx context.Context, machine, method string, params, out any) error) bool {
	if !sess.IsBot() {
		return true
	}
	if call == nil || machine == "" || sess.SessionID == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), botPromptReadTimeout)
	defer cancel()
	var page botPromptReadPage
	err := call(ctx, machine, assistantwire.DeviceSessionItems, botPromptReadParams{
		SessionID:  sess.SessionID,
		Turns:      1,
		LazyImages: true,
	}, &page)
	return BotItemsOwnerPrompted(sess, page.Items, page.Partial, page.Fallback, err)
}

// BotItemsOwnerPrompted evaluates the bot push gate on an already-fetched turn page.
// For a bot session, any read error, partial/fallback page, missing user prompt, or non-owner provenance fails closed.
func BotItemsOwnerPrompted(sess proto.Session, items []proto.Item, partial, fallback bool, err error) bool {
	if !sess.IsBot() {
		return true
	}
	if err != nil || partial || fallback {
		return false
	}
	owner, seen := turnread.OwnerPrompted(items, time.Time{})
	return owner && seen
}
