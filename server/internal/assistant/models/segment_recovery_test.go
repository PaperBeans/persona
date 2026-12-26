package models

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// segmentHost has one switched conversation, "chat". The hub answers for it alone, never for the private session its
// active segment runs in.
type segmentHost struct {
	resetHost
	conv *db.LogicalConversation
	ran  string // the launcher the conversation last ran on
}

func (h segmentHost) LogicalIndex() ([]db.LogicalConversation, map[[2]string]*db.LogicalConversation, error) {
	if h.conv == nil {
		return nil, nil, nil
	}
	return []db.LogicalConversation{*h.conv}, nil, nil
}

func (segmentHost) LogicalRefusal(_ context.Context, code string) error { return errors.New(code) }

func (h segmentHost) Session(_ context.Context, _, sid string) (proto.Session, bool) {
	return proto.Session{SessionID: sid, Assistant: true, Launcher: h.ran}, sid == "chat"
}

// unreadStore fails every read of the managed launchers while unread is set.
type unreadStore struct {
	*platformtest.MemStore
	unread bool
}

func (s unreadStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if s.unread && key == LaunchersManagedKey {
		return false, errors.New("the managed launchers can't be read")
	}
	return s.MemStore.Setting(ctx, key, out)
}

// segmentLaunchers are the computer's launchers in these tests, by name: the agent each runs and its source.
var segmentLaunchers = map[string]proto.Launcher{
	"own":     {Name: "own", Agent: "claude", Source: "zshrc"},
	"same":    {Name: "same", Agent: "claude", Source: "zshrc"},
	"same2":   {Name: "same2", Agent: "claude", Source: "zshrc"},
	"other":   {Name: "other", Agent: "codex", Source: "zshrc"},
	"adapter": {Name: "adapter", Agent: "claude", Source: "adapter", Assistant: true, SupervisionPolicy: true}, // another process's transcript
}

// segmentCase is one send of the switched conversation, whose segment runs "own".
type segmentCase struct {
	listed      []string // what the computer lists
	hidden      []string
	managed     []string // Persona-managed launchers besides
	members     []string // of the composite launcher "combo"
	substitutes []string // the owner's recovery for own
	def, backup string   // the purpose's default and that one's backup
	defModel    string   // the default's model
	follows     bool     // the conversation follows the default
	model       string   // the segment's pinned model
	asked       string   // the model this message names
	ran         string
	unread      bool   // the managed launchers can't be read
	pinned      bool   // it is a direction lead with a pin
	failing     bool   // own fails its health check
	unfit       bool   // own is there, and can't run the assistant
	moving      string // the phase of a switch under way
}

func (tc segmentCase) component(t *testing.T) *Component {
	t.Helper()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}}
	for _, n := range tc.listed {
		l := segmentLaunchers[n]
		if tc.unfit && n == "own" {
			l = proto.Launcher{Name: "own", Agent: "claude", Source: "adapter"} // a runtime without the capability
		}
		f.launcherList = append(f.launcherList, l)
	}
	f.agentModels = map[string][]proto.AgentModel{"same": {{ID: "m-kept"}}, "same2": {{ID: "m-kept"}}}
	if tc.substitutes != nil {
		f.hello.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"own": tc.substitutes}}}
	}
	managed := []StoredLauncher{}
	for _, n := range tc.managed {
		managed = append(managed, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: n, Agent: "claude", BaseURL: "https://" + n + ".example", APIKey: "example-key"}})
	}
	if tc.members != nil {
		combo := proto.ManagedLauncher{Name: "combo", Kind: proto.KindFallback}
		for _, n := range tc.members {
			combo.Fallbacks = append(combo.Fallbacks, proto.FallbackTarget{Provider: "launcher." + n})
		}
		managed = append(managed, StoredLauncher{ManagedLauncher: combo})
	}
	record := ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher." + tc.def, Model: tc.defModel}}
	if tc.backup != "" {
		record.Fallbacks = &[]assistantwire.PurposeFallbackBinding{{Provider: "launcher." + tc.backup}}
	}
	st := &platformtest.MemStore{} // written before the component reads any of it
	stored := map[string]any{LaunchersManagedKey: managed, LaunchersHiddenKey: tc.hidden, ModelRecordKey("assistant"): record}
	if tc.pinned {
		stored[DirectionPinsKey] = map[string]assistantwire.ModelDirectionPin{"chat": {DirectionID: "chat", Provider: "launcher.other"}}
	}
	for key, v := range stored {
		if err := st.PutSetting(t.Context(), key, v); err != nil {
			t.Fatal(err)
		}
	}
	c := newServiceOn(t, f, unreadStore{st, tc.unread})
	conv := switchedLogicalConversation("server", "chat", "own", "claude", "claude", "shell:own", tc.model, "")
	if tc.moving != "" {
		conv.Switch = &db.ConversationSwitch{OperationID: "change", Phase: tc.moving}
	}
	c.host = segmentHost{resetHost: resetHost{profileHost{f}}, conv: conv, ran: tc.ran}
	c.directions = dirLeadHost{leads: map[string]bool{"chat": true}}
	if tc.failing {
		c.RecordHealth(t.Context(), "server", "own", HealthResult{Ok: false, Agent: "claude", Err: "upstream 503", Kind: ErrKindOther})
	}
	return c
}

