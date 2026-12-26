package fleetstate_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/proto"
)

type botSessionFixtureFile struct {
	Version int                     `json:"version"`
	Cases   []botSessionFixtureCase `json:"cases"`
}

type botSessionFixtureCase struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      []string `json:"source"`
	Derived     bool     `json:"derived"`
	Input       struct {
		Row    json.RawMessage `json:"row"`
		SeenAt string          `json:"seen_at"`
	} `json:"input"`
	Expected struct {
		State        string        `json:"state"`
		AwaitsReply  bool          `json:"awaits_reply"`
		UnseenResult bool          `json:"unseen_result"`
		Asks         string        `json:"asks"`
		Bot          *proto.BotRef `json:"bot"`
	} `json:"expected"`
}

// TestBotSessionsFixtures replays spec/fixtures/bot-sessions/cases.json through the real fleetstate functions and the
// real proto.Session wire encoder, asserting that bot Home Chats, other bot chats, and identical non-bot rows match
// every documented expectation.
func TestBotSessionsFixtures(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "spec", "fixtures", "bot-sessions", "cases.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc botSessionFixtureFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if doc.Version != 1 || len(doc.Cases) == 0 {
		t.Fatalf("unexpected fixture header: version=%d cases=%d", doc.Version, len(doc.Cases))
	}

	validName := regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$`)
	seenNames := map[string]bool{}
	seenStates := map[string]bool{}
	var hasHome, hasSide, hasPlain, hasAwaits, hasUnseenResult bool

	for _, tc := range doc.Cases {
		if !validName.MatchString(tc.Name) || seenNames[tc.Name] || tc.Description == "" || len(tc.Source) == 0 || !tc.Derived {
			t.Fatalf("invalid fixture metadata for %q", tc.Name)
		}
		seenNames[tc.Name] = true
		seenStates[tc.Expected.State] = true
		switch {
		case tc.Expected.Bot == nil:
			hasPlain = true
		case tc.Expected.Bot.Home:
			hasHome = true
		default:
			hasSide = true
		}
		if tc.Expected.AwaitsReply {
			hasAwaits = true
		}
		if tc.Expected.UnseenResult {
			hasUnseenResult = true
		}

		t.Run(tc.Name, func(t *testing.T) {
			var sess proto.Session
			if err := json.Unmarshal(tc.Input.Row, &sess); err != nil {
				t.Fatalf("unmarshal input.row: %v", err)
			}
			var seenAt time.Time
			if tc.Input.SeenAt != "" {
				var err error
				seenAt, err = time.Parse(time.RFC3339Nano, tc.Input.SeenAt)
				if err != nil {
					t.Fatalf("parse input.seen_at %q: %v", tc.Input.SeenAt, err)
				}
			}
			sess.SeenAt = seenAt

			sess.State = fleetstate.AgentState(sess, seenAt)
			sess.UnseenResult = fleetstate.PendingUnseenResult(&sess, false, false)
			fleetstate.DecorateAwaits(&sess, fleetstate.AskTextFunc(func(_, text string) string {
				return closeout.AskOf(text)
			}))

			if sess.State != tc.Expected.State {
				t.Errorf("state = %q, want %q", sess.State, tc.Expected.State)
			}
			if sess.AwaitsReply != tc.Expected.AwaitsReply {
				t.Errorf("awaits_reply = %v, want %v", sess.AwaitsReply, tc.Expected.AwaitsReply)
			}
			if got := fleetstate.AwaitsReply(sess); got != tc.Expected.AwaitsReply {
				t.Errorf("AwaitsReply(sess) = %v, want %v", got, tc.Expected.AwaitsReply)
			}
			if sess.UnseenResult != tc.Expected.UnseenResult {
				t.Errorf("unseen_result = %v, want %v", sess.UnseenResult, tc.Expected.UnseenResult)
			}
			if sess.Asks != tc.Expected.Asks {
				t.Errorf("asks = %q, want %q", sess.Asks, tc.Expected.Asks)
			}
			if !sess.Bot().Equal(tc.Expected.Bot) {
				t.Errorf("bot = %+v, want %+v", sess.Bot(), tc.Expected.Bot)
			}

			if tc.Expected.Bot != nil {
				if !fleetstate.ResultSeen(&sess, seenAt) {
					t.Errorf("bot ResultSeen returned false")
				}
				if fleetstate.MayAsk(&sess, false) || fleetstate.MayAsk(&sess, true) {
					t.Errorf("bot MayAsk returned true")
				}
				if rows := fleetstate.AwaitingReplyRows([]proto.Session{sess}); len(rows) != 0 {
					t.Errorf("bot entered AwaitingReplyRows: %+v", rows)
				}
			} else {
				wantAwaitingRow := tc.Expected.AwaitsReply && tc.Expected.State == proto.StateIdle
				rows := fleetstate.AwaitingReplyRows([]proto.Session{sess})
				if (len(rows) == 1) != wantAwaitingRow {
					t.Errorf("plain AwaitingReplyRows len = %d, want present=%v", len(rows), wantAwaitingRow)
				}
			}

			// Verify wire encoding through proto.Session.MarshalJSON (appendSession).
			wireBytes, err := json.Marshal(&sess)
			if err != nil {
				t.Fatalf("json.Marshal(sess): %v", err)
			}
			var wire map[string]any
			if err := json.Unmarshal(wireBytes, &wire); err != nil {
				t.Fatalf("unmarshal wire: %v", err)
			}
			if wire["state"] != tc.Expected.State {
				t.Errorf("wire state = %#v, want %q", wire["state"], tc.Expected.State)
			}
			if got, ok := wire["awaits_reply"]; ok != tc.Expected.AwaitsReply || (ok && got != true) {
				t.Errorf("wire awaits_reply = (%#v, %v), want %v", got, ok, tc.Expected.AwaitsReply)
			}
			if got, ok := wire["unseen_result"]; ok != tc.Expected.UnseenResult || (ok && got != true) {
				t.Errorf("wire unseen_result = (%#v, %v), want %v", got, ok, tc.Expected.UnseenResult)
			}
			if got, ok := wire["asks"]; ok != (tc.Expected.Asks != "") || (ok && got != tc.Expected.Asks) {
				t.Errorf("wire asks = (%#v, %v), want %q", got, ok, tc.Expected.Asks)
			}
			rawBot, hasBotKey := wire["bot"]
			if tc.Expected.Bot == nil {
				if hasBotKey {
					t.Errorf("wire unexpectedly emitted bot = %#v", rawBot)
				}
			} else {
				botObj, ok := rawBot.(map[string]any)
				if !ok || len(botObj) != 3 ||
					botObj["id"] != string(tc.Expected.Bot.ID) ||
					botObj["name"] != tc.Expected.Bot.Name ||
					botObj["home"] != tc.Expected.Bot.Home {
					t.Errorf("wire bot = %#v, want %+v", rawBot, tc.Expected.Bot)
				}
			}

			var roundTrip proto.Session
			if err := json.Unmarshal(wireBytes, &roundTrip); err != nil {
				t.Fatalf("round-trip unmarshal: %v", err)
			}
			if roundTrip.State != tc.Expected.State ||
				roundTrip.AwaitsReply != tc.Expected.AwaitsReply ||
				roundTrip.UnseenResult != tc.Expected.UnseenResult ||
				roundTrip.Asks != tc.Expected.Asks ||
				!roundTrip.Bot().Equal(tc.Expected.Bot) {
				t.Errorf("round-trip mismatch: state=%q awaits=%v unseen=%v asks=%q bot=%+v",
					roundTrip.State, roundTrip.AwaitsReply, roundTrip.UnseenResult, roundTrip.Asks, roundTrip.Bot())
			}
		})
	}

	if !hasHome || !hasSide || !hasPlain || !hasAwaits || !hasUnseenResult {
		t.Fatalf("fixture coverage incomplete: home=%v side=%v plain=%v awaits=%v unseen_result=%v",
			hasHome, hasSide, hasPlain, hasAwaits, hasUnseenResult)
	}
	for _, wantState := range []string{proto.StateIdle, proto.StateUnread, proto.StateNeedsYou, proto.StateWorking, proto.StateOffline} {
		if !seenStates[wantState] {
			t.Errorf("fixture missing expected state %q", wantState)
		}
	}
}
