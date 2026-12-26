package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func setupACPBridgeQueueTest(t *testing.T, uuid string) (*acpBridgeHarness, string) {
	t.Helper()
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	if err := os.MkdirAll(cursorHome, 0o755); err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	newFakeACPServer(t, cursorHome, "normal", uuid)
	h := startACPBridgeHarness(t, home, nil, nil)
	return h, workDir
}

func TestCursorACPPromptErrorsSurfaceErrorItemAndStopCause(t *testing.T) {
	h, workDir := setupACPBridgeQueueTest(t, "44444444-5555-4666-8777-888888888888")

	// 1. Start with a usage-limit failing prompt -> must surface error item + usage_limit kind/code/stop_cause.
	raw, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"prompt":          "FAIL_USAGE_LIMIT",
		"permission_mode": proto.ModeBypass,
	})
	if err != nil {
		t.Fatalf("session.start failed: %v", err)
	}
	var startRes struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(raw, &startRes); err != nil {
		t.Fatalf("unmarshal start: %v", err)
	}
	sid := startRes.Session.SessionID

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Status == proto.StatusIdle &&
			row.TurnErrorKind == proto.TurnErrorUsageLimit &&
			row.TurnErrorCode == proto.TurnErrorRateLimited &&
			row.Capabilities != nil && row.Capabilities.StopCause == proto.StopUsageLimit
	})
	row := h.findRow(sid)
	if !strings.Contains(row.TurnError, "usage limit") {
		t.Fatalf("usage-limit TurnError = %q, want substring 'usage limit'", row.TurnError)
	}
	hasErrItem := false
	for _, it := range h.fetchItems(sid) {
		if it.Role == "assistant" && it.Kind == "text" && it.IsError && strings.Contains(it.Text, "usage limit") {
			hasErrItem = true
		}
	}
	if !hasErrItem {
		t.Fatalf("expected user-visible assistant error item for usage limit failure")
	}

	// 2. Transient API error -> TurnErrorTransient + StopTransientError + visible error item.
	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "FAIL_TRANSIENT",
	}); err != nil {
		t.Fatalf("session.send(FAIL_TRANSIENT): %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Status == proto.StatusIdle &&
			row.TurnErrorKind == proto.TurnErrorTransient &&
			row.Capabilities != nil && row.Capabilities.StopCause == proto.StopTransientError
	})
	hasTransientItem := false
	for _, it := range h.fetchItems(sid) {
		if it.Role == "assistant" && it.Kind == "text" && it.IsError && strings.Contains(it.Text, "503 Service Unavailable") {
			hasTransientItem = true
		}
	}
	if !hasTransientItem {
		t.Fatalf("expected user-visible assistant error item for transient 503 failure")
	}

	// 3. Auth error -> TurnErrorUser + TurnErrorNotLoggedIn.
	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "FAIL_AUTH",
	}); err != nil {
		t.Fatalf("session.send(FAIL_AUTH): %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Status == proto.StatusIdle &&
			row.TurnErrorKind == proto.TurnErrorUser &&
			row.TurnErrorCode == proto.TurnErrorNotLoggedIn
	})

	// 4. Subsequent successful turn clears prior TurnError and StopCause.
	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "recover cleanly",
	}); err != nil {
		t.Fatalf("session.send(recover): %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Status == proto.StatusDone &&
			row.TurnError == "" && row.TurnErrorKind == "" && row.TurnErrorCode == "" &&
			(row.Capabilities == nil || row.Capabilities.StopCause == proto.StopUnknown)
	})
}

func TestCursorACPUserCancelReportsStopUserWithoutErrorItem(t *testing.T) {
	h, workDir := setupACPBridgeQueueTest(t, "55555555-6666-4777-8888-999999999999")

	raw, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"prompt":          "HOLD_UNTIL_CANCEL solo",
		"permission_mode": proto.ModeBypass,
	})
	if err != nil {
		t.Fatalf("session.start failed: %v", err)
	}
	var startRes struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(raw, &startRes); err != nil {
		t.Fatalf("unmarshal start: %v", err)
	}
	sid := startRes.Session.SessionID

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Status == proto.StatusWorking
	})

	if _, err := h.call("session.interrupt", map[string]any{
		"session_id": sid,
	}); err != nil {
		t.Fatalf("session.interrupt failed: %v", err)
	}

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && row.Status == proto.StatusIdle &&
			row.TurnError == "" && row.TurnErrorKind == proto.TurnErrorStopped &&
			row.Capabilities != nil && row.Capabilities.StopCause == proto.StopUser
	})
	for _, it := range h.fetchItems(sid) {
		if it.IsError {
			t.Fatalf("user cancel must not append an error item, got %+v", it)
		}
	}
}
