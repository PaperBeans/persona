package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func assertBridgePersonaMCPServerEntry(t *testing.T, entry map[string]any, wantBin, wantHome, wantSessionID string) {
	t.Helper()
	rawServers, err := json.Marshal(entry["mcpServers"])
	if err != nil {
		t.Fatalf("marshal mcpServers: %v", err)
	}
	var servers []map[string]any
	if err := json.Unmarshal(rawServers, &servers); err != nil || len(servers) == 0 {
		t.Fatalf("mcpServers missing or empty in %s trace: %#v", entry["event"], entry["mcpServers"])
	}
	var persona map[string]any
	for _, m := range servers {
		if m["name"] == "persona" {
			persona = m
			break
		}
	}
	if persona == nil {
		t.Fatalf("mcpServers missing 'persona' entry: %#v", servers)
	}
	if got, _ := persona["command"].(string); got != wantBin {
		t.Fatalf("persona mcpServers.command = %q, want %q", got, wantBin)
	}
	argsRaw, _ := persona["args"].([]any)
	if len(argsRaw) != 1 || argsRaw[0] != "mcp" {
		t.Fatalf("persona mcpServers.args = %#v, want [\"mcp\"]", argsRaw)
	}
	envMap := map[string]string{}
	if envList, ok := persona["env"].([]any); ok {
		for _, item := range envList {
			em, _ := item.(map[string]any)
			k, _ := em["name"].(string)
			v, _ := em["value"].(string)
			if k != "" {
				envMap[k] = v
			}
		}
	}
	if envMap["PERSONA_HOME"] != wantHome {
		t.Fatalf("persona mcpServers env PERSONA_HOME = %q, want %q (all=%#v)", envMap["PERSONA_HOME"], wantHome, envMap)
	}
	if wantSessionID != "" && envMap["PERSONA_SESSION_ID"] != wantSessionID {
		t.Fatalf("persona mcpServers env PERSONA_SESSION_ID = %q, want %q (all=%#v)", envMap["PERSONA_SESSION_ID"], wantSessionID, envMap)
	}
}

// TestCursorACPBridgeInjectsPersonaMCPServersAndPublishesSessionPIDs verifies the pure bridge
// contract for Persona stdio MCP server injection on session/new and session/load, plus live
// runtime.session_pids publication and eviction on close without requiring a *Node.
func TestCursorACPBridgeInjectsPersonaMCPServersAndPublishesSessionPIDs(t *testing.T) {
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	if err := os.MkdirAll(cursorHome, 0o755); err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nodeDir := filepath.Join(t.TempDir(), ".persona")
	nodeBin := "/usr/local/bin/personad-test"

	srv := newFakeACPServer(t, cursorHome, "normal", "aaaaaaaa-1111-4222-8333-444444444444")
	h := startACPBridgeHarness(t, home, nil, func(b *cursorACPBridge) {
		b.nodeInfo = func() (string, string) { return nodeBin, nodeDir }
	})

	// 1. Start a new Cursor ACP session.
	rawRes, err := h.call("session.start", map[string]any{
		"cwd":    workDir,
		"prompt": "hello mcp",
	})
	if err != nil {
		t.Fatalf("session.start: %v", err)
	}
	var started struct {
		Session struct {
			SessionID string `json:"session_id"`
		} `json:"session"`
	}
	_ = json.Unmarshal(rawRes, &started)
	sid := started.Session.SessionID
	if !strings.HasPrefix(sid, cursorIDPrefix) {
		t.Fatalf("unexpected sid %q (raw=%s)", sid, string(rawRes))
	}

	srv.waitEvent(t, "session/new", 1)
	newEntries := srv.findEvents("session/new")
	assertBridgePersonaMCPServerEntry(t, newEntries[0], nodeBin, nodeDir, "")
	if got, _ := newEntries[0]["persona_home"].(string); got != nodeDir {
		t.Fatalf("cursor-agent acp child PERSONA_HOME = %q, want %q", got, nodeDir)
	}
	workerPID1 := newEntries[0]["pid"].(int)
	if workerPID1 <= 1 {
		t.Fatalf("invalid workerPID1 %d", workerPID1)
	}

	// 2. runtime.session_pids registers workerPID1 -> sid.
	pollCursorACPCondition(t, 3*time.Second, 15*time.Millisecond, func() bool {
		got, ok := h.pidSession(workerPID1)
		return ok && got == sid
	})

	// 3. Close the session -> workerPID1 is evicted from runtime.session_pids.
	if _, err := h.call("session.close", map[string]any{"session_id": sid}); err != nil {
		t.Fatalf("session.close: %v", err)
	}
	pollCursorACPCondition(t, 3*time.Second, 15*time.Millisecond, func() bool {
		_, ok := h.pidSession(workerPID1)
		return !ok
	})

	// 4. Send a follow-up message to trigger session/load -> mcpServers + PERSONA_SESSION_ID + new workerPID2.
	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "resume after close",
	}); err != nil {
		t.Fatalf("session.send: %v", err)
	}
	srv.waitEvent(t, "session/load", 1)
	loadEntries := srv.findEvents("session/load")
	assertBridgePersonaMCPServerEntry(t, loadEntries[0], nodeBin, nodeDir, sid)
	if got, _ := loadEntries[0]["persona_session_id"].(string); got != sid {
		t.Fatalf("cursor-agent acp resumed child PERSONA_SESSION_ID = %q, want %q", got, sid)
	}
	workerPID2 := loadEntries[0]["pid"].(int)
	if workerPID2 <= 1 || workerPID2 == workerPID1 {
		t.Fatalf("unexpected workerPID2=%d (workerPID1=%d)", workerPID2, workerPID1)
	}
	pollCursorACPCondition(t, 3*time.Second, 15*time.Millisecond, func() bool {
		got, ok := h.pidSession(workerPID2)
		return ok && got == sid
	})
}
