package cursor

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func startFakeCursorACPSession(t *testing.T, h *acpBridgeHarness, cwd, mode string) string {
	t.Helper()
	raw, err := h.call("session.start", map[string]any{
		"cwd":             cwd,
		"permission_mode": mode,
	})
	if err != nil {
		t.Fatalf("session.start: %v", err)
	}
	var started struct {
		Session struct {
			SessionID string `json:"session_id"`
		} `json:"session"`
	}
	if err := json.Unmarshal(raw, &started); err != nil || started.Session.SessionID == "" {
		t.Fatalf("unexpected session.start reply: %s (%v)", string(raw), err)
	}
	return started.Session.SessionID
}

func waitBridgePermResponses(t *testing.T, h *acpBridgeHarness, srv *fakeACPServerConfig, sid string, wantCount int) []string {
	t.Helper()
	var got []string
	pollCursorACPCondition(t, 10*time.Second, 15*time.Millisecond, func() bool {
		outcomes := srv.permOutcomes()
		if len(outcomes) >= wantCount {
			row := h.findRow(sid)
			if row != nil && row.Status != proto.StatusWorking && row.Status != proto.StatusBlocked {
				got = outcomes
				return true
			}
		}
		return false
	})
	return got
}

func waitBridgeSessionIdle(t *testing.T, h *acpBridgeHarness, sid string) {
	t.Helper()
	pollCursorACPCondition(t, 10*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Status != proto.StatusWorking && row.Status != proto.StatusBlocked
	})
}

// Regression test: Cursor ACP rows must advertise bypass_available=true and
// capabilities.permission_modes without "auto", so clients enable Full access
// instead of disabling it and offering unsupported "auto".
func TestCursorACPModeCapabilitiesAndBypassAvailable(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	newFakeACPServer(t, cursorHome, "default", "11111111-2222-4333-8444-555555555551")

	h := startACPBridgeHarness(t, home, nil, nil)
	sid := startFakeCursorACPSession(t, h, workDir, proto.ModeDefault)

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		return h.findRow(sid) != nil
	})
	row := h.mustRow(sid)
	if !row.BypassAvailable {
		t.Fatalf("expected BypassAvailable=true on Cursor ACP session, got false (row=%+v)", row)
	}
	h.mu.Lock()
	caps := h.helloCaps
	h.mu.Unlock()
	if !caps.Modes {
		t.Fatalf("expected runtime.hello caps.modes=true, got %+v", caps)
	}
	gotModes := row.Capabilities.PermissionModes.List()
	wantModes := []string{proto.ModeDefault, "acceptEdits", proto.ModePlan, proto.ModeBypass}
	if !slices.Equal(gotModes, wantModes) {
		t.Fatalf("capabilities.permission_modes = %v, want %v", gotModes, wantModes)
	}
}

