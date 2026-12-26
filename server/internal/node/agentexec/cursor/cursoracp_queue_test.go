package cursor

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCursorACPInterruptPreservesQueueAndDrainsInOrder(t *testing.T) {
	h, workDir := setupACPBridgeQueueTest(t, "11111111-2222-4333-8444-555555555555")

	raw, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"prompt":          "HOLD_UNTIL_CANCEL first",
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

	// Enqueue two follow-up prompts while busy.
	for _, msg := range []string{"second message", "third message"} {
		resRaw, err := h.call("session.send", map[string]any{
			"session_id": sid,
			"text":       msg,
		})
		if err != nil {
			t.Fatalf("session.send(%q) failed: %v", msg, err)
		}
		var sendRes struct {
			Queued bool `json:"queued"`
		}
		if err := json.Unmarshal(resRaw, &sendRes); err != nil || !sendRes.Queued {
			t.Fatalf("session.send(%q) = %s, want queued=true", msg, string(resRaw))
		}
	}

	// Verify runtime hello capabilities and visible queue on the published session row.
	h.mu.Lock()
	caps := h.helloCaps
	h.mu.Unlock()
	if !caps.QueueEdit || !caps.QueueSendNow {
		t.Fatalf("expected runtime.hello queue_edit/queue_send_now caps=true, got %+v", caps)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && slices.Equal(row.Queued, []string{"second message", "third message"})
	})

	// Interrupt the active turn: queued messages MUST survive and run in order.
	if _, err := h.call("session.interrupt", map[string]any{
		"session_id": sid,
	}); err != nil {
		t.Fatalf("session.interrupt failed: %v", err)
	}

	// Wait until both queued messages finish and the session settles with an empty queue.
	pollCursorACPCondition(t, 10*time.Second, 20*time.Millisecond, func() bool {
		row := h.findRow(sid)
		if row == nil || len(row.Queued) != 0 {
			return false
		}
		if row.Status != proto.StatusDone && row.Status != proto.StatusIdle {
			return false
		}
		items := h.fetchItems(sid)
		var replies []string
		for _, it := range items {
			if it.Role == "assistant" && it.Kind == "text" {
				replies = append(replies, it.Text)
			}
		}
		return slices.Contains(replies, "echo:second message") && slices.Contains(replies, "echo:third message")
	})

	items := h.fetchItems(sid)
	secondIdx, thirdIdx := -1, -1
	for i, it := range items {
		if it.Role == "assistant" && it.Kind == "text" {
			if it.Text == "echo:second message" {
				secondIdx = i
			}
			if it.Text == "echo:third message" {
				thirdIdx = i
			}
		}
	}
	if secondIdx < 0 || thirdIdx < 0 || secondIdx >= thirdIdx {
		t.Fatalf("queued messages did not drain in order: secondIdx=%d thirdIdx=%d items=%+v", secondIdx, thirdIdx, items)
	}
}

func TestCursorACPQueueEditDeleteReorderClearAndSendNow(t *testing.T) {
	h, workDir := setupACPBridgeQueueTest(t, "22222222-3333-4444-8555-666666666666")

	raw, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"prompt":          "HOLD_UNTIL_CANCEL initial",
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

	// Empty queue edit / send_now return nothing_queued.
	if _, err := h.call("session.queue.edit", map[string]any{
		"session_id": sid,
		"keep":       []int{},
	}); err == nil || !strings.Contains(err.Error(), "nothing") {
		t.Fatalf("empty queue.edit err = %v, want nothing_queued", err)
	}
	if _, err := h.call("session.queue.send_now", map[string]any{
		"session_id": sid,
	}); err == nil || !strings.Contains(err.Error(), "nothing") {
		t.Fatalf("empty queue.send_now err = %v, want nothing_queued", err)
	}

	// Queue three items: alpha, beta, gamma.
	for _, msg := range []string{"alpha", "beta", "gamma"} {
		if _, err := h.call("session.send", map[string]any{
			"session_id": sid,
			"text":       msg,
		}); err != nil {
			t.Fatalf("session.send(%q): %v", msg, err)
		}
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && slices.Equal(row.Queued, []string{"alpha", "beta", "gamma"})
	})

	// Out-of-range index returns queue_changed without mutating the queue.
	if _, err := h.call("session.queue.edit", map[string]any{
		"session_id": sid,
		"keep":       []int{0, 99},
	}); err == nil || !strings.Contains(err.Error(), "queue changed") {
		t.Fatalf("out-of-range queue.edit err = %v, want queue_changed", err)
	}

	// Delete "beta" and reorder to ["gamma", "alpha"] via keep=[2, 0].
	editRaw, err := h.call("session.queue.edit", map[string]any{
		"session_id": sid,
		"keep":       []int{2, 0},
	})
	if err != nil {
		t.Fatalf("session.queue.edit([2,0]): %v", err)
	}
	var editRes proto.QueueEdit
	if err := json.Unmarshal(editRaw, &editRes); err != nil {
		t.Fatalf("unmarshal editRes: %v", err)
	}
	if !slices.Equal(editRes.Queue, []string{"alpha", "beta", "gamma"}) {
		t.Fatalf("editRes.Queue = %v, want prior queue [alpha beta gamma]", editRes.Queue)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && slices.Equal(row.Queued, []string{"gamma", "alpha"})
	})

	// Explicit clear via keep=[] empties the queue.
	if _, err := h.call("session.queue.edit", map[string]any{
		"session_id": sid,
		"keep":       []int{},
	}); err != nil {
		t.Fatalf("session.queue.edit([]): %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && len(row.Queued) == 0
	})

	// Enqueue "urgent" and send_now to preempt the active HOLD_UNTIL_CANCEL turn.
	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "urgent",
	}); err != nil {
		t.Fatalf("session.send(urgent): %v", err)
	}
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		return row != nil && slices.Equal(row.Queued, []string{"urgent"})
	})

	sendNowRaw, err := h.call("session.queue.send_now", map[string]any{
		"session_id": sid,
	})
	if err != nil {
		t.Fatalf("session.queue.send_now failed: %v", err)
	}
	var sendNowRes struct {
		Sent bool `json:"sent"`
	}
	if err := json.Unmarshal(sendNowRaw, &sendNowRes); err != nil || !sendNowRes.Sent {
		t.Fatalf("session.queue.send_now = %s, want sent=true", string(sendNowRaw))
	}

	pollCursorACPCondition(t, 10*time.Second, 20*time.Millisecond, func() bool {
		row := h.findRow(sid)
		if row == nil || len(row.Queued) != 0 || (row.Status != proto.StatusDone && row.Status != proto.StatusIdle) {
			return false
		}
		for _, it := range h.fetchItems(sid) {
			if it.Role == "assistant" && it.Kind == "text" && it.Text == "echo:urgent" {
				return true
			}
		}
		return false
	})
}
