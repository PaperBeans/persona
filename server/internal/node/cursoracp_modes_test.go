//go:build !node_shard || node_cursoracp

package node

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func cursorACPListedSession(t *testing.T, n *Node, sid string) proto.Session {
	t.Helper()
	raw, err := nodeCall(t, n, "sessions.list", map[string]any{})
	if err != nil {
		t.Fatalf("sessions.list: %v", err)
	}
	var resp struct {
		Sessions []proto.Session `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal sessions.list: %v", err)
	}
	for _, s := range resp.Sessions {
		if s.SessionID == sid {
			return s
		}
	}
	t.Fatalf("session %s not found in sessions.list (%d sessions)", sid, len(resp.Sessions))
	return proto.Session{}
}

// TestCursorACPSessionModesAutoFallbackThroughNode verifies the Node-level session.modes
// translation ("auto" -> "bypassPermissions") and runtime.hello capability projection
// (capabilities.modes=true, permission_modes without "auto") for a Cursor ACP session.
// Bridge-level mode persistence, idle-reclaimed mode updates, and pending-card auto-approval
// live in agentexec/cursor/cursoracp_modes_test.go.
func TestCursorACPSessionModesAutoFallbackThroughNode(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	traceFile := filepath.Join(t.TempDir(), "trace.jsonl")
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	useFakeCursorACP(t, cursorHome, "default", "11111111-2222-4333-8444-555555555551", traceFile)

	n, _, _, _ := setupCursorACPTestNode(t, home, nil)
	startRaw, err := nodeCall(t, n, "session.start", map[string]any{
		"launcher":        "cursor",
		"cwd":             workDir,
		"permission_mode": proto.ModeDefault,
	})
	if err != nil {
		t.Fatalf("session.start: %v", err)
	}
	var started struct {
		Session struct {
			SessionID string `json:"session_id"`
		} `json:"session"`
	}
	if err := json.Unmarshal(startRaw, &started); err != nil || started.Session.SessionID == "" {
		t.Fatalf("unexpected session.start reply: %s (%v)", string(startRaw), err)
	}
	sid := started.Session.SessionID

	row := cursorACPListedSession(t, n, sid)
	if !row.BypassAvailable || row.Capabilities == nil || row.Capabilities.Modes == nil || !*row.Capabilities.Modes {
		t.Fatalf("expected BypassAvailable=true and capabilities.modes=true, got %+v", row)
	}
	if got, want := row.Capabilities.PermissionModes.List(), []string{proto.ModeDefault, "acceptEdits", proto.ModePlan, proto.ModeBypass}; !slices.Equal(got, want) {
		t.Fatalf("capabilities.permission_modes = %v, want %v", got, want)
	}

	raw, err := nodeCall(t, n, "session.modes", map[string]any{
		"session_id":      sid,
		"permission_mode": "auto",
	})
	if err != nil {
		t.Fatalf("session.modes(auto): %v", err)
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
		t.Fatalf("session.modes(auto) reply = %s, want ok=true applied=now changed=true permission_mode=bypassPermissions", string(raw))
	}
	if got := cursorACPListedSession(t, n, sid).PermissionMode; got != proto.ModeBypass {
		t.Fatalf("sessions.list permission_mode = %q, want %q", got, proto.ModeBypass)
	}
}
