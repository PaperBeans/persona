package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// recoveryHub is the handoff tests' hub, with the substitutes its owner configured on "server".
type recoveryHub struct {
	*handoffTestHub
	substitutes map[string][]string
}

func (h recoveryHub) Hello(ctx context.Context) (assistant.Hello, error) {
	v, err := h.handoffTestHub.Hello(ctx)
	v.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{"server": {WaitSeconds: 1, Fallbacks: h.substitutes}}
	return v, err
}

// missingLauncherService has conversation "chat" on "server", whose second segment runs launcher and last ran on ran. The
// default is claude, the computer lists claude, codex and agy only, and gw and gw-b are managed. A missing launcher is
// waited for as long as wait. setup changes the settings before the service reads them.
func missingLauncherService(t *testing.T, launcher, ran string, wait time.Duration, substitutes map[string][]string, setup ...func(*handoffTestStore)) (*assistant.Service, *handoffTestStore) {
	t.Helper()
	poll, second := models.LauncherRecoveryWaits()
	oldPoll, oldSecond := *poll, *second
	*poll, *second = time.Millisecond, wait
	t.Cleanup(func() { *poll, *second = oldPoll, oldSecond })
	hub := newHandoffTestHub()
	hub.launchers = slices.DeleteFunc(hub.launchers, func(l proto.Launcher) bool { return l.Name == "claude-work" })
	for i := range hub.launchers {
		if hub.launchers[i].Name == "codex" {
			hub.launchers[i].Source = "zshrc" // the computer's own list came
		}
	}
	root := "claude" // what the conversation's own session ran on, before it switched
	hub.engines["gw"], hub.engines["gw-b"] = "claude", "claude"
	st := newHandoffTestStore()
	must(t, st.PutSetting(t.Context(), models.LaunchersManagedKey, []models.StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Agent: "claude", BaseURL: "https://gw.example"}},
		{ManagedLauncher: proto.ManagedLauncher{Name: "gw-b", Agent: "claude", BaseURL: "https://gw-b.example"}},
	}))
	must(t, st.PutSetting(t.Context(), settings.ProfileKey, map[string]any{"machine_id": "server", "main": "main-chat", "main_machine_id": "server"}))
	must(t, st.PutSetting(t.Context(), models.ModelRecordKey("assistant"), models.ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.claude"}}))
	conv := switchedAliasRoot("server")
	conv.Segments[1].Launcher = launcher
	st.putConv(conv)
	for _, change := range setup {
		change(st)
	}
	if c, err := st.LogicalConversation(t.Context(), "server", "chat"); err != nil || c.Epoch == 1 {
		root = ran // it never switched
	}
	rows := []proto.Session{
		{MachineID: "server", SessionID: "chat", Cwd: "/home/user/.persona/assistant", Assistant: true, Agent: "claude", Launcher: root, Status: proto.StatusIdle},
		{MachineID: "server", SessionID: "active", Cwd: "/home/user/.persona/assistant", Assistant: true, Agent: "claude", Launcher: ran, Status: proto.StatusIdle},
	}
	for _, row := range rows {
		hub.sessions[[2]string{"server", row.SessionID}] = row
	}
	devs := &switchAliasDevices{&lookupTestDevices{Devices: devices.New(devices.Options{}), rows: map[string][]proto.Session{"server": rows}}, hub, ""}
	return assistant.New(assistant.Options{Hub: recoveryHub{hub, substitutes}, Devices: devs, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: t.Logf}), st
}

func segmentLauncher(t *testing.T, st *handoffTestStore) string {
	t.Helper()
	c, err := st.LogicalConversation(t.Context(), "server", "chat")
	must(t, err)
	a, _ := c.Active()
	return a.Launcher
}

// A message to a switched conversation whose launcher the computer doesn't list goes to the owner's substitute. With none
// it is not sent, and says why: the default is another account, which nobody chose for it.
func TestSwitchedConversationMissingLauncher(t *testing.T) {
	for name, substitutes := range map[string]map[string][]string{
		"a substitute":              {"claude-work": {"codex", "gw-b"}},
		"one of another agent only": {"claude-work": {"codex"}},
		"none":                      nil,
	} {
		t.Run(name, func(t *testing.T) {
			svc, st := missingLauncherService(t, "claude-work", "claude-work", 10*time.Millisecond, substitutes)
			for range 2 { // the second message as the first
				p, err := svc.SendParams(t.Context(), assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
				if name == "a substitute" {
					if err != nil || p["launcher"] != "gw-b" {
						t.Fatalf("sent with %v (%v), want the substitute gw-b", p, err)
					}
					continue
				}
				if want := i18n.T(i18n.Default, "assistant-start.launcher_no_substitute_own", i18n.Args{"launcher": "claude-work", "machine": "Server"}); err == nil || err.Error() != want {
					t.Fatalf("sent with %v (%v), want the refusal %q", p, err, want)
				}
			}
			if got := segmentLauncher(t, st); got != "claude-work" {
				t.Fatalf("the conversation moved to %s", got)
			}
		})
	}
}

// The refusal says where to choose another launcher: in the conversation's model panel when it runs one of its own, as the
// default does not move it, and in Model configuration when it follows the default.
func TestMissingLauncherRefusalSaysWhereToChoose(t *testing.T) {
	for _, switched := range []bool{true, false} {
		for follows, key := range map[bool]string{false: "launcher_no_substitute_own", true: "launcher_no_substitute"} {
			svc, _ := missingLauncherService(t, "claude-work", "claude-work", 10*time.Millisecond, nil, func(st *handoffTestStore) {
				must(t, st.PutSetting(t.Context(), models.ModelRecordKey("assistant"), models.ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.claude-work"}}))
				if follows {
					must(t, st.PutSetting(t.Context(), settings.ProfileKey, map[string]any{"machine_id": "server", "main": "main-chat", "main_machine_id": "server", "leaders": []string{"chat"}}))
				}
				if !switched {
					st.putConv(aliasRoot("server"))
				}
			})
			p, err := svc.SendParams(t.Context(), assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
			if want := i18n.T(i18n.Default, "assistant-start."+key, i18n.Args{"launcher": "claude-work", "machine": "Server"}); err == nil || err.Error() != want {
				t.Errorf("switched %v, follows %v: sent with %v (%v), want the refusal %q", switched, follows, p, err, want)
			}
		}
	}
}

// The second message does not wait again: the conversation already ran on the substitute.
func TestSwitchedConversationWaitsForItsLauncherOnce(t *testing.T) {
	svc, _ := missingLauncherService(t, "claude-work", "gw-b", time.Minute, map[string][]string{"claude-work": {"gw-b"}})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second) // shorter than the wait
	defer cancel()
	p, err := svc.SendParams(ctx, assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
	if err != nil || p["launcher"] != "gw-b" {
		t.Fatalf("sent with %v (%v), want gw-b without a wait", p, err)
	}
}

// A message sent while the conversation switches to another launcher waits in the queue for the switch. It is not refused
// for the launcher the conversation leaves, on its first switch or a later one.
func TestMessageDuringASwitchAwayFromAMissingLauncher(t *testing.T) {
	for epoch, conv := range map[int64]*db.LogicalConversation{1: aliasRoot("server"), 2: switchedAliasRoot("server")} {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		svc, _ := missingLauncherService(t, "claude-work", "claude-work", time.Minute, nil, func(st *handoffTestStore) {
			a := &conv.Segments[len(conv.Segments)-1]
			a.Launcher = "claude-work"
			st.putConv(conv)
			must(t, st.BeginConversationSwitch(ctx, "server", "chat", db.ConversationSwitch{OperationID: "change", ExpectedEpoch: epoch, SourceSegment: a.ID, Request: json.RawMessage(`{"launcher":"codex"}`)}))
		})
		p, err := svc.SendParams(ctx, assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
		if err != nil {
			t.Errorf("epoch %d: refused with %v (%v), want it queued behind the switch", epoch, p, err)
		}
		cancel()
	}
}

// The same when this very message starts the switch: the conversation follows a default of another agent.
func TestMessageThatHandsOffAMissingLauncher(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	svc, st := missingLauncherService(t, "claude-work", "claude-work", time.Minute, nil, func(st *handoffTestStore) {
		must(t, st.PutSetting(ctx, settings.ProfileKey, map[string]any{"machine_id": "server", "main": "main-chat", "main_machine_id": "server", "leaders": []string{"chat"}, "follow_defaults_across_agents": true}))
		must(t, st.PutSetting(ctx, "assistant.segments", map[string]bool{"enabled": true}))
		must(t, st.PutSetting(ctx, models.ModelRecordKey("assistant"), models.ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.codex"}}))
	})
	p, err := svc.SendParams(ctx, assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
	if ops := st.startedSwitches(); err != nil || len(ops) != 1 {
		t.Fatalf("sent with %v (%v), %d switches started, want one and no refusal", p, err, len(ops))
	}
}

// The first message after a switch goes through the queue, which puts the segment's own launcher on it again. When the
// computer doesn't list that one any more, the queue delivers the message on the substitute too.
func TestQueuedMessageGoesToTheSubstitute(t *testing.T) {
	ctx := t.Context()
	poll, second := models.LauncherRecoveryWaits()
	oldPoll, oldSecond := *poll, *second
	*poll, *second = time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { *poll, *second = oldPoll, oldSecond })
	hub := newSwitchHealthTestHub(proto.LauncherCheck{OK: true}, "chat", "active")
	hub.launchers = slices.DeleteFunc(hub.launchers, func(l proto.Launcher) bool { return l.Name == "claude-work" })
	hub.launchers = append(hub.launchers, proto.Launcher{Name: "codex", Source: "zshrc", Agent: "codex"}) // the computer's own list came
	hub.engines["work-gateway"] = "claude"
	hub.recovery = map[string]assistantwire.LauncherRecovery{"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"claude-work": {"work-gateway"}}}}
	svc, st := setupSwitchHealthService(t, hub, nil, nil)
	conv := switchedAliasRoot("server")
	conv.Segments[1].Launcher = "claude-work"
	conv.Switch = &db.ConversationSwitch{OperationID: "change", ExpectedEpoch: 1, SourceSegment: "first", TargetSegment: "second", Phase: "active", Request: json.RawMessage(`{"launcher":"claude-work"}`), CreatedAt: time.Now()}
	st.putConv(conv)
	must(t, st.PutConversationHandoff(ctx, "server", "chat", "change", json.RawMessage(`{}`)))

	p, err := svc.SendParams(ctx, assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
	must(t, err)
	p["session_id"], p["client_msg_id"] = "chat", "message"
	var reply struct {
		Queued bool `json:"queued"`
	}
	if err := svc.Call(ctx, "server", assistant.DeviceAssistantSend, p, &reply); err != nil || !reply.Queued {
		t.Fatalf("send: queued %v (%v), want it queued", reply.Queued, err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); svc.Run(runCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case sent := <-hub.sendCh:
		if sent.SessionID != "active" || sent.ClientMsgID != "message" || sent.Launcher != "work-gateway" {
			t.Fatalf("delivered %+v, want the message on work-gateway", sent)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the queued message was not delivered")
	}
}

// A conversation that never switched, on a picked launcher that is gone: a message sent while it moves to another one names
// the picked one still. When the switch fails, the message goes there, and not to what the session last ran on.
func TestQueuedMessageKeepsThePickWhenTheSwitchFails(t *testing.T) {
	ctx := t.Context()
	hub := newSwitchHealthTestHub(proto.LauncherCheck{OK: true}, "chat")
	hub.launchers = slices.DeleteFunc(hub.launchers, func(l proto.Launcher) bool { return l.Name == "claude-work" })
	hub.launchers = append(hub.launchers, proto.Launcher{Name: "codex", Source: "zshrc", Agent: "codex"}) // the computer's own list came
	svc, st := setupSwitchHealthService(t, hub, nil, nil)
	must(t, st.PutSetting(ctx, models.ModelPicksKey, map[string]models.ModelPick{"chat": {MachineID: "server", Launcher: "claude-work", At: time.Now()}}))
	conv := aliasRoot("server")
	conv.Switch = &db.ConversationSwitch{OperationID: "change", ExpectedEpoch: 1, SourceSegment: "first", Phase: "preparing", Request: json.RawMessage(`{"launcher":"codex"}`), CreatedAt: time.Now()}
	st.putConv(conv)

	p, err := svc.SendParams(ctx, assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
	must(t, err)
	p["session_id"], p["client_msg_id"] = "chat", "message"
	var reply struct {
		Queued bool `json:"queued"`
	}
	if err := svc.Call(ctx, "server", assistant.DeviceAssistantSend, p, &reply); err != nil || !reply.Queued {
		t.Fatalf("send: queued %v (%v), want it queued", reply.Queued, err)
	}
	if ok, err := st.CancelConversationSwitch(ctx, "server", "chat", "change", 1, "cancelled"); err != nil || !ok {
		t.Fatalf("cancel the switch: %v %v", ok, err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); svc.Run(runCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case sent := <-hub.sendCh:
		if sent.ClientMsgID != "message" || sent.Launcher != "claude-work" {
			t.Fatalf("delivered %+v, want the message on the picked claude-work", sent)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the queued message was not delivered")
	}
}

// Deleting a managed launcher moves its switched conversations to a default of the same agent, unless the owner
// configured substitutes for it: their next message takes those.
func TestSwitchedConversationAfterItsLauncherIsDeleted(t *testing.T) {
	for name, tc := range map[string]struct {
		substitutes map[string][]string
		segment     string // the launcher the conversation is on then
		next        string // and the one its next message goes to
	}{
		"no substitutes": {segment: "claude", next: "claude"},
		"substitutes":    {substitutes: map[string][]string{"gw": {"gw-b"}}, segment: "gw", next: "gw-b"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, st := missingLauncherService(t, "gw", "gw", 10*time.Millisecond, tc.substitutes)
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodDelete, "/api/v1/launchers/gw", nil)
			r.Header.Set(assistantwire.RoleHeader, "full")
			svc.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("delete gw: %d %s", w.Code, w.Body)
			}
			if got := segmentLauncher(t, st); got != tc.segment {
				t.Fatalf("the conversation is on %s, want %s", got, tc.segment)
			}
			p, err := svc.SendParams(t.Context(), assistant.SendParams{MachineID: "server", SessionID: "chat", Params: map[string]any{"text": "continue"}})
			if err != nil || p["launcher"] != tc.next {
				t.Fatalf("the next message is sent with %v (%v), want %s", p, err, tc.next)
			}
		})
	}
}