func segmentEngine(name string) (string, error) {
	if name == "other" {
		return "codex", nil
	}
	return "claude", nil // adapter runs it too: only its source tells it apart
}

// send is the launcher the message goes to and its params, or why it is not sent.
func (tc segmentCase) send(ctx context.Context, c *Component) (string, map[string]any, error) {
	p := map[string]any{"text": "continue"}
	if tc.asked != "" {
		p["model"] = tc.asked
	}
	launcher, _, err := c.ApplyLogicalSegmentDefault(ctx, "assistant", "server", "chat", "server",
		"own", "claude", "claude", "shell:own", tc.model, "high", "plan", "", tc.asked, false, tc.follows, p, segmentEngine)
	return launcher, p, err
}

func fastSegmentWaits(t *testing.T) {
	t.Helper()
	shortenM7(t, &launcherRecoverySecond, time.Millisecond)
	shortenM7(t, &launcherRecoveryPoll, time.Millisecond)
}

// A switched conversation whose launcher the computer doesn't list takes the owner's substitutes in their order, or is
// refused. It never takes the default: another account that nobody chose for it (#41867).
func TestSwitchedConversationWithoutItsLauncher(t *testing.T) {
	fastSegmentWaits(t)
	for name, tc := range map[string]struct {
		segmentCase
		want    string // the launcher it runs on
		model   any    // and its model
		note    string // what the note names, "" for none
		refusal string
	}{
		"listed":                             {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "same", model: "m", substitutes: []string{"same"}}, want: "own"},
		"hidden":                             {segmentCase: segmentCase{listed: []string{"own", "same"}, hidden: []string{"own"}, def: "same", model: "m", substitutes: []string{"same"}}, want: "own"},
		"the first substitute":               {segmentCase: segmentCase{listed: []string{"same", "same2"}, def: "same", model: "m-kept", substitutes: []string{"same2", "same"}}, want: "same2", model: "m-kept", note: "same2"},
		"a substitute without its model":     {segmentCase: segmentCase{listed: []string{"same"}, def: "same", model: "m-gone", substitutes: []string{"same"}}, want: "same", note: "m-gone"},
		"a substitute has the asked model":   {segmentCase: segmentCase{listed: []string{"same"}, def: "same", model: "m-gone", asked: "m-kept", substitutes: []string{"same"}}, want: "same", model: "m-kept", note: "same"},
		"the default is another agent":       {segmentCase: segmentCase{listed: []string{"other", "same"}, def: "other", model: "m-kept", substitutes: []string{"same"}}, want: "same", model: "m-kept", note: "same"},
		"substitutes that can't go on":       {segmentCase: segmentCase{listed: []string{"other", "adapter", "same"}, def: "same", model: "m-kept", substitutes: []string{"own", "missing", "other", "adapter", "same"}}, want: "same", model: "m-kept", note: "same"},
		"only substitutes that can't go on":  {segmentCase: segmentCase{listed: []string{"other", "adapter", "same"}, def: "same", model: "m", substitutes: []string{"other", "adapter"}}, refusal: "assistant-start.launcher_no_substitute_own"},
		"none configured":                    {segmentCase: segmentCase{listed: []string{"same"}, def: "same", model: "m"}, refusal: "assistant-start.launcher_no_substitute_own"},
		"none configured, a model asked":     {segmentCase: segmentCase{listed: []string{"same"}, def: "same", model: "m", asked: "m-kept"}, refusal: "assistant-start.launcher_no_substitute_own"},
		"none configured, no model pinned":   {segmentCase: segmentCase{listed: []string{"same"}, def: "same"}, refusal: "assistant-start.launcher_no_substitute_own"},
		"none, the default another agent":    {segmentCase: segmentCase{listed: []string{"other"}, def: "other", model: "m"}, refusal: "assistant-start.launcher_no_substitute_own"},
		"the managed launchers unread":       {segmentCase: segmentCase{listed: []string{"same"}, managed: []string{"own"}, def: "same", model: "m", substitutes: []string{"same"}, unread: true}, want: "own"},
		"there, but can't run the assistant": {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "other", model: "m-kept", substitutes: []string{"same"}, unfit: true}, want: "same", model: "m-kept", note: "same"},
		"the same without a substitute":      {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "same", model: "m", unfit: true}, want: "own"},  // the send refuses it itself
		"a switch is on its way":             {segmentCase: segmentCase{listed: []string{"same"}, def: "same", model: "m", moving: "preparing"}, want: "own"}, // it waits in the queue
		"a switch is done":                   {segmentCase: segmentCase{listed: []string{"same"}, def: "same", model: "m", moving: "active"}, refusal: "assistant-start.launcher_no_substitute_own"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, note := WithLauncherNote(t.Context())
			got, p, err := tc.send(ctx, tc.component(t))
			if tc.refusal != "" {
				var refusal *i18n.Message
				if !errors.As(err, &refusal) || refusal.Key != tc.refusal || refusal.Args["launcher"] != "own" {
					t.Fatalf("on %q with %v (%v), want the refusal %s", got, p, err, tc.refusal)
				}
				return
			}
			if err != nil || got != tc.want || p["launcher"] != tc.want {
				t.Fatalf("on %q with %v (%v), want %s", got, p, err, tc.want)
			}
			if tc.want == "own" {
				if *note != "" {
					t.Fatalf("it runs on its own launcher, with the note %q", *note)
				}
				return
			}
			if p["model"] != tc.model || p["permission_mode"] != "plan" || p["effort"] == nil && tc.asked == "" {
				t.Errorf("sent with %v, want model %v and the segment's own effort and permission mode", p, tc.model)
			}
			if !strings.Contains(*note, tc.note) {
				t.Errorf("note %q does not name %s", *note, tc.note)
			}
		})
	}
}

