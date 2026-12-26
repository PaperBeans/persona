package channelpace_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/actionbatchhost"
	"github.com/nwverse/persona/server/internal/assistant/cardanswer"
	"github.com/nwverse/persona/server/internal/assistant/channelpace"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

// channel.ReplyRefused says no to exactly the cards whose plain yes the core's own checks turn down when it comes from
// a channel: with no device vouched for (a nil HandoffApprover) and not as the app's owner answer.
func TestReplyRuleIsTheCores(t *testing.T) {
	raw, err := os.ReadFile("../../channel/testdata/reply_rule.json")
	var cases map[string]proto.Interaction
	if err != nil || json.Unmarshal(raw, &cases) != nil || len(cases) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	ctx, allow := t.Context(), true
	yes := proto.Resolution{Allow: &allow}
	var device *assistantwire.HandoffApprover
	for name, ix := range cases {
		refused := ix.TerminalOnly && !cardanswer.HandsBack(ix, yes) ||
			cardanswer.ValidateSenderSelection(ix, yes) != nil ||
			outboundvoice.ValidateVoiceGateResolution(ix, yes, "") != nil ||
			!actionbatchhost.Permitted(ctx, ix, yes) ||
			ix.ToolName == proto.SecretHandoffTool && !device.AllowsHandoff() ||
			proto.SecretRunEnvInteraction(ix) && !device.AllowsSecretRunEnv() ||
			ix.ToolName == "collab_send" && !devicewire.IsOwnerAnswer(ctx)
		if refused != channel.ReplyRefused(ix) || refused != strings.HasPrefix(name, "refused: ") {
			t.Errorf("%s: the core refuses %v, ReplyRefused %v", name, refused, channel.ReplyRefused(ix))
		}
	}
}

// A reply meant for a card the core refuses from a channel reaches no earlier question: it is told where the card is
// answered. Other words are for the conversation, and the earlier question takes its answer once the card is over.
func TestReplyToARefusedCardReachesNoEarlierQuestion(t *testing.T) {
	const app = "This one needs the app."
	dialog := &screen.Dialog{Question: "Pick a colour", Options: []screen.Option{{Key: "k1", Label: "red"}, {Key: "k2", Label: "blue"}}}
	command := proto.Interaction{ID: "command", Kind: proto.IxPermission, ToolName: "Bash", Summary: "make deploy"}
	choice := proto.Interaction{ID: "choice", Kind: proto.IxScreen, Dialog: dialog}
	handoff := proto.Interaction{ID: "refused", Kind: proto.IxPermission, ToolName: proto.SecretHandoffTool, Summary: "Hand over a secret"}
	for name, c := range map[string]struct {
		earlier, refused   proto.Interaction
		reply, told, after string
	}{
		"allow":  {command, handoff, "allow", app, "command allow"},
		"deny":   {command, handoff, "deny", app, "command deny"},
		"number": {choice, proto.Interaction{ID: "refused", Kind: proto.IxScreen, TerminalOnly: true, Dialog: dialog}, "2", "Review the hooks in the original Codex terminal.", "choice k2"},
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Unix(1000, 0)
			chat := &askChat{now: start, pending: map[string]time.Time{}}
			for i, ix := range []proto.Interaction{c.earlier, c.refused} {
				ix.CreatedAt = start.Add(time.Duration(i) * time.Minute)
				chat.now = ix.CreatedAt
				chat.pending[ix.ID] = ix.CreatedAt
				channelpace.AskInChannel(t.Context(), chat, "examplechat", ix)
			}
			say := func(text string) (taken bool, told string) {
				taken, err := channelpace.AnswerAsk(t.Context(), chat, channelpace.NewBinding("examplechat", "", 0, 0, 0), channel.Message{Text: text}, text, "act",
					func(s string) { told = s }, nil)
				if err != nil {
					t.Fatal(err)
				}
				return taken, told
			}
			if taken, told := say(c.reply); !taken || told != c.told || len(chat.answered) != 0 {
				t.Fatalf("%q: taken %v, told %q, answered %v; want %q and nothing answered", c.reply, taken, told, chat.answered, c.told)
			}
			delete(chat.pending, c.refused.ID)
			chat.asks = slices.DeleteFunc(chat.asks, func(a *channel.Ask) bool { return a.ID == c.refused.ID })
			if taken, _ := say(c.reply); !taken || !slices.Equal(chat.answered, []string{c.after}) {
				t.Fatalf("once the card is over: taken %v, answered %v, want %q", taken, chat.answered, c.after)
			}
		})
	}
	alone := &askChat{now: time.Unix(1000, 0), pending: map[string]time.Time{"refused": time.Unix(1000, 0)}}
	handoff.CreatedAt = alone.now
	channelpace.AskInChannel(t.Context(), alone, "examplechat", handoff)
	for text, want := range map[string]bool{"how is the build?": false, "allow": true} {
		if taken, _ := channelpace.AnswerAsk(t.Context(), alone, channelpace.NewBinding("examplechat", "", 0, 0, 0), channel.Message{Text: text}, text, "act", func(string) {}, nil); taken != want {
			t.Errorf("with only the refused card waiting, %q was taken: %v, want %v", text, taken, want)
		}
	}
}
