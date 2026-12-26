package cursor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type fakeACPState struct {
	UUID    string           `json:"uuid"`
	Cwd     string           `json:"cwd"`
	Model   string           `json:"model"`
	Mode    string           `json:"mode"`
	Effort  string           `json:"effort"`
	Context string           `json:"context"`
	History []map[string]any `json:"history"`
}

type fakeACPServerConfig struct {
	cursorHome  string
	scenario    string
	uuid        string
	rejectModel atomic.Bool

	mu      sync.Mutex
	trace   []map[string]any
	nextPID atomic.Int64
	wg      sync.WaitGroup
}

func newFakeACPServer(t *testing.T, cursorHome, scenario, uuid string) *fakeACPServerConfig {
	t.Helper()
	cfg := &fakeACPServerConfig{
		cursorHome: cursorHome,
		scenario:   scenario,
		uuid:       uuid,
	}
	cfg.nextPID.Store(900000)
	prev := openCursorACPTransport
	openCursorACPTransport = cfg.open
	t.Cleanup(func() {
		openCursorACPTransport = prev
		cfg.wg.Wait()
	})
	return cfg
}

func (c *fakeACPServerConfig) record(entry map[string]any) {
	c.mu.Lock()
	c.trace = append(c.trace, entry)
	c.mu.Unlock()
}

func (c *fakeACPServerConfig) entries() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.trace)
}

func (c *fakeACPServerConfig) countEvent(event string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, e := range c.trace {
		if e["event"] == event {
			n++
		}
	}
	return n
}

func (c *fakeACPServerConfig) findEvents(event string) []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, e := range c.trace {
		if e["event"] == event {
			out = append(out, e)
		}
	}
	return out
}

func (c *fakeACPServerConfig) waitEvent(t *testing.T, event string, minCount int) []map[string]any {
	t.Helper()
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		return c.countEvent(event) >= minCount
	})
	return c.entries()
}

func (c *fakeACPServerConfig) permOutcomes() []string {
	var out []string
	for _, e := range c.findEvents("perm_response") {
		raw, _ := json.Marshal(e["result"])
		var res struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		if json.Unmarshal(raw, &res) == nil {
			if res.Outcome.OptionID != "" {
				out = append(out, res.Outcome.OptionID)
			} else if res.Outcome.Outcome != "" {
				out = append(out, res.Outcome.Outcome)
			}
		}
	}
	return out
}

func (c *fakeACPServerConfig) open(ctx context.Context, cwd, model string, extraEnv map[string]string) (cursorACPTransport, error) {
	envMap := map[string]string{}
	for _, kv := range cursorACPEnvWithExtras(nil, extraEnv) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	pid := int(c.nextPID.Add(1))
	c.record(map[string]any{
		"event":          "spawn",
		"pid":            pid,
		"cwd":            cwd,
		"model_flag":     model,
		"herdr_pane_id":  envMap["HERDR_PANE_ID"],
		"hc_terminal_id": envMap["HC_TERMINAL_ID"],
		"tmux_pane":      envMap["TMUX_PANE"],
	})

	srvInR, cliInW := io.Pipe()
	cliOutR, srvOutW := io.Pipe()
	done := make(chan struct{})
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	stopPipes := func() {
		stopOnce.Do(func() {
			close(stopCh)
			_ = srvInR.Close()
			_ = cliInW.Close()
			_ = srvOutW.Close()
		})
	}

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer close(done)
		defer stopPipes()
		c.serve(ctx, stopCh, pid, model, envMap, srvInR, srvOutW)
	}()

	return cursorACPTransport{
		stdin:  cliInW,
		stdout: cliOutR,
		stderr: bytes.NewReader(nil),
		pid:    pid,
		wait: func() error {
			<-done
			return nil
		},
		stop: func(_ bool) {
			stopPipes()
		},
	}, nil
}