// Only the first message waits for the launcher to come back: the conversation then runs on a substitute, or on the
// default it follows. The segment keeps its launcher, so that is used again once listed.
func TestSwitchedConversationOnASubstituteDoesNotWaitAgain(t *testing.T) {
	shortenM7(t, &launcherRecoverySecond, time.Minute) // a wait would outlast the message
	shortenM7(t, &launcherRecoveryPoll, time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for name, tc := range map[string]segmentCase{
		"a substitute":           {listed: []string{"same"}, def: "same2", model: "m-kept", substitutes: []string{"same"}, ran: "same"},
		"the default it follows": {listed: []string{"same"}, def: "same", follows: true, ran: "same"},
	} {
		if got, p, err := tc.send(ctx, tc.component(t)); err != nil || got != "same" {
			t.Fatalf("%s, the second message: on %q with %v (%v), want same without a wait", name, got, p, err)
		}
		tc.listed = []string{"same", "own"}
		if got, p, err := tc.send(ctx, tc.component(t)); err != nil || got != "own" {
			t.Fatalf("%s, its launcher is back: on %q with %v (%v), want own", name, got, p, err)
		}
	}
}

// A conversation that follows the default and runs on it takes, while the computer doesn't list it, the default's backup
// or another member of it, as one that never switched does. On another launcher, which the owner may have picked, it
// takes that one's substitutes first and the default only without any. Either has to go on with its transcript.
func TestSwitchedConversationTakesWhatStandsInForTheDefault(t *testing.T) {
	fastSegmentWaits(t)
	for name, tc := range map[string]struct {
		segmentCase
		want string // "" for a refusal
		note string
	}{
		"the backup":                    {segmentCase: segmentCase{listed: []string{"same"}, def: "own", backup: "same", follows: true}, want: "same"},
		"the backup before substitutes": {segmentCase: segmentCase{listed: []string{"same", "same2"}, def: "own", backup: "same", follows: true, substitutes: []string{"same2"}}, want: "same"},
		"the default runs":              {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "own", backup: "same", follows: true}, want: "own"},
		"a backup of another agent":     {segmentCase: segmentCase{listed: []string{"other"}, def: "own", backup: "other", follows: true}},
		"a backup that is an adapter's": {segmentCase: segmentCase{listed: []string{"adapter"}, def: "own", backup: "adapter", follows: true}},
		"it follows no default":         {segmentCase: segmentCase{listed: []string{"same"}, def: "own", backup: "same"}},
		"it has a model of its own":     {segmentCase: segmentCase{listed: []string{"same"}, def: "own", backup: "same", follows: true, model: "m"}},
		"a pinned direction lead":       {segmentCase: segmentCase{listed: []string{"same"}, def: "own", backup: "same", follows: true, pinned: true}},
		"no backup":                     {segmentCase: segmentCase{listed: []string{"same"}, def: "own", follows: true}},
		"no backup but a substitute":    {segmentCase: segmentCase{listed: []string{"same2"}, def: "own", backup: "same", follows: true, substitutes: []string{"same2"}}, want: "same2", note: "same2"},
		"the managed launchers unread":  {segmentCase: segmentCase{listed: []string{"same"}, managed: []string{"own"}, def: "own", backup: "same", follows: true, unread: true}, want: "own"},

		"on another one, the default runs":          {segmentCase: segmentCase{listed: []string{"same", "same2"}, def: "same2", backup: "same", follows: true}, want: "same2", note: "same2"},
		"on another one, the default's backup":      {segmentCase: segmentCase{listed: []string{"same"}, def: "same2", backup: "same", follows: true}, want: "same", note: "same"},
		"on another one with a substitute":          {segmentCase: segmentCase{listed: []string{"same", "same2"}, def: "same2", follows: true, substitutes: []string{"same"}}, want: "same", note: "same"},
		"on another one that is there":              {segmentCase: segmentCase{listed: []string{"own", "same2"}, def: "same2", follows: true}, want: "own"},
		"on another one, the message names a model": {segmentCase: segmentCase{listed: []string{"same"}, def: "same", follows: true, asked: "m-kept"}, want: "same", note: "same"},
		"on another one, a default of other agent":  {segmentCase: segmentCase{listed: []string{"other"}, def: "other", follows: true}},

		"a composite's member runs":       {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "combo", members: []string{"own", "same"}, follows: true}, want: "own"},
		"a later member runs, and stays":  {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "combo", members: []string{"same", "own"}, follows: true}, want: "own"},
		"a composite's member is missing": {segmentCase: segmentCase{listed: []string{"same"}, def: "combo", members: []string{"own", "same"}, follows: true}, want: "same"},
		"a composite's member fails":      {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "combo", members: []string{"own", "same"}, follows: true, failing: true}, want: "same"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, note := WithLauncherNote(t.Context())
			got, p, err := tc.send(ctx, tc.component(t))
			if tc.want == "" {
				var refusal *i18n.Message
				key := "assistant-start.launcher_no_substitute"
				if !tc.follows || tc.pinned || tc.model != "" {
					key = "assistant-start.launcher_no_substitute_own"
				}
				if !errors.As(err, &refusal) || refusal.Key != key {
					t.Fatalf("on %q with %v (%v), want the refusal %s", got, p, err, key)
				}
				return
			}
			if err != nil || got != tc.want || p["launcher"] != tc.want {
				t.Fatalf("on %q with %v (%v), want %s", got, p, err, tc.want)
			}
			if (*note != "") != (tc.note != "") || !strings.Contains(*note, tc.note) {
				t.Errorf("note %q, want one naming %q", *note, tc.note)
			}
		})
	}
}

