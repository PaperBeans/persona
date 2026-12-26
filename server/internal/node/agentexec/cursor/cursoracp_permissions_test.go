package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCursorACPPermissionModePersistenceResumeAndLoad(t *testing.T) {
	home := t.TempDir()
	workDir := filepath.Join(home, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	if err := os.MkdirAll(cursorHome, 0o755); err != nil {
		t.Fatal(err)
	}
	uuid := "eeee5555-5555-4555-8555-555555555555"
	wantSID := cursorIDPrefix + uuid
	srv := newFakeACPServer(t, cursorHome, "normal", uuid)

	t.Cleanup(SetACPIdleTimeoutForTest(200 * time.Millisecond))

	h := startACPBridgeHarness(t, home, func(ix proto.Interaction) proto.Resolution {
		yes := true
		return proto.Resolution{Allow: &yes}
	}, nil)

	// 1. Start with bypassPermissions: mutating RUN_PERM must auto-approve with 0 user cards.
	rawRes, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"permission_mode": proto.ModeBypass,
		"prompt":          "RUN_PERM bypass-start",
	})
	if err != nil {
		t.Fatalf("session.start bypass: %v", err)
	}
	if !strings.Contains(string(rawRes), `"permission_mode":"bypassPermissions"`) {
		t.Fatalf("start row missing bypassPermissions: %s", string(rawRes))
	}
	srv.waitEvent(t, "perm_response", 1)
	if h.askedCount() != 0 {
		t.Fatalf("bypassPermissions start showed %d cards, want 0", h.askedCount())
	}

	st := readCursorACPState(filepath.Join(cursorHome, "acp-sessions", uuid))
	if st.PermissionMode != proto.ModeBypass {
		t.Fatalf("persisted PermissionMode = %q, want %q", st.PermissionMode, proto.ModeBypass)
	}

	// 2. Wait for idle reclaim, then send another RUN_PERM: session/load MUST preserve bypassPermissions.
	sessionDir := filepath.Join(cursorHome, "acp-sessions", uuid)
	pollCursorACPCondition(t, 5*time.Second, 20*time.Millisecond, func() bool {
		h.bridge.mu.Lock()
		s := h.bridge.sessions[wantSID]
		h.bridge.mu.Unlock()
		if s == nil {
			return false
		}
		s.mu.Lock()
		idle := s.proc == nil
		s.mu.Unlock()
		if !idle {
			return false
		}
		lk, err := acquireCursorACPSessionLock(sessionDir)
		if err != nil {
			return false
		}
		lk.Release()
		return true
	})

	if _, err := h.call("session.send", map[string]any{
		"session_id": wantSID,
		"text":       "RUN_PERM after-load",
	}); err != nil {
		t.Fatalf("session.send after load: %v", err)
	}
	srv.waitEvent(t, "session/load", 1)
	srv.waitEvent(t, "perm_response", 2)
	if h.askedCount() != 0 {
		t.Fatalf("after session/load in bypassPermissions showed %d cards, want 0", h.askedCount())
	}

	// 3. Stop bridge 1 and start a fresh bridge: persisted bypassPermissions must restore,
	// and resuming with explicit acceptEdits updates mode and prompts on mutating bash.
	h.stop()
	h2 := startACPBridgeHarness(t, home, func(ix proto.Interaction) proto.Resolution {
		yes := true
		return proto.Resolution{Allow: &yes}
	}, nil)
	pollCursorACPCondition(t, 3*time.Second, 20*time.Millisecond, func() bool {
		row := h2.findRow(wantSID)
		return row != nil && row.PermissionMode == proto.ModeBypass
	})

	resumeRaw, err := h2.call("session.start", map[string]any{
		"cwd":             workDir,
		"resume":          wantSID,
		"permission_mode": "acceptEdits",
		"prompt":          "RUN_PERM resumed-accept-edits",
	})
	if err != nil {
		t.Fatalf("session.start resume acceptEdits: %v", err)
	}
	if !strings.Contains(string(resumeRaw), `"permission_mode":"acceptEdits"`) {
		t.Fatalf("resumed row missing acceptEdits: %s", string(resumeRaw))
	}
	srv.waitEvent(t, "perm_response", 3)
	if h2.askedCount() != 1 {
		t.Fatalf("acceptEdits mutating bash showed %d cards, want 1", h2.askedCount())
	}
	st2 := readCursorACPState(filepath.Join(cursorHome, "acp-sessions", uuid))
	if st2.PermissionMode != "acceptEdits" {
		t.Fatalf("persisted PermissionMode after resume = %q, want acceptEdits", st2.PermissionMode)
	}
}

