package channelpace

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/proto"
)

// ProvenanceHost is the channel-neutral effect port used to verify whether a session was
// started by Persona for the owner rather than opened independently or held by a visitor.
type ProvenanceHost interface {
	Canonical(machine string) string
	SessionRestricted(ctx context.Context, machine, session string) bool
	ReadNodeSession(machine, session string) (startedByPersona, found, failed bool)
	HasSubagentLaunch(ctx context.Context, machine, session string) bool
	ReadCustodyLaunch(ctx context.Context, machine, session string) (found, hasResolvedLaunch bool, origin string)
	ReadStartOrigin(ctx context.Context, machine, session string) (found, byStart, visitor, machineMatches bool)
	StartingAssistant(machine, session string) bool
	NodeOwnedFallback(machine, session string) bool
}

// PersonaStarted reports whether (machineID, sessionID) belongs to a non-visitor session
// verified as started by Persona. Visitor/guest sessions, unreadable restriction or origin
// books, missing identifiers, store/node read failures, backfilled origins, and manual
// todo-only custody links fail closed (false).
func PersonaStarted(ctx context.Context, h ProvenanceHost, machineID, sessionID string) bool {
	if h == nil || machineID == "" || sessionID == "" {
		return false
	}
	machine := h.Canonical(machineID)
	if h.SessionRestricted(ctx, machine, sessionID) {
		return false
	}
	originFound, byStart, visitor, matches := h.ReadStartOrigin(ctx, machineID, sessionID)
	if originFound && visitor {
		return false
	}
	if started, found, failed := h.ReadNodeSession(machineID, sessionID); !failed {
		if found {
			if started {
				return true
			}
		} else if h.NodeOwnedFallback(machine, sessionID) {
			return true
		}
	}
	if h.HasSubagentLaunch(ctx, machine, sessionID) {
		return true
	}
	if found, hasResolved, origin := h.ReadCustodyLaunch(ctx, machine, sessionID); found && (hasResolved || (origin != "" && origin != "todo")) {
		return true
	}
	if originFound && byStart && matches {
		return true
	}
	return h.StartingAssistant(machine, sessionID)
}

// StartedSessionIDs extracts unique session IDs marked StartedByPersona=true from sessions.
func StartedSessionIDs(sessions []proto.Session) []string {
	var seen map[string]struct{}
	var out []string
	for i := range sessions {
		sid := sessions[i].SessionID
		if sid == "" || !sessions[i].StartedByPersona {
			continue
		}
		if seen == nil {
			seen = map[string]struct{}{}
		}
		if _, dup := seen[sid]; dup {
			continue
		}
		seen[sid] = struct{}{}
		out = append(out, sid)
	}
	return out
}

// UpdateNodeOwned replaces canonMachine's latest node-reported StartedByPersona=true session set.
func (l *Ledger) UpdateNodeOwned(canonMachine string, sessions []proto.Session) {
	if canonMachine == "" {
		return
	}
	var owned map[string]struct{}
	for i := range sessions {
		if sessions[i].SessionID != "" && sessions[i].StartedByPersona {
			if owned == nil {
				owned = map[string]struct{}{}
			}
			owned[sessions[i].SessionID] = struct{}{}
		}
	}
	if len(owned) == 0 {
		delete(l.nodeOwned, canonMachine)
		return
	}
	if l.nodeOwned == nil {
		l.nodeOwned = map[string]map[string]struct{}{}
	}
	l.nodeOwned[canonMachine] = owned
}

// NodeOwned reports whether canonMachine's latest session snapshot listed session with StartedByPersona=true.
func (l *Ledger) NodeOwned(canonMachine, session string) bool {
	if canonMachine == "" || session == "" {
		return false
	}
	_, ok := l.nodeOwned[canonMachine][session]
	return ok
}

// BuildAskRoute computes where ix's interaction card goes from active channel runs.
func BuildAskRoute(runs []channel.Run, ix proto.Interaction, targetAgent string, isMain bool, runExt func(*channel.Run, string) string, runExts func(*channel.Run, ...string) map[string]string) assistantwire.AskRoute {
	var out assistantwire.AskRoute
	for i := range runs {
		r := runs[i]
		if r.ReceiptPending {
			continue
		}
		if r.MachineID == ix.MachineID && r.SessionID == ix.SessionID {
			out.Driven = true
			break
		}
		if ix.SessionID == "" && r.TargetKind != targetAgent && r.MachineID == ix.MachineID {
			out.Driven = true
			break
		}
	}
	private, topic := InteractionRuns(runs, ix, runExt, runExts)
	if private != nil {
		out.Private = &assistantwire.AskRun{ReplyTo: private.ReplyTo}
	}
	if topic != nil {
		out.Topic = &assistantwire.AskRun{ReplyTo: topic.ReplyTo}
		if ext := runExts(topic, "chat", "thread"); ext["chat"] != "" && ext["thread"] != "" {
			out.Topic.To = assistantwire.ChannelTarget{ChatID: ext["chat"], InThread: true}
		}
	}
	out.Main = isMain
	return out
}

// InteractionRuns selects the latest private-chat and topic runs matching ix,
// suppressing topic placement while a /read run is active on the conversation.
func InteractionRuns(runs []channel.Run, ix proto.Interaction, runExt func(*channel.Run, string) string, runExts func(*channel.Run, ...string) map[string]string) (private, topic *channel.Run) {
	read := false
	for i := range runs {
		r := runs[i]
		if r.ReceiptPending || r.MachineID != ix.MachineID || r.SessionID != ix.SessionID {
			continue
		}
		if runExt(&r, assistantwire.FeishuReadChatKey) != "" {
			read = true
			continue
		}
		if ext := runExts(&r, "chat", "thread"); ext["chat"] == "" || ext["thread"] == "" {
			if private == nil || !r.Started.Before(private.Started) {
				private = &r
			}
		} else if topic == nil || !r.Started.Before(topic.Started) {
			topic = &r
		}
	}
	if read {
		topic = nil
	}
	return private, topic
}

// PendingQuestion summarizes what a pending interaction waits for in one trimmed line.
func PendingQuestion(ix proto.Interaction, questionSummary func(proto.Interaction) string, planTitle func(string) string, toolName func(proto.Interaction) string, oneLine func(string) string) string {
	switch ix.Kind {
	case proto.IxQuestion:
		return strings.TrimSpace(questionSummary(ix))
	case proto.IxPlan:
		return strings.TrimSpace(planTitle(ix.Plan))
	case proto.IxPermission:
		return strings.TrimSpace(toolName(ix) + " " + oneLine(ix.Summary))
	}
	return ""
}