// A launcher that comes back while the message waits, but can't run the assistant now, gives way to a substitute like one
// that was there so from the start; for a queued message, which only looks once more, as well.
func TestLauncherThatComesBackUnfitGivesWay(t *testing.T) {
	shortenM7(t, &launcherRecoverySecond, 20*time.Second) // it is back at the first look
	shortenM7(t, &launcherRecoveryPoll, time.Millisecond)
	for _, queued := range []bool{false, true} {
		tc := segmentCase{listed: []string{"same"}, def: "other", model: "m-kept", substitutes: []string{"same"}}
		c := tc.component(t)
		if _, err := c.PickerLaunchers(t.Context(), "server"); err != nil { // the list it is missing from is read
			t.Fatal(err)
		}
		f := c.host.(segmentHost).serviceHost
		f.mu.Lock()
		f.launcherList = append(f.launcherList, proto.Launcher{Name: "own", Agent: "claude", Source: "adapter"}) // a runtime without the capability
		f.mu.Unlock()
		ctx := t.Context()
		if queued {
			ctx = context.WithValue(ctx, recoveryWaitedKey{}, true)
		}
		if got, p, err := tc.send(ctx, c); err != nil || got != "same" {
			t.Errorf("queued %v: on %q with %v (%v), want the substitute same", queued, got, p, err)
		}
		f.mu.Lock()
		if !slices.ContainsFunc(f.calls, func(call assistantwire.DeviceCall) bool {
			return call.Method == assistantwire.DeviceLaunchersList && strings.Contains(string(call.Params), `"refresh":true`)
		}) {
			t.Errorf("queued %v: it was there from the start, nothing looked again", queued)
		}
		f.mu.Unlock()
	}
}

