package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func readTestACPStateFile(t *testing.T, cursorHome, uuid string) cursorACPState {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(cursorHome, "acp-sessions", uuid, cursorACPStateName))
	if err != nil {
		t.Fatalf("read %s: %v", cursorACPStateName, err)
	}
	var st cursorACPState
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("unmarshal %s: %v", cursorACPStateName, err)
	}
	return st
}

// TestCursorACPModelSwitchSyncsModelEffortAndEfforts verifies model/effort/context-1m
// synchronization, persistence, and error handling inside cursorACPBridge.
func TestCursorACPModelSwitchSyncsModelEffortAndEfforts(t *testing.T) {
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	uuid := "12345678-1234-4321-8123-1234567890ab"
	srv := newFakeACPServer(t, cursorHome, "parameterized", uuid)

	h := startACPBridgeHarness(t, home, nil, nil)
	workDir := t.TempDir()

	// 1. New session with model="gemini-4-neon", effort="high".
	raw, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"model":           "gemini-4-neon",
		"effort":          "high",
		"permission_mode": proto.ModeDefault,
		"prompt":          "hello model sync",
	})
	if err != nil {
		t.Fatalf("session.start: %v", err)
	}
	var startRes struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(raw, &startRes); err != nil {
		t.Fatalf("unmarshal start: %v", err)
	}
	sid := startRes.Session.SessionID
	if startRes.Session.Model != "gemini-4-neon-high" || startRes.Session.Effort != "high" {
		t.Fatalf("start session = (%q, %q), want (gemini-4-neon-high, high)", startRes.Session.Model, startRes.Session.Effort)
	}
	srv.waitEvent(t, "session/prompt", 1)

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Model == "gemini-4-neon-high" && row.Effort == "high" &&
			slices.Equal(row.Efforts, []string{"low", "medium", "high", "xhigh"})
	})

	// 2. Switch ONLY effort to "low": canonical model MUST become "gemini-4-neon-low".
	modeRaw, err := h.call("session.modes", map[string]any{
		"session_id": sid,
		"effort":     "low",
	})
	if err != nil {
		t.Fatalf("session.modes effort=low: %v", err)
	}
	var modeRes struct {
		Model   string `json:"model"`
		Effort  string `json:"effort"`
		Changed bool   `json:"changed"`
	}
	if err := json.Unmarshal(modeRaw, &modeRes); err != nil {
		t.Fatalf("unmarshal modes: %v", err)
	}
	if modeRes.Model != "gemini-4-neon-low" || modeRes.Effort != "low" || !modeRes.Changed {
		t.Fatalf("session.modes(effort=low) reply = (%q, %q, changed=%v), want (gemini-4-neon-low, low, true)", modeRes.Model, modeRes.Effort, modeRes.Changed)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Model == "gemini-4-neon-low" && row.Effort == "low"
	})
	persisted := readTestACPStateFile(t, cursorHome, uuid)
	if persisted.Model != "gemini-4-neon-low" || persisted.Effort != "low" {
		t.Fatalf("persisted state after effort=low = (%q, %q), want (gemini-4-neon-low, low)", persisted.Model, persisted.Effort)
	}

	// 3. Switch ONLY model to "auto-smart" (no effort support): stale effort MUST clear to "".
	modeRaw, err = h.call("session.modes", map[string]any{
		"session_id": sid,
		"model":      "auto-smart",
	})
	if err != nil {
		t.Fatalf("session.modes model=auto-smart: %v", err)
	}
	modeRes = struct {
		Model   string `json:"model"`
		Effort  string `json:"effort"`
		Changed bool   `json:"changed"`
	}{}
	if err := json.Unmarshal(modeRaw, &modeRes); err != nil {
		t.Fatalf("unmarshal modes auto-smart: %v", err)
	}
	if modeRes.Model != "auto-smart" || modeRes.Effort != "" {
		t.Fatalf("session.modes(model=auto-smart) reply = (%q, %q), want (auto-smart, \"\")", modeRes.Model, modeRes.Effort)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Model == "auto-smart" && row.Effort == ""
	})

	if _, err := h.call("session.modes", map[string]any{
		"session_id": sid,
		"effort":     "high",
	}); err == nil {
		t.Fatalf("expected error when setting effort on auto-smart, got nil")
	}

	// 4. Switch ONLY model to "gemini-4-neon": must reflect ACP's actual active effort ("medium").
	modeRaw, err = h.call("session.modes", map[string]any{
		"session_id": sid,
		"model":      "gemini-4-neon",
	})
	if err != nil {
		t.Fatalf("session.modes model=gemini-4-neon: %v", err)
	}
	modeRes = struct {
		Model   string `json:"model"`
		Effort  string `json:"effort"`
		Changed bool   `json:"changed"`
	}{}
	if err := json.Unmarshal(modeRaw, &modeRes); err != nil {
		t.Fatalf("unmarshal modes gemini-4-neon: %v", err)
	}
	if modeRes.Model != "gemini-4-neon-medium" || modeRes.Effort != "medium" {
		t.Fatalf("session.modes(model=gemini-4-neon) reply = (%q, %q), want (gemini-4-neon-medium, medium)", modeRes.Model, modeRes.Effort)
	}

	// 5. Unsupported effort ("minimal") MUST error and NOT overwrite s.effort.
	if _, err := h.call("session.modes", map[string]any{
		"session_id": sid,
		"effort":     "minimal",
	}); err == nil {
		t.Fatalf("expected error for unsupported effort=minimal on gemini-4-neon, got nil")
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Model == "gemini-4-neon-medium" && row.Effort == "medium"
	})

	// 6. Toggle 1m context ON, preserve [1m] across effort-only change, and toggle [1m] back OFF.
	if _, err := h.call("session.modes", map[string]any{
		"session_id": sid,
		"model":      "gemini-4-neon-high[1m]",
	}); err != nil {
		t.Fatalf("session.modes gemini-4-neon-high[1m]: %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Model == "gemini-4-neon-high[1m]" && row.Effort == "high"
	})
	if _, err := h.call("session.modes", map[string]any{
		"session_id": sid,
		"effort":     "xhigh",
	}); err != nil {
		t.Fatalf("session.modes effort=xhigh on [1m]: %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Model == "gemini-4-neon-xhigh[1m]" && row.Effort == "xhigh"
	})
	if _, err := h.call("session.modes", map[string]any{
		"session_id": sid,
		"model":      "gemini-4-neon-high",
	}); err != nil {
		t.Fatalf("session.modes gemini-4-neon-high (1m off): %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Model == "gemini-4-neon-high" && row.Effort == "high"
	})
}