func (c *fakeACPServerConfig) serve(ctx context.Context, stopCh <-chan struct{}, pid int, startupModel string, envMap map[string]string, in io.Reader, out io.Writer) {
	enc := json.NewEncoder(out)
	var writeMu sync.Mutex
	send := func(v any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = enc.Encode(v)
	}

	pendingServerReq := make(map[int64]chan acpRPCMessage)
	var pendingMu sync.Mutex
	var nextSrvID int64 = 100

	callClient := func(method string, params any) acpRPCMessage {
		pendingMu.Lock()
		nextSrvID++
		id := nextSrvID
		ch := make(chan acpRPCMessage, 1)
		pendingServerReq[id] = ch
		pendingMu.Unlock()
		send(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		select {
		case msg := <-ch:
			return msg
		case <-stopCh:
			return acpRPCMessage{}
		case <-ctx.Done():
			return acpRPCMessage{}
		}
	}

	var curSession *fakeACPState
	var sessionMu sync.Mutex
	var parameterizedPicker bool

	buildParamConfigOptions := func(st *fakeACPState) []map[string]any {
		curModel := st.Model
		if curModel == "" {
			curModel = "auto-smart"
		}
		opts := []map[string]any{
			{
				"id": "mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": st.Mode,
				"options": []map[string]any{
					{"value": "agent", "name": "Agent"},
					{"value": "plan", "name": "Plan"},
				},
			},
			{
				"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": curModel,
				"options": []map[string]any{
					{"value": "auto-smart", "name": "Auto"},
					{"value": "gemini-4-neon", "name": "Gemini 4 Neon"},
					{"value": "gpt-5.3-codex", "name": "Codex 5.3"},
					{"value": "gpt-5.5", "name": "GPT-5.5"},
				},
			},
		}
		switch curModel {
		case "gemini-4-neon":
			eff := st.Effort
			if eff == "" {
				eff = "medium"
			}
			ctxVal := st.Context
			if ctxVal == "" {
				ctxVal = "300k"
			}
			opts = append(opts,
				map[string]any{
					"id": "context", "name": "Context", "category": "model_config", "type": "select", "currentValue": ctxVal,
					"options": []map[string]any{{"value": "300k", "name": "300k"}, {"value": "1m", "name": "1m"}},
				},
				map[string]any{
					"id": "reasoning_effort", "name": "Reasoning Effort", "category": "thought_level", "type": "select", "currentValue": eff,
					"options": []map[string]any{
						{"value": "low", "name": "Low"},
						{"value": "medium", "name": "Medium"},
						{"value": "high", "name": "High"},
						{"value": "xhigh", "name": "Extra High"},
					},
				},
			)
		case "gpt-5.3-codex", "gpt-5.5":
			eff := st.Effort
			if eff == "" {
				eff = "medium"
			}
			opts = append(opts,
				map[string]any{
					"id": "reasoning", "name": "Reasoning", "category": "thought_level", "type": "select", "currentValue": eff,
					"options": []map[string]any{
						{"value": "low", "name": "Low"},
						{"value": "medium", "name": "Medium"},
						{"value": "high", "name": "High"},
						{"value": "extra-high", "name": "Extra High"},
					},
				},
			)
		}
		return opts
	}

	saveSession := func(st *fakeACPState) {
		if c.cursorHome == "" || st == nil || st.UUID == "" {
			return
		}
		dir := filepath.Join(c.cursorHome, "acp-sessions", st.UUID)
		_ = os.MkdirAll(dir, 0o755)
		meta, _ := json.Marshal(cursorACPMeta{SchemaVersion: 1, Cwd: st.Cwd, Title: "Fake ACP Chat"})
		_ = os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o600)
		raw, _ := json.Marshal(st)
		_ = os.WriteFile(filepath.Join(dir, "store.db"), raw, 0o600)
	}

	loadSession := func(uuid string) *fakeACPState {
		if c.cursorHome == "" {
			return nil
		}
		raw, err := os.ReadFile(filepath.Join(c.cursorHome, "acp-sessions", uuid, "store.db"))
		if err != nil {
			return nil
		}
		var st fakeACPState
		if json.Unmarshal(raw, &st) != nil {
			return nil
		}
		return &st
	}

	cancelCh := make(chan struct{}, 16)
	var reqWG sync.WaitGroup
	defer reqWG.Wait()

	handleClientRequest := func(msg acpRPCMessage) {
		replyOK := func(res any) {
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": res})
		}
		replyErr := func(code int, message string) {
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": code, "message": message}})
		}

		switch msg.Method {
		case "initialize":
			var p map[string]any
			_ = json.Unmarshal(msg.Params, &p)
			if caps, _ := p["clientCapabilities"].(map[string]any); caps != nil {
				if meta, _ := caps["_meta"].(map[string]any); meta != nil {
					if v, _ := meta["parameterizedModelPicker"].(bool); v {
						sessionMu.Lock()
						parameterizedPicker = true
						sessionMu.Unlock()
					}
				}
			}
			sessionMu.Lock()
			pp := parameterizedPicker
			sessionMu.Unlock()
			c.record(map[string]any{"event": "initialize", "params": p, "parameterized": pp})
			replyOK(map[string]any{
				"protocolVersion": 1,
				"agentInfo":       map[string]any{"name": "cursor-agent-fake", "version": "1.0.0"},
				"agentCapabilities": map[string]any{
					"loadSession":        true,
					"promptCapabilities": map[string]any{"image": true},
				},
			})

		case "session/new":
			if c.scenario == "auth_required" {
				replyErr(-32000, "Authentication required. Please run 'cursor-agent login' first.")
				return
			}
			var p struct {
				Cwd        string           `json:"cwd"`
				MCPServers []map[string]any `json:"mcpServers"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			c.record(map[string]any{
				"event":        "session/new",
				"cwd":          p.Cwd,
				"pid":          pid,
				"persona_home": envMap["PERSONA_HOME"],
				"mcpServers":   p.MCPServers,
			})
			uuid := "11111111-2222-4333-8444-555555555555"
			if c.uuid == "random" {
				ns := uint64(time.Now().UnixNano())
				uuid = fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x",
					uint32(pid), uint16(ns>>32), uint16(ns>>20)&0x0fff, uint16(ns>>8)&0x0fff, ns&0xffffffffffff)
			} else if c.uuid != "" {
				uuid = c.uuid
			}
			initModel := startupModel
			initEffort := "medium"
			if c.scenario == "parameterized" {
				initModel = "auto-smart"
				initEffort = "low"
			}
			st := &fakeACPState{
				UUID:   uuid,
				Cwd:    p.Cwd,
				Model:  initModel,
				Mode:   "agent",
				Effort: initEffort,
			}
			sessionMu.Lock()
			curSession = st
			pp := parameterizedPicker
			sessionMu.Unlock()
			saveSession(st)
			send(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": uuid,
					"update": map[string]any{
						"sessionUpdate":     "available_commands_update",
						"availableCommands": []map[string]any{{"name": "skill-1", "description": "noise"}},
					},
				},
			})
			if c.scenario == "parameterized" && pp {
				replyOK(map[string]any{
					"sessionId":     uuid,
					"modes":         map[string]any{"currentModeId": "agent"},
					"models":        map[string]any{"currentModelId": st.Model},
					"configOptions": buildParamConfigOptions(st),
				})
				return
			}
			replyOK(map[string]any{
				"sessionId": uuid,
				"modes":     map[string]any{"currentModeId": "agent"},
				"models":    map[string]any{"currentModelId": st.Model},
				"configOptions": []map[string]any{
					{
						"id":           "reasoning_effort",
						"name":         "Reasoning Effort",
						"category":     "thought_level",
						"type":         "select",
						"currentValue": "medium",
						"options": []map[string]any{
							{"value": "low", "name": "Low"},
							{"value": "medium", "name": "Medium"},
							{"value": "high", "name": "High"},
						},
					},
				},
			})

		case "session/load":
			if c.scenario == "auth_required" {
				replyErr(-32000, "Authentication required. Please run 'cursor-agent login' first.")
				return
			}
			var p struct {
				SessionID  string           `json:"sessionId"`
				Cwd        string           `json:"cwd"`
				MCPServers []map[string]any `json:"mcpServers"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			st := loadSession(p.SessionID)
			if st == nil {
				st = &fakeACPState{UUID: p.SessionID, Cwd: p.Cwd, Mode: "agent"}
			}
			if c.scenario == "parameterized" {
				st.Model = "auto-smart"
				st.Effort = "low"
			}
			sessionMu.Lock()
			curSession = st
			pp := parameterizedPicker
			sessionMu.Unlock()
			c.record(map[string]any{
				"event":              "session/load",
				"sessionId":          p.SessionID,
				"pid":                pid,
				"persona_home":       envMap["PERSONA_HOME"],
				"persona_session_id": envMap["PERSONA_SESSION_ID"],
				"mcpServers":         p.MCPServers,
			})
			for _, ev := range st.History {
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update":    ev,
					},
				})
			}
			loadResp := map[string]any{
				"modes":  map[string]any{"currentModeId": st.Mode},
				"models": map[string]any{"currentModelId": st.Model},
			}
			if c.scenario == "parameterized" && pp {
				loadResp["configOptions"] = buildParamConfigOptions(st)
			}
			replyOK(loadResp)

		case "session/set_mode":
			var p struct {
				SessionID string `json:"sessionId"`
				ModeID    string `json:"modeId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			c.record(map[string]any{"event": "session/set_mode", "modeId": p.ModeID})
			sessionMu.Lock()
			if curSession != nil {
				curSession.Mode = p.ModeID
				saveSession(curSession)
			}
			sessionMu.Unlock()
			replyOK(map[string]any{})

		case "session/set_model":
			var p struct {
				SessionID string `json:"sessionId"`
				ModelID   string `json:"modelId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			c.record(map[string]any{"event": "session/set_model", "modelId": p.ModelID})
			sessionMu.Lock()
			if curSession != nil {
				curSession.Model = p.ModelID
				saveSession(curSession)
			}
			sessionMu.Unlock()
			replyOK(map[string]any{})

		case "session/set_config_option":
			var p struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			c.record(map[string]any{"event": "session/set_config_option", "configId": p.ConfigID, "value": p.Value})
			if p.ConfigID == "model" && c.rejectModel.Load() {
				replyErr(-32602, "rejected model "+p.Value)
				return
			}
			sessionMu.Lock()
			var respOpts any = []any{}
			if curSession != nil {
				switch p.ConfigID {
				case "model":
					curSession.Model = p.Value
					curSession.Context = ""
					if p.Value == "auto-smart" {
						curSession.Effort = ""
					} else {
						curSession.Effort = "medium"
					}
				case "context":
					curSession.Context = p.Value
				default:
					curSession.Effort = p.Value
				}
				saveSession(curSession)
				if c.scenario == "parameterized" && parameterizedPicker {
					respOpts = buildParamConfigOptions(curSession)
				}
			}
			sessionMu.Unlock()
			replyOK(map[string]any{"configOptions": respOpts})

		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					Data     string `json:"data"`
					MimeType string `json:"mimeType"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			var text string
			var imgBlocks []map[string]any
			for _, b := range p.Prompt {
				if b.Type == "text" {
					text += b.Text
				} else if b.Type == "image" && b.Data != "" {
					mime := b.MimeType
					if mime == "" {
						mime = "image/png"
					}
					imgBlocks = append(imgBlocks, map[string]any{
						"type":     "image",
						"data":     b.Data,
						"mimeType": mime,
					})
				}
			}
			c.record(map[string]any{"event": "session/prompt", "text": text, "images": len(imgBlocks)})
			sessionMu.Lock()
			st := curSession
			if st != nil {
				if text != "" {
					st.History = append(st.History, map[string]any{
						"sessionUpdate": "user_message_chunk",
						"content":       map[string]any{"type": "text", "text": text},
					})
				}
				for _, ib := range imgBlocks {
					st.History = append(st.History, map[string]any{
						"sessionUpdate": "user_message_chunk",
						"content":       ib,
					})
				}
			}
			sessionMu.Unlock()

			if i := strings.LastIndex(text, "</persona-acp-interrupted>"); i >= 0 {
				text = strings.TrimSpace(text[i+len("</persona-acp-interrupted>"):])
			}

			switch {
			case strings.Contains(text, "RUN_PERM"):
				cmd := "npm run build"
				if strings.Contains(text, "second") {
					cmd = "npm test"
				}
				callID := "call-bash\nwith-newline"
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    callID,
							"title":         "`" + cmd + "`",
							"kind":          "execute",
							"status":        "pending",
							"rawInput":      map[string]any{"command": cmd},
						},
					},
				})
				permResp := callClient("session/request_permission", map[string]any{
					"sessionId": p.SessionID,
					"toolCall": map[string]any{
						"toolCallId": callID,
						"title":      "`npm`",
						"kind":       "execute",
						"status":     "pending",
					},
					"options": []map[string]any{
						{"optionId": "allow-once", "name": "Allow Once", "kind": "allow_once"},
						{"optionId": "allow-always", "name": "Allow Always", "kind": "allow_always"},
						{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
					},
				})
				c.record(map[string]any{"event": "perm_response", "result": permResp.Result})
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    callID,
							"status":        "completed",
							"rawOutput":     map[string]any{"stdout": "M file.go"},
						},
					},
				})
				chunk := map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "perm-done"},
				}
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": chunk}})
				sessionMu.Lock()
				if st != nil {
					st.History = append(st.History, chunk)
				}
				sessionMu.Unlock()

			case strings.Contains(text, "HOLD_UNTIL_CANCEL"):
				select {
				case <-cancelCh:
				case <-stopCh:
				case <-ctx.Done():
				case <-time.After(10 * time.Second):
				}
				sessionMu.Lock()
				saveSession(st)
				sessionMu.Unlock()
				replyOK(map[string]any{"stopReason": "cancelled"})
				return

			case strings.Contains(text, "FAIL_USAGE_LIMIT"):
				sessionMu.Lock()
				saveSession(st)
				sessionMu.Unlock()
				replyErr(-32000, "429 Too Many Requests: You've hit your usage limit.")
				return

			case strings.Contains(text, "FAIL_TRANSIENT"):
				sessionMu.Lock()
				saveSession(st)
				sessionMu.Unlock()
				replyErr(-32000, "upstream 503 Service Unavailable")
				return

			case strings.Contains(text, "FAIL_AUTH"):
				sessionMu.Lock()
				saveSession(st)
				sessionMu.Unlock()
				replyErr(-32000, "Authentication required. Please run 'cursor-agent login' first.")
				return

			default:
				replyText := "echo:" + text
				chunk := map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": replyText},
				}
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": chunk}})
				sessionMu.Lock()
				if st != nil {
					st.History = append(st.History, chunk)
				}
				sessionMu.Unlock()
			}

			sessionMu.Lock()
			saveSession(st)
			sessionMu.Unlock()
			replyOK(map[string]any{"stopReason": "end_turn"})
		}
	}

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg acpRPCMessage
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if msg.Method != "" && len(msg.ID) > 0 && string(msg.ID) != "null" {
			reqWG.Add(1)
			go func(m acpRPCMessage) {
				defer reqWG.Done()
				handleClientRequest(m)
			}(msg)
			continue
		}
		if msg.Method == "session/cancel" {
			c.record(map[string]any{"event": "session/cancel"})
			select {
			case cancelCh <- struct{}{}:
			default:
			}
			continue
		}
		if len(msg.ID) > 0 {
			var id int64
			if json.Unmarshal(msg.ID, &id) == nil {
				pendingMu.Lock()
				ch := pendingServerReq[id]
				delete(pendingServerReq, id)
				pendingMu.Unlock()
				if ch != nil {
					ch <- msg
				}
			}
		}
	}
}

type acpBridgeNotify struct {
	Method string
	Params json.RawMessage
}

type acpBridgeHelloCaps struct {
	Modes        bool `json:"modes"`
	QueueEdit    bool `json:"queue_edit"`
	QueueSendNow bool `json:"queue_send_now"`
}

type acpBridgeHarness struct {
	t      *testing.T
	bridge *cursorACPBridge
	host   *rpc.Peer
	home   string

	mu        sync.Mutex
	helloCaps acpBridgeHelloCaps
	sessions  []proto.Session
	pids      map[int]string
	asked     []proto.Interaction
	notifies  []acpBridgeNotify
	stop      func()
}

func startACPBridgeHarness(t *testing.T, home string, onAsk func(proto.Interaction) proto.Resolution, setup func(*cursorACPBridge)) *acpBridgeHarness {
	t.Helper()
	t.Cleanup(setCursorACPExternalOpen(func(string, int) (int, bool) { return 0, false }))
	hostEnd, bridgeEnd := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())

	h := &acpBridgeHarness{
		t:    t,
		home: home,
		pids: map[int]string{},
	}

	hostPeer := rpc.New("host", hostEnd)
	helloDone := make(chan struct{}, 1)
	hostPeer.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "runtime.hello":
			var p struct {
				Caps acpBridgeHelloCaps `json:"caps"`
			}
			if json.Unmarshal(params, &p) == nil {
				h.mu.Lock()
				h.helloCaps = p.Caps
				h.mu.Unlock()
			}
			select {
			case helloDone <- struct{}{}:
			default:
			}
			return map[string]any{"hub": true}, nil
		case "interaction.create":
			var wrap struct {
				Interaction proto.Interaction `json:"interaction"`
			}
			if err := json.Unmarshal(params, &wrap); err != nil {
				return nil, err
			}
			ix := wrap.Interaction
			h.mu.Lock()
			h.asked = append(h.asked, ix)
			h.mu.Unlock()
			if onAsk != nil {
				return onAsk(ix), nil
			}
			return proto.Resolution{Dismiss: true}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	}
	hostPeer.OnEvent = func(method string, params json.RawMessage) {
		h.mu.Lock()
		h.notifies = append(h.notifies, acpBridgeNotify{Method: method, Params: slices.Clone(params)})
		switch method {
		case "runtime.sessions":
			var p struct {
				Sessions []proto.Session `json:"sessions"`
			}
			if json.Unmarshal(params, &p) == nil {
				h.sessions = p.Sessions
			}
		case "runtime.session_pids":
			var p struct {
				PIDs map[string]int `json:"pids"`
			}
			if json.Unmarshal(params, &p) == nil {
				byPID := make(map[int]string, len(p.PIDs))
				for sid, pid := range p.PIDs {
					byPID[pid] = sid
				}
				h.pids = byPID
			}
		}
		h.mu.Unlock()
	}

	bridge := newCursorACPBridge(home, bridgeEnd, func(string, ...any) {})
	if setup != nil {
		setup(bridge)
	}
	h.bridge = bridge
	h.host = hostPeer

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = hostPeer.Serve(ctx, hostEnd)
	}()
	go func() {
		defer wg.Done()
		_ = bridge.run(ctx, "test")
	}()

	var stopOnce sync.Once
	h.stop = func() {
		stopOnce.Do(func() {
			cancel()
			_ = hostEnd.Close()
			_ = bridgeEnd.Close()
			wg.Wait()
		})
	}
	t.Cleanup(h.stop)

	select {
	case <-helloDone:
	case <-time.After(5 * time.Second):
		t.Fatal("cursorACPBridge did not send runtime.hello")
	}
	return h
}

func (h *acpBridgeHarness) call(method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out json.RawMessage
	err := h.host.Call(ctx, method, params, &out)
	return out, err
}

func (h *acpBridgeHarness) findRow(sid string) *proto.Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.sessions {
		if h.sessions[i].SessionID == sid {
			cp := h.sessions[i]
			return &cp
		}
	}
	return nil
}

func (h *acpBridgeHarness) mustRow(sid string) proto.Session {
	h.t.Helper()
	row := h.findRow(sid)
	if row == nil {
		h.t.Fatalf("session %q not found in published runtime.sessions", sid)
	}
	return *row
}

func (h *acpBridgeHarness) fetchItems(sid string) []proto.Item {
	h.t.Helper()
	raw, err := h.call("session.items", map[string]any{"session_id": sid})
	if err != nil {
		h.t.Fatalf("session.items(%s) failed: %v", sid, err)
	}
	var res struct {
		Items []proto.Item `json:"items"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		h.t.Fatalf("unmarshal session.items: %v", err)
	}
	return res.Items
}

func (h *acpBridgeHarness) fetchInfo(sid string) map[string]any {
	h.t.Helper()
	raw, err := h.call("session.info", map[string]any{"session_id": sid})
	if err != nil {
		h.t.Fatalf("session.info(%s) failed: %v", sid, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		h.t.Fatalf("unmarshal session.info: %v", err)
	}
	return out
}

func (h *acpBridgeHarness) askedCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.asked)
}

func (h *acpBridgeHarness) getNotifies() []acpBridgeNotify {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.notifies)
}

func (h *acpBridgeHarness) pidSession(pid int) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sid, ok := h.pids[pid]
	return sid, ok
}