// A conversation that switches while its message waits for the launcher: the message goes to the queue while the switch is
// on its way, and is refused as sent to a conversation that changed once it is done.
func TestSwitchWhileAMessageWaitsForTheLauncher(t *testing.T) {
	shortenM7(t, &launcherRecoverySecond, 50*time.Millisecond)
	shortenM7(t, &launcherRecoveryPoll, time.Millisecond)
	tc := segmentCase{listed: []string{"same"}, def: "same", model: "m", substitutes: []string{"same"}}
	for name, change := range map[string]func(*db.LogicalConversation){
		"own": func(c *db.LogicalConversation) {
			c.Switch = &db.ConversationSwitch{OperationID: "change", Phase: "prepared"}
		},
		"": func(c *db.LogicalConversation) { c.Segments[1].Launcher, c.Segments[1].Engine = "other", "codex" },
	} {
		c := tc.component(t)
		h := c.host.(segmentHost)
		c.host = &changingHost{segmentHost: h, change: change}
		got, p, err := tc.send(t.Context(), c)
		if name == "own" && (err != nil || got != "own") || name == "" && (err == nil || err.Error() != "segment_clear_epoch_changed") {
			t.Errorf("want launcher %q: on %q with %v (%v)", name, got, p, err)
		}
	}
}

// changingHost changes its conversation after the first look at it.
type changingHost struct {
	segmentHost
	change func(*db.LogicalConversation)
	looks  int
}

func (h *changingHost) LogicalIndex() ([]db.LogicalConversation, map[[2]string]*db.LogicalConversation, error) {
	if h.looks++; h.looks == 2 {
		h.change(h.conv)
	}
	return h.segmentHost.LogicalIndex()
}

// The same while the default is over its limit, and the next message is on the default again once it is not. A backup
// that can't go on with the conversation leaves it on the default, whose own words say that it is over its limit.
func TestSwitchedConversationWhileTheDefaultIsOverItsLimit(t *testing.T) {
	for backup, want := range map[string]string{"same": "same", "other": "own", "adapter": "own", "": "own"} {
		t.Run("backup "+backup, func(t *testing.T) {
			tc := segmentCase{listed: []string{"own", "same", "other", "adapter"}, def: "own", backup: backup, follows: true}
			c := tc.component(t)
			now := time.Now()
			c.PurposeHealthState().Now = func() time.Time { return now }
			for _, reply := range []string{"reply-1", "reply-2"} { // one alone does not count
				c.PurposeHealthState().RecordObservedFailure(PurposeHealthKey{Purpose: "assistant", Provider: "launcher.own"},
					assistantwire.PurposeFailureRateLimit, "upstream rate limited (429)", reply, now, nil)
				now = now.Add(5 * time.Second)
			}
			for range 2 {
				if got, p, err := tc.send(t.Context(), c); err != nil || got != want || p["launcher"] != want {
					t.Fatalf("on %q with %v (%v), want %s", got, p, err, want)
				}
			}
			now = now.Add(time.Hour)
			if got, p, err := tc.send(t.Context(), c); err != nil || got != "own" || p["launcher"] != "own" {
				t.Fatalf("the limit is over: on %q with %v (%v), want own", got, p, err)
			}
		})
	}
}

// The backup of a managed default stays in the conversation's private profile too: gw-key can't run here, and native
// claude can't read its transcript.
func TestSwitchedConversationTakesABackupInItsPrivateProfile(t *testing.T) {
	for backup, want := range map[string]string{"claude": "gw-key", "gw-b": "gw-b"} {
		c, _ := profileFixture(t)
		if err := c.PutSetting(t.Context(), ModelRecordKey("assistant"), ModelRecord{
			Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.gw-key"},
			Fallbacks: &[]assistantwire.PurposeFallbackBinding{{Provider: "launcher." + backup}},
		}); err != nil {
			t.Fatal(err)
		}
		p := map[string]any{"text": "continue"}
		got, _, err := c.ApplyLogicalSegmentDefault(t.Context(), "assistant", "server", "chat", "server",
			"gw-key", "claude", "claude", "gw-key", "", "", "", "", "", false, true, p, segmentEngine)
		if err != nil || got != want || p["launcher"] != want {
			t.Fatalf("with the backup %s: on %q with %v (%v), want %s", backup, got, p, err, want)
		}
	}
}