// Regression test: session.modes rejects unsupported "auto" directly on the bridge (node/modes.go
// maps "auto" -> "bypassPermissions"), returns applied/changed/permission_mode for supported modes,
// persists the mode, and immediately takes effect on tool approval.
func TestCursorACPSessionModesReplyAndToolApproval(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	srv := newFakeACPServer(t, cursorHome, "default", "11111111-2222-4333-8444-555555555551")

	h := startACPBridgeHarness(t, home, func(proto.Interaction) proto.Resolution {
		t.Error("unexpected permission card after switching mode")
		return proto.Resolution{Allow: proto.Bool(true)}
	}, nil)
	sid := startFakeCursorACPSession(t, h, workDir, proto.ModeDefault)

	if _, err := h.call("session.modes", map[string]any{
		"session_id":      sid,
		"permission_mode": "auto",
	}); err == nil {
		t.Fatalf("expected bridge session.modes(auto) to reject unsupported mode")
	}

	raw, err := h.call("session.modes", map[string]any{
		"session_id":      sid,
		"permission_mode": proto.ModeBypass,
	})
	if err != nil {
		t.Fatalf("session.modes(bypassPermissions): %v", err)
	}
	var reply struct {
		OK             bool   `json:"ok"`
		Applied        string `json:"applied"`
		Changed        *bool  `json:"changed"`
		PermissionMode string `json:"permission_mode"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatalf("unmarshal session.modes reply %q: %v", string(raw), err)
	}
	if !reply.OK || reply.Applied != "now" || reply.Changed == nil || !*reply.Changed || reply.PermissionMode != proto.ModeBypass {
		t.Fatalf("session.modes(bypassPermissions) reply = %s, want ok=true applied=now changed=true permission_mode=bypassPermissions", string(raw))
	}

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.PermissionMode == proto.ModeBypass
	})

	uuid, _ := cursorACPUUIDFromID(sid)
	st := readCursorACPState(filepath.Join(cursorACPSessionsRoot(home), uuid))
	if st.PermissionMode != proto.ModeBypass {
		t.Fatalf("persisted state permission_mode = %q, want %q", st.PermissionMode, proto.ModeBypass)
	}

	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "RUN_PERM please",
	}); err != nil {
		t.Fatalf("session.send: %v", err)
	}
	outcomes := waitBridgePermResponses(t, h, srv, sid, 1)
	if h.askedCount() != 0 {
		t.Fatalf("expected 0 permission cards in bypassPermissions mode, got %d", h.askedCount())
	}
	if !slices.Equal(outcomes, []string{"allow-once"}) {
		t.Fatalf("ACP permission outcomes = %v, want [allow-once]", outcomes)
	}

	for _, wantMode := range []string{"acceptEdits", proto.ModeDefault} {
		raw, err := h.call("session.modes", map[string]any{
			"session_id":      sid,
			"permission_mode": wantMode,
		})
		if err != nil {
			t.Fatalf("session.modes(%s): %v", wantMode, err)
		}
		var r struct {
			OK             bool   `json:"ok"`
			Applied        string `json:"applied"`
			Changed        *bool  `json:"changed"`
			PermissionMode string `json:"permission_mode"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatalf("unmarshal reply: %v", err)
		}
		if !r.OK || r.Applied != "now" || r.Changed == nil || !*r.Changed || r.PermissionMode != wantMode {
			t.Fatalf("session.modes(%s) reply = %s", wantMode, string(raw))
		}
		pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
			row := h.findRow(sid)
			return row != nil && row.PermissionMode == wantMode
		})
	}
}

