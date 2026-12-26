package node

import (
	"time"

	"github.com/nwverse/persona/server/internal/node/agentexec/agy"
)

type agyCompactionCursor = agy.CompactionCursor

func localAgyCompactionRuntime(h *runtimeConn) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	agent := h.hello.Agent
	if agent == "" {
		agent = h.hello.Runtime
	}
	return agent == agyAgent && h.daemon == "" && !h.hello.Caps.RemoteAgent && h.hello.Runtime != agyDesktopRuntimeID && h.hello.Runtime != agyRemoteRuntimeID
}

func (n *Node) refreshAgyCompactions(id string, assistant bool, pass *codexListPass) {
	if n.state == nil {
		return
	}
	st, ok := n.state.get(id)
	if !ok || !agy.CompactionSessionEligible(st.RemoteAgent, assistant, st.RuntimeAssistant, st.TaskExecution, st.IsMain) {
		return
	}
	h := n.runtimes.ownerOf(id)
	if !localAgyCompactionRuntime(h) {
		return
	}
	unlock, ok := n.execution().Writes().TryTake(id)
	if !ok {
		return
	}
	defer unlock()
	n.observeAgyCompactionsLockedFor(h, id, false, pass)
}

func (n *Node) observeAgyCompactionsLocked(h *runtimeConn, id string, startedNew bool) *agyCompactionCursor {
	return n.observeAgyCompactionsLockedFor(h, id, startedNew, nil)
}

func (n *Node) observeAgyCompactionsLockedIn(id string, startedNew bool, pass *codexListPass) *agyCompactionCursor {
	return n.observeAgyCompactionsLockedFor(nil, id, startedNew, pass)
}

func (n *Node) observeAgyCompactionsLockedFor(h *runtimeConn, id string, startedNew bool, pass *codexListPass) *agyCompactionCursor {
	if h == nil {
		h = n.runtimes.ownerOf(id)
	}
	rtID, dir := "", ""
	if localAgyCompactionRuntime(h) {
		rtID, dir = h.id(), h.agyDataDir()
		n.rememberAgyRoot(dir)
	}
	conversation, ok := agy.CompactionConversationIDForRuntime(id, rtID, validID)
	if !ok {
		return nil
	}
	if dir == "" || !agy.HasConversation(dir, conversation) {
		dir = n.agyRootKnownFor(conversation)
	}
	u, readable := n.agyTranscriptMetaIn(dir, conversation, time.Now().UTC(), agyTranscriptPath)
	pass.rememberAgyMeta(conversation, u, readable)
	n.mu.Lock()
	cursor := n.agyCompactions[id]
	known := cursor != nil
	if !known && (readable || startedNew) {
		cursor = agy.NewCompactionCursor(len(u.Checkpoints()))
		if n.agyCompactions == nil {
			n.agyCompactions = make(map[string]*agyCompactionCursor)
		}
		n.agyCompactions[id] = cursor
	}
	n.mu.Unlock()
	if !readable {
		return cursor
	}
	if cursor.Observe(u.Checkpoints(), u.LastInput(), known) {
		n.contextCompacted(id)
	}
	return cursor
}

func (n *Node) explicitRuntimeContextCompacted(id string, cursor *agyCompactionCursor) {
	cursor.MarkExplicitPending()
	n.contextCompacted(id)
}