// Whatever the computer lists, the owner configured and the conversation follows: it runs on its own launcher while that
// is there or can't be judged, on the first substitute that can go on with it, or on the default it follows or that
// one's backup. Otherwise nothing is sent. Never on a launcher the owner configured for none of them.
func TestSwitchedConversationRunsOnlyOnWhatTheOwnerChose(t *testing.T) {
	fastSegmentWaits(t)
	rapid.Check(t, func(rt *rapid.T) {
		some := func(names ...string) *rapid.Generator[[]string] {
			return rapid.SliceOfDistinct(rapid.SampledFrom(names), rapid.ID[string])
		}
		tc := segmentCase{
			listed:      some("own", "same", "same2", "other", "adapter").Draw(rt, "listed"),
			hidden:      some("own").Draw(rt, "hidden"),
			substitutes: some("own", "same", "same2", "other", "adapter", "missing").Draw(rt, "substitutes"),
			def:         rapid.SampledFrom([]string{"own", "same", "other"}).Draw(rt, "default"),
			backup:      rapid.SampledFrom([]string{"", "same2", "other"}).Draw(rt, "backup"),
			follows:     rapid.Bool().Draw(rt, "follows"),
			model:       rapid.SampledFrom([]string{"", "m-kept", "m-gone"}).Draw(rt, "model"),
			asked:       rapid.SampledFrom([]string{"", "m-kept"}).Draw(rt, "asked"),
			ran:         rapid.SampledFrom([]string{"", "own", "same", "same2"}).Draw(rt, "ran"),
			unread:      rapid.Bool().Draw(rt, "unread"),
			pinned:      rapid.Bool().Draw(rt, "pinned"),
			unfit:       rapid.Bool().Draw(rt, "unfit"),
		}
		there := slices.Contains(tc.listed, "own")
		canGoOn := func(n string) bool { return strings.HasPrefix(n, "same") && slices.Contains(tc.listed, n) }
		standIn := tc.def // what a conversation that never switched runs on
		if (!slices.Contains(tc.listed, tc.def) || tc.def == "own" && tc.unfit) && slices.Contains(tc.listed, tc.backup) {
			standIn = tc.backup
		}
		follows := tc.follows && !tc.pinned && tc.model == ""
		want := "" // refused
		switch i := slices.IndexFunc(tc.substitutes, canGoOn); {
		case tc.unread || there && !tc.unfit:
			want = "own"
		case follows && tc.asked == "" && tc.def == "own" && canGoOn(standIn):
			want = standIn
		case i >= 0:
			want = tc.substitutes[i]
		case there:
			want = "own" // the send itself refuses it
		case follows && canGoOn(standIn):
			want = standIn
		}
		got, p, err := tc.send(t.Context(), tc.component(t))
		if want == "" {
			var refusal *i18n.Message
			key := "assistant-start.launcher_no_substitute_own"
			if follows {
				key = "assistant-start.launcher_no_substitute"
			}
			if !errors.As(err, &refusal) || refusal.Key != key {
				rt.Fatalf("%+v: on %q with %v (%v), want the refusal %s", tc, got, p, err, key)
			}
		} else if err != nil || got != want || p["launcher"] != want {
			rt.Fatalf("%+v: on %q with %v (%v), want %s", tc, got, p, err, want)
		}
	})
}

// Clearing the model of a switched conversation writes another launcher only when it follows the default or its own is
// being removed, and then not over the owner's substitutes: the next message takes those.
func TestResetLogicalPickKeepsALauncherThatIsNotRemoved(t *testing.T) {
	for name, tc := range map[string]struct {
		segmentCase
		removed bool
		want    string
	}{
		"it follows the default":              {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "same", follows: true}, want: "same"},
		"it follows a composite":              {segmentCase: segmentCase{listed: []string{"own", "same"}, def: "combo", members: []string{"missing", "same"}, follows: true}, want: "same"},
		"it follows, managed ones unread":     {segmentCase: segmentCase{listed: []string{"own", "same"}, managed: []string{"own"}, def: "same", follows: true, unread: true}, want: "own"},
		"not listed":                          {segmentCase: segmentCase{listed: []string{"same"}, def: "same"}, want: "own"},
		"the managed launchers unread":        {segmentCase: segmentCase{listed: []string{"same"}, managed: []string{"own"}, def: "same", unread: true}, want: "own"},
		"unread while another one is removed": {segmentCase: segmentCase{listed: []string{"same"}, managed: []string{"own"}, def: "same", unread: true}, removed: true, want: "own"},
		"removed":                             {segmentCase: segmentCase{listed: []string{"same"}, def: "same"}, removed: true, want: "same"},
		"removed, with substitutes":           {segmentCase: segmentCase{listed: []string{"same", "same2"}, def: "same", substitutes: []string{"same2"}}, removed: true, want: "own"},
		"removed, only the backup is there":   {segmentCase: segmentCase{listed: []string{"same2"}, def: "same", backup: "same2"}, removed: true, want: "own"},
		"removed, the default another agent":  {segmentCase: segmentCase{listed: []string{"other"}, def: "other"}, removed: true, want: "own"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			c := tc.component(t)
			if tc.removed {
				ctx = withRemovedLauncherPrune(ctx)
			}
			if got := c.ResetLogicalPick(ctx, "assistant", tc.follows, "server", "server", "own", "claude", "claude", "shell:own", segmentEngine); got.Launcher != tc.want {
				t.Fatalf("wrote %+v, want launcher %s", got, tc.want)
			}
		})
	}
}