func TestCursorACPStartFailsOnRejectedModelAndNormalizesDefault(t *testing.T) {
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	uuid := "22345678-1234-4321-8123-1234567890ab"
	srv := newFakeACPServer(t, cursorHome, "parameterized", uuid)

	h := startACPBridgeHarness(t, home, nil, nil)
	workDir := t.TempDir()

	// Rejected model must return an error on session.start.
	srv.rejectModel.Store(true)
	if _, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"model":  "gemini-4-neon-high",
		"prompt": "should fail",
	}); err == nil {
		t.Fatalf("expected session.start to fail when ACP rejects model, got nil")
	}

	// model="default" must NOT pass "--model default" and must report ACP's real default ("auto-smart").
	srv.rejectModel.Store(false)
	raw, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"model":  "default",
		"prompt": "hello default",
	})
	if err != nil {
		t.Fatalf("session.start model=default: %v", err)
	}
	var startRes struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(raw, &startRes); err != nil {
		t.Fatalf("unmarshal start default: %v", err)
	}
	if startRes.Session.Model != "auto-smart" {
		t.Fatalf("session.start(model=default) model = %q, want auto-smart", startRes.Session.Model)
	}
	srv.waitEvent(t, "session/prompt", 1)
	for _, e := range srv.entries() {
		if e["event"] == "spawn" && e["model_flag"] == "default" {
			t.Fatalf("spawn must not pass --model default; trace event=%+v", e)
		}
	}
}

func TestCursorACPBridgeResumeReloadsPersistedModelAndExplicitResumeOverrides(t *testing.T) {
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	uuid := "32345678-1234-4321-8123-1234567890ab"
	srv := newFakeACPServer(t, cursorHome, "parameterized", uuid)

	h := startACPBridgeHarness(t, home, nil, nil)
	workDir := t.TempDir()

	raw, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"model":  "gemini-4-neon-high",
		"prompt": "turn 1",
	})
	if err != nil {
		t.Fatalf("session.start: %v", err)
	}
	var startRes struct {
		Session proto.Session `json:"session"`
	}
	_ = json.Unmarshal(raw, &startRes)
	sid := startRes.Session.SessionID
	srv.waitEvent(t, "session/prompt", 1)

	if _, err := h.call("session.modes", map[string]any{
		"session_id": sid,
		"model":      "gpt-5.5",
		"effort":     "xhigh",
	}); err != nil {
		t.Fatalf("session.modes gpt-5.5 xhigh: %v", err)
	}

	if _, err := h.call("session.close", map[string]any{"session_id": sid}); err != nil {
		t.Fatalf("session.close: %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row == nil || row.Status == proto.StatusOffline
	})

	// 1. Send after close: respawn must pass --model gpt-5.5-extra-high and re-apply.
	if _, err := h.call("session.send", map[string]any{"session_id": sid, "text": "turn 2"}); err != nil {
		t.Fatalf("session.send after close: %v", err)
	}
	srv.waitEvent(t, "session/prompt", 2)
	var spawnFlags []string
	for _, e := range srv.findEvents("spawn") {
		f, _ := e["model_flag"].(string)
		spawnFlags = append(spawnFlags, f)
	}
	if len(spawnFlags) < 2 || spawnFlags[1] != "gpt-5.5-extra-high" {
		t.Fatalf("second spawn model_flag = %v, want gpt-5.5-extra-high", spawnFlags)
	}

	// 2. Close, then resume with explicit new model (gemini-4-neon-low): persists and spawns with new model.
	if _, err := h.call("session.close", map[string]any{"session_id": sid}); err != nil {
		t.Fatalf("session.close 2: %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row == nil || row.Status == proto.StatusOffline
	})
	if _, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"resume": sid,
		"model":  "gemini-4-neon-low",
		"effort": "low",
		"prompt": "turn 3 resumed with new model",
	}); err != nil {
		t.Fatalf("session.start resume: %v", err)
	}
	srv.waitEvent(t, "session/prompt", 3)

	persisted := readTestACPStateFile(t, cursorHome, uuid)
	if persisted.Model != "gemini-4-neon-low" || persisted.Effort != "low" {
		t.Fatalf("persisted state after resume = (%q, %q), want (gemini-4-neon-low, low)", persisted.Model, persisted.Effort)
	}
	spawnFlags = nil
	for _, e := range srv.findEvents("spawn") {
		f, _ := e["model_flag"].(string)
		spawnFlags = append(spawnFlags, f)
	}
	if len(spawnFlags) < 3 || spawnFlags[2] != "gemini-4-neon-low" {
		t.Fatalf("resume spawn model_flag = %v, want gemini-4-neon-low", spawnFlags)
	}
}