// Regression test (edge case 1): changing permission_mode on an idle-reclaimed (unloaded)
// session must persist without spawning a subprocess, survive subsequent session/load without
// being overwritten by ACP's default mode, and auto-approve subsequent tools.
func TestCursorACPModeChangeWhileIdleReclaimedSurvivesSessionLoad(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	srv := newFakeACPServer(t, cursorHome, "default", "11111111-2222-4333-8444-555555555551")

	h := startACPBridgeHarness(t, home, func(proto.Interaction) proto.Resolution {
		t.Error("unexpected permission card after mode change while idle-reclaimed")
		return proto.Resolution{Allow: proto.Bool(true)}
	}, nil)
	sid := startFakeCursorACPSession(t, h, workDir, proto.ModeDefault)

	h.bridge.mu.Lock()
	sess := h.bridge.sessions[sid]
	h.bridge.mu.Unlock()
	if sess == nil {
		t.Fatalf("session %s not in bridge map", sid)
	}
	h.bridge.reclaimIfIdle(sess)
	sess.mu.Lock()
	procAfterReclaim := sess.proc
	sess.mu.Unlock()
	if procAfterReclaim != nil {
		t.Fatal("expected proc == nil after reclaimIfIdle")
	}

	spawnsBefore := srv.countEvent("spawn")

	raw, err := h.call("session.modes", map[string]any{
		"session_id":      sid,
		"permission_mode": proto.ModeBypass,
	})
	if err != nil {
		t.Fatalf("session.modes while unloaded: %v", err)
	}
	var reply struct {
		OK             bool   `json:"ok"`
		Applied        string `json:"applied"`
		PermissionMode string `json:"permission_mode"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatalf("unmarshal reply: %v", err)
	}
	if !reply.OK || reply.Applied != "now" || reply.PermissionMode != proto.ModeBypass {
		t.Fatalf("unexpected reply %s", string(raw))
	}

	if spawnsAfter := srv.countEvent("spawn"); spawnsAfter != spawnsBefore {
		t.Fatalf("permission-mode-only change on unloaded session spawned subprocess (%d -> %d)", spawnsBefore, spawnsAfter)
	}

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.PermissionMode == proto.ModeBypass
	})

	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "RUN_PERM after reload",
	}); err != nil {
		t.Fatalf("session.send after reclaim: %v", err)
	}
	outcomes := waitBridgePermResponses(t, h, srv, sid, 1)

	if row := h.mustRow(sid); row.PermissionMode != proto.ModeBypass {
		t.Fatalf("permission_mode after session/load = %q, want %q", row.PermissionMode, proto.ModeBypass)
	}
	if h.askedCount() != 0 {
		t.Fatalf("expected 0 permission cards after reload in bypassPermissions, got %d", h.askedCount())
	}
	if !slices.Equal(outcomes, []string{"allow-once"}) {
		t.Fatalf("ACP permission outcomes = %v, want [allow-once]", outcomes)
	}
}

// Regression test (edge case 2): switching a session to bypassPermissions while a
// permission card is already open and waiting must immediately auto-approve that pending
// card with allow-once and withdraw the stale card from the hub (interaction.cancel).
func TestCursorACPPendingPermissionCardAutoApprovedOnModeSwitch(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	srv := newFakeACPServer(t, cursorHome, "default", "11111111-2222-4333-8444-555555555551")

	cardArrived := make(chan string, 1)
	releaseCard := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseCard) }) })

	h := startACPBridgeHarness(t, home, func(ix proto.Interaction) proto.Resolution {
		select {
		case cardArrived <- ix.ID:
		default:
		}
		<-releaseCard
		return proto.Resolution{Dismiss: true}
	}, nil)
	sid := startFakeCursorACPSession(t, h, workDir, proto.ModeDefault)

	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "RUN_PERM pending card",
	}); err != nil {
		t.Fatalf("session.send: %v", err)
	}

	var pendingCardID string
	select {
	case pendingCardID = <-cardArrived:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for permission card to arrive")
	}

	raw, err := h.call("session.modes", map[string]any{
		"session_id":      sid,
		"permission_mode": proto.ModeBypass,
	})
	if err != nil {
		t.Fatalf("session.modes(bypassPermissions) while card pending: %v", err)
	}
	var reply struct {
		OK             bool   `json:"ok"`
		Applied        string `json:"applied"`
		PermissionMode string `json:"permission_mode"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatalf("unmarshal reply: %v", err)
	}
	if !reply.OK || reply.Applied != "now" || reply.PermissionMode != proto.ModeBypass {
		t.Fatalf("unexpected reply: %s", string(raw))
	}

	waitBridgeSessionIdle(t, h, sid)

	outcomes := srv.permOutcomes()
	if !slices.Equal(outcomes, []string{"allow-once"}) {
		t.Fatalf("ACP permission outcomes = %v, want [allow-once]", outcomes)
	}

	pollCursorACPCondition(t, 3*time.Second, 15*time.Millisecond, func() bool {
		for _, ev := range h.getNotifies() {
			if ev.Method != "interaction.cancel" {
				continue
			}
			var p struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(ev.Params, &p) == nil && p.ID == pendingCardID {
				return true
			}
		}
		return false
	})

	if row := h.mustRow(sid); row.PermissionMode != proto.ModeBypass {
		t.Fatalf("sessions.list permission_mode = %q, want %q", row.PermissionMode, proto.ModeBypass)
	}
}