// The background supervisor's role fallback stands in for its launcher as a backup does.
func TestSwitchedSupervisorTakesItsRoleFallback(t *testing.T) {
	tc := segmentCase{listed: []string{"own", "same"}, def: "own", follows: true}
	for healthy, want := range map[bool]string{true: "own", false: "same"} {
		c := tc.component(t)
		if err := c.PutSetting(t.Context(), ModelRecordKey(PurposeSupervise), ModelRecord{
			Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.own"},
			Role: &supervisionRole{Fallbacks: []TierCandidate{{Launcher: "same"}}},
		}); err != nil {
			t.Fatal(err)
		}
		if !healthy {
			c.RecordHealth(t.Context(), "server", "own", HealthResult{Ok: false, Agent: "claude", Err: "upstream 503", Kind: ErrKindOther})
		}
		p := map[string]any{"text": "continue"}
		got, _, err := c.ApplyLogicalSegmentDefault(t.Context(), PurposeSupervise, "server", "chat", "server",
			"own", "claude", "claude", "shell:own", "", "", "", "", "", false, true, p, segmentEngine)
		if err != nil || got != want || p["launcher"] != want {
			t.Fatalf("healthy %v: on %q with %v (%v), want %s", healthy, got, p, err, want)
		}
	}
}

// A conversation that never switched takes a substitute for a launcher the hub no longer knows anything of, a deleted
// one: its own session says which agent it runs.
func TestSubstituteForADeletedLauncherOfTheSameAgent(t *testing.T) {
	fastSegmentWaits(t)
	for agent, want := range map[string]string{"claude": "same", "codex": "other", "": "same", "claude of an adapter": ""} {
		f := newFakeHub().withMachine()
		f.launcherList = []proto.Launcher{{Name: "claude"}, segmentLaunchers["other"], segmentLaunchers["same"]}
		f.hello.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"deleted": {"other", "same"}}}}
		c := newTestService(t, f)
		row := proto.Session{SessionID: "side", Assistant: true, Agent: agent, Launcher: "deleted"}
		if agent == "claude of an adapter" { // another process's transcript
			row.Agent, row.SourceKind = "claude", proto.SourceRuntime
		}
		f.setSessions("server", row)
		p := map[string]any{"text": "continue", "launcher": "deleted"}
		err := c.FinishAndCheckSendModel(t.Context(), "server", "side", "assistant", p, true, false)
		if got := p["launcher"]; want != "" && (err != nil || got != want) || want == "" && err == nil {
			t.Errorf("a %q conversation: on %v (%v), want %q", agent, got, err, want)
		}
	}
}

// The default's backup may be another model of the same launcher: a switched conversation takes it as well.
func TestSwitchedConversationTakesABackupModelOfItsLauncher(t *testing.T) {
	for limited, want := range map[bool]string{false: "m-main", true: "m-backup"} {
		tc := segmentCase{listed: []string{"own"}, def: "own", follows: true}
		c := tc.component(t)
		if err := c.PutSetting(t.Context(), ModelRecordKey("assistant"), ModelRecord{
			Revision: 2, Binding: assistantwire.ModelBinding{Provider: "launcher.own", Model: "m-main"},
			Fallbacks: &[]assistantwire.PurposeFallbackBinding{{Provider: "launcher.own", Model: "m-backup"}},
		}); err != nil {
			t.Fatal(err)
		}
		if limited {
			for i, reply := range []string{"reply-1", "reply-2"} { // one alone does not count
				c.PurposeHealthState().RecordObservedFailure(PurposeHealthKey{Purpose: "assistant", Provider: "launcher.own", Model: "m-main"},
					assistantwire.PurposeFailureRateLimit, "upstream rate limited (429)", reply, time.Now().Add(time.Duration(i-1)*5*time.Second), nil)
			}
		}
		if got, p, err := tc.send(t.Context(), c); err != nil || got != "own" || p["model"] != want {
			t.Errorf("over its limit %v: on %q with %v (%v), want own with %s", limited, got, p, err, want)
		}
	}
}

// So may the background supervisor's role fallback, when the launcher no longer offers the first model.
func TestSwitchedSupervisorTakesARoleModelOfItsLauncher(t *testing.T) {
	for want, offered := range map[string][]proto.AgentModel{"m-main": {{ID: "m-main"}, {ID: "m-role"}}, "m-role": {{ID: "m-role"}}} {
		c := segmentCase{listed: []string{"own"}, def: "own", follows: true}.component(t)
		c.host.(segmentHost).agentModels["own"] = offered
		if err := c.PutSetting(t.Context(), ModelRecordKey(PurposeSupervise), ModelRecord{
			Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.own", Model: "m-main"},
			Role: &supervisionRole{Fallbacks: []TierCandidate{{Launcher: "own", Model: "m-role"}}},
		}); err != nil {
			t.Fatal(err)
		}
		p := map[string]any{"text": "continue"}
		if _, _, err := c.ApplyLogicalSegmentDefault(t.Context(), PurposeSupervise, "server", "chat", "server",
			"own", "claude", "claude", "shell:own", "", "", "", "", "", false, true, p, segmentEngine); err != nil || p["launcher"] != "own" || p["model"] != want {
			t.Fatalf("sent with %v (%v), want the model %s", p, err, want)
		}
	}
}