func TestCursorACPTwoSessionsUseSeparateSubprocesses(t *testing.T) {
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	srv := newFakeACPServer(t, cursorHome, "parameterized", "random")

	h := startACPBridgeHarness(t, home, nil, nil)
	workDir := t.TempDir()

	raw1, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"model":  "gemini-4-neon-high",
		"prompt": "session one",
	})
	if err != nil {
		t.Fatalf("session.start 1: %v", err)
	}
	var res1 struct {
		Session proto.Session `json:"session"`
	}
	_ = json.Unmarshal(raw1, &res1)
	srv.waitEvent(t, "session/prompt", 1)

	raw2, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"model":  "gpt-5.5",
		"effort": "xhigh",
		"prompt": "session two",
	})
	if err != nil {
		t.Fatalf("session.start 2: %v", err)
	}
	var res2 struct {
		Session proto.Session `json:"session"`
	}
	_ = json.Unmarshal(raw2, &res2)
	srv.waitEvent(t, "session/prompt", 2)

	if res1.Session.SessionID == res2.Session.SessionID {
		t.Fatalf("expected two distinct session IDs, got identical %q", res1.Session.SessionID)
	}

	var pids []int
	for _, e := range srv.findEvents("spawn") {
		if pid, ok := e["pid"].(int); ok {
			pids = append(pids, pid)
		}
	}
	if len(pids) != 2 || pids[0] == pids[1] {
		t.Fatalf("expected 2 distinct subprocess PIDs, got %v", pids)
	}

	s1, err := h.bridge.getOrDiscoverSession(res1.Session.SessionID)
	if err != nil {
		t.Fatalf("getOrDiscoverSession 1: %v", err)
	}
	s2, err := h.bridge.getOrDiscoverSession(res2.Session.SessionID)
	if err != nil {
		t.Fatalf("getOrDiscoverSession 2: %v", err)
	}
	s1.mu.Lock()
	p1, m1, e1 := s1.proc, s1.model, s1.effort
	s1.mu.Unlock()
	s2.mu.Lock()
	p2, m2, e2 := s2.proc, s2.model, s2.effort
	s2.mu.Unlock()
	if p1 == nil || p2 == nil || p1 == p2 || !p1.Alive() || !p2.Alive() {
		t.Fatalf("expected two distinct alive subprocesses, got p1=%v p2=%v", p1, p2)
	}
	if m1 != "gemini-4-neon-high" || e1 != "high" {
		t.Fatalf("session 1 = (%q, %q), want (gemini-4-neon-high, high)", m1, e1)
	}
	if m2 != "gpt-5.5-extra-high" || e2 != "xhigh" {
		t.Fatalf("session 2 = (%q, %q), want (gpt-5.5-extra-high, xhigh)", m2, e2)
	}

	// Switching session 1's effort must not disturb session 2.
	if _, err := h.call("session.modes", map[string]any{
		"session_id": res1.Session.SessionID,
		"effort":     "low",
	}); err != nil {
		t.Fatalf("session.modes session 1: %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row1 := h.findRow(res1.Session.SessionID)
		row2 := h.findRow(res2.Session.SessionID)
		return row1 != nil && row1.Model == "gemini-4-neon-low" && row1.Effort == "low" &&
			row2 != nil && row2.Model == "gpt-5.5-extra-high" && row2.Effort == "xhigh"
	})
}