func TestCursorACPDefaultPermissionModeAndResumePreservation(t *testing.T) {
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	workDir := filepath.Join(home, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	savedUUID := "11111111-2222-3333-4444-555555555551"
	legacyUUID := "11111111-2222-3333-4444-555555555552"
	newUUID := "11111111-2222-3333-4444-555555555553"
	for _, u := range []string{savedUUID, legacyUUID} {
		dir := filepath.Join(cursorHome, "acp-sessions", u)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		meta, _ := json.Marshal(cursorACPMeta{SchemaVersion: 1, Cwd: workDir, Title: "existing-" + u[len(u)-1:]})
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "store.db"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeCursorACPState(filepath.Join(cursorHome, "acp-sessions", savedUUID), cursorACPState{
		PermissionMode: proto.ModeDefault,
	})

	cliCfgPath := filepath.Join(cursorHome, "cli-config.json")
	origCLICfg := []byte(`{"permissions":{"allow":["Shell(ls)"],"deny":[]}}`)
	if err := os.WriteFile(cliCfgPath, origCLICfg, 0o600); err != nil {
		t.Fatal(err)
	}

	srv := newFakeACPServer(t, cursorHome, "full", newUUID)
	h := startACPBridgeHarness(t, home, func(proto.Interaction) proto.Resolution {
		return proto.Resolution{Allow: proto.Bool(true)}
	}, func(b *cursorACPBridge) {
		b.setDefaultMode(proto.ModeBypass)
	})

	// 1. Existing sessions discovered via refresh keep their saved/legacy modes (not escalated to bypass).
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		return h.findRow(cursorIDPrefix+savedUUID) != nil && h.findRow(cursorIDPrefix+legacyUUID) != nil
	})
	if got := h.mustRow(cursorIDPrefix + savedUUID).PermissionMode; got != proto.ModeDefault {
		t.Fatalf("saved existing session mode = %q, want %q", got, proto.ModeDefault)
	}
	if got := h.mustRow(cursorIDPrefix + legacyUUID).PermissionMode; got != proto.ModeDefault {
		t.Fatalf("legacy existing session mode = %q, want %q", got, proto.ModeDefault)
	}

	// 2. Starting a brand-new session without permission_mode defaults to bypassPermissions,
	// auto-approves with allow-once (0 cards), persists bypassPermissions, and never writes cli-config.json.
	startRaw, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"prompt": "RUN_PERM first",
	})
	if err != nil {
		t.Fatalf("session.start (default bypass): %v", err)
	}
	var startRes struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(startRaw, &startRes); err != nil {
		t.Fatal(err)
	}
	if startRes.Session.PermissionMode != proto.ModeBypass {
		t.Fatalf("new session permission_mode = %q, want %q", startRes.Session.PermissionMode, proto.ModeBypass)
	}

	srv.waitEvent(t, "perm_response", 1)
	if outcomes := srv.permOutcomes(); !slices.Equal(outcomes, []string{"allow-once"}) {
		t.Fatalf("bypass permission outcomes = %v, want [allow-once]", outcomes)
	}
	if h.askedCount() != 0 {
		t.Fatalf("bypassPermissions should auto-approve without raising cards, got %d cards", h.askedCount())
	}
	gotCLICfg, err := os.ReadFile(cliCfgPath)
	if err != nil || string(gotCLICfg) != string(origCLICfg) {
		t.Fatalf("cli-config.json modified: got %q, want %q (err=%v)", string(gotCLICfg), string(origCLICfg), err)
	}
	st := readCursorACPState(filepath.Join(cursorHome, "acp-sessions", newUUID))
	if st.PermissionMode != proto.ModeBypass {
		t.Fatalf("persisted new session state mode = %q, want %q", st.PermissionMode, proto.ModeBypass)
	}

	// 3. Resuming the existing "default" session without permission_mode preserves "default".
	resRaw, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"resume": cursorIDPrefix + savedUUID,
	})
	if err != nil {
		t.Fatalf("session.start (resume saved): %v", err)
	}
	var resSaved struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(resRaw, &resSaved); err != nil {
		t.Fatal(err)
	}
	if resSaved.Session.SessionID != cursorIDPrefix+savedUUID || resSaved.Session.PermissionMode != proto.ModeDefault {
		t.Fatalf("resumed saved session = (%q, %q), want (%q, %q)", resSaved.Session.SessionID, resSaved.Session.PermissionMode, cursorIDPrefix+savedUUID, proto.ModeDefault)
	}

	// 4. Resuming the legacy session without state file preserves "default" (never escalates to bypass).
	resLegacyRaw, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"resume": cursorIDPrefix + legacyUUID,
	})
	if err != nil {
		t.Fatalf("session.start (resume legacy): %v", err)
	}
	var resLegacy struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(resLegacyRaw, &resLegacy); err != nil {
		t.Fatal(err)
	}
	if resLegacy.Session.SessionID != cursorIDPrefix+legacyUUID || resLegacy.Session.PermissionMode != proto.ModeDefault {
		t.Fatalf("resumed legacy session = (%q, %q), want (%q, %q)", resLegacy.Session.SessionID, resLegacy.Session.PermissionMode, cursorIDPrefix+legacyUUID, proto.ModeDefault)
	}

	// 5. Updating bridge default mode applies to subsequent new sessions, while explicit permission_mode overrides it.
	h.bridge.setDefaultMode("acceptEdits")
	srv.uuid = "11111111-2222-3333-4444-555555555554"
	raw2, err := h.call("session.start", map[string]any{
		"cwd": workDir,
	})
	if err != nil {
		t.Fatalf("session.start (configured acceptEdits): %v", err)
	}
	var res2 struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(raw2, &res2); err != nil {
		t.Fatal(err)
	}
	if res2.Session.PermissionMode != "acceptEdits" {
		t.Fatalf("configured default mode = %q, want acceptEdits", res2.Session.PermissionMode)
	}

	srv.uuid = "11111111-2222-3333-4444-555555555555"
	raw3, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"permission_mode": proto.ModeDefault,
	})
	if err != nil {
		t.Fatalf("session.start (explicit default): %v", err)
	}
	var res3 struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(raw3, &res3); err != nil {
		t.Fatal(err)
	}
	if res3.Session.PermissionMode != proto.ModeDefault {
		t.Fatalf("explicit mode = %q, want %q", res3.Session.PermissionMode, proto.ModeDefault)
	}
}