// Clearing the pick of a conversation whose default is an execution pool writes the pool's candidate, not the model record
// under it.
func TestResetLogicalPickWritesThePoolsCandidate(t *testing.T) {
	tc := segmentCase{listed: []string{"own", "same", "same2"}, def: "same", follows: true}
	c := tc.component(t)
	c.poolPort = &fakePurposePoolPort{results: map[string]proto.ExecutionPoolResolveResult{
		"chat": {PoolID: "chat", Kind: proto.ExecutionPoolNode, Launcher: "same2", Verdict: proto.CombinationVerdict{Level: proto.CombinationAllowed}},
	}}
	if err := c.PutSetting(t.Context(), ModelRecordKey(PurposeMain), ModelRecord{Revision: 1, Pool: "chat"}); err != nil {
		t.Fatal(err)
	}
	if got := c.ResetLogicalPick(t.Context(), PurposeMain, true, "server", "server", "own", "claude", "claude", "shell:own", segmentEngine); got.Launcher != "same2" {
		t.Fatalf("wrote %+v, want the pool's candidate same2", got)
	}
}

// A message the queue delivers runs on what one sent now would, without the wait: it waited before it was queued. Refused,
// it goes to its own launcher as before, and the node says what is wrong.
func TestQueuedSegmentSend(t *testing.T) {
	shortenM7(t, &launcherRecoverySecond, time.Minute) // a wait would outlast the test
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for name, tc := range map[string]struct {
		segmentCase
		want  string
		model string // the one it is delivered with
		own   bool   // the caller puts the segment's execution on it
	}{
		"its launcher runs":          {segmentCase: segmentCase{listed: []string{"own"}, def: "same"}, want: "own"},
		"with a model of its own":    {segmentCase: segmentCase{listed: []string{"own"}, def: "same", model: "m"}, want: "own", model: "m", own: true},
		"a substitute":               {segmentCase: segmentCase{listed: []string{"same"}, def: "other", model: "m-kept", substitutes: []string{"same"}}, want: "same", model: "m-kept"},
		"no substitute":              {segmentCase: segmentCase{listed: []string{"same"}, def: "same", model: "m"}, want: "own", model: "m", own: true},
		"refused, on the default":    {segmentCase: segmentCase{listed: []string{"same"}, def: "own", defModel: "m-default", follows: true}, want: "own", model: "m-default"},
		"the default's backup":       {segmentCase: segmentCase{listed: []string{"same"}, def: "own", backup: "same", follows: true}, want: "same"},
		"it follows, on another one": {segmentCase: segmentCase{listed: []string{"same"}, def: "same", follows: true}, want: "same"},
	} {
		c := tc.component(t)
		p := map[string]any{"text": "continue", "launcher": "queued-with", "model": "queued-model", "exec": "queued", "model_fingerprint": "queued"}
		own := c.QueuedSegmentSend(ctx, "assistant", "server", "chat", "server",
			ModelPick{Launcher: "own", Runtime: "claude", Channel: "shell:own", Model: tc.segmentCase.model, Effort: "high"}, "claude", "plan", tc.follows, p, segmentEngine)
		if p["launcher"] != tc.want || p["model"] != tc.model && !(tc.model == "" && p["model"] == "") || own != tc.own || p["permission_mode"] != "plan" || p["model_fingerprint"] == "queued" {
			t.Errorf("%s: delivered with %v, own %v; want %s with the model %q, own %v", name, p, own, tc.want, tc.model, tc.own)
		}
	}
}

// A message on a pick whose launcher is gone waits in the queue once the conversation switches away from it.
func TestPickedLauncherGoneDuringASwitch(t *testing.T) {
	for phase, refused := range map[string]bool{"": true, "preparing": false} {
		tc := segmentCase{listed: []string{"same"}, def: "same", moving: phase}
		p := map[string]any{"text": "continue"}
		err := tc.component(t).ApplySendOnPick(t.Context(), "server", "chat", "assistant", p, ModelPick{MachineID: "server", Launcher: "own", Model: "m", Effort: "high"}, i18n.En)
		if (err != nil) != refused {
			t.Errorf("switch %q: %v, want refused %v", phase, err, refused)
		}
		if !refused && (p["launcher"] != "own" || p["model"] != "m" || p["effort"] != "high") {
			t.Errorf("queued with %v: should the switch fail, it would run on another launcher than the picked one", p)
		}
	}
}
