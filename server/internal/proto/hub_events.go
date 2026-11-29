package proto

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// HubEventType names a WebSocket message the hub sends the apps from its own state (typed core plan P7, #15397). Each
// constant has its struct below; the hub's hubMessageTypes lists every one (TestHubEventTypesAreHubMessages).
type HubEventType string

const (
	MachinesEventType            HubEventType = "machines"
	SessionsEventType            HubEventType = "sessions"
	SessionsListEventType        HubEventType = "sessions_list"
	InteractionEventType         HubEventType = "interaction"
	InteractionResolvedEventType HubEventType = "interaction_resolved"
)

// HubEventTypes lists every HubEventType, in a fixed order.
var HubEventTypes = []HubEventType{
	MachinesEventType, SessionsEventType, SessionsListEventType, InteractionEventType, InteractionResolvedEventType,
}

// Valid reports whether t is one of HubEventTypes.
func (t HubEventType) Valid() bool {
	for _, known := range HubEventTypes {
		if t == known {
			return true
		}
	}
	return false
}

// HubEvent is a typed message the hub broadcasts or sends one app. The fields of every event below are declared in
// the alphabetical order of their JSON names, so the bytes match what the hub sent as a map[string]any before.
type HubEvent interface {
	HubEventType() HubEventType
}

// MachinesEvent is the whole machine list ({"type":"machines"}).
type MachinesEvent struct {
	Machines []Machine    `json:"machines"`
	Type     HubEventType `json:"type"`
}

// NewMachinesEvent is the machines message for list.
func NewMachinesEvent(list []Machine) MachinesEvent {
	return MachinesEvent{Machines: list, Type: MachinesEventType}
}

func (MachinesEvent) HubEventType() HubEventType { return MachinesEventType }

// SessionsEvent is one machine's whole session list, for an app that takes neither deltas nor pages.
type SessionsEvent struct {
	MachineID wireids.MachineID `json:"machine_id"`
	Sessions  []Session         `json:"sessions"`
	Type      HubEventType      `json:"type"`
}

// NewSessionsEvent is the sessions message for machine's list.
func NewSessionsEvent(machine wireids.MachineID, list []Session) SessionsEvent {
	return SessionsEvent{MachineID: machine, Sessions: list, Type: SessionsEventType}
}

func (SessionsEvent) HubEventType() HubEventType { return SessionsEventType }

// SessionsListEvent tells a paginated subscriber the session list's revision; it carries no rows.
type SessionsListEvent struct {
	Revision string       `json:"revision"`
	Type     HubEventType `json:"type"`
}

// NewSessionsListEvent is the sessions_list notice for revision.
func NewSessionsListEvent(revision string) SessionsListEvent {
	return SessionsListEvent{Revision: revision, Type: SessionsListEventType}
}

func (SessionsListEvent) HubEventType() HubEventType { return SessionsListEventType }

// InteractionEvent is a pending card the apps show.
type InteractionEvent struct {
	Interaction Interaction  `json:"interaction"`
	Type        HubEventType `json:"type"`
}

// NewInteractionEvent is the interaction message for ix.
func NewInteractionEvent(ix Interaction) InteractionEvent {
	return InteractionEvent{Interaction: ix, Type: InteractionEventType}
}

func (InteractionEvent) HubEventType() HubEventType { return InteractionEventType }

// HubEventInteraction is the card the message carries, for the hub's elicitation and approval-mirror fences.
func (e InteractionEvent) HubEventInteraction() Interaction { return e.Interaction }

// InteractionResolvedEvent withdraws a card. It carries the card's created_at whenever the hub knows it, so a client
// can ignore an earlier resolution arriving after a same-ID replacement; a zero time (a legacy withdrawal) is left out.
// A card the assistant answered also says so (answered_by), why (reason) and with what (answers, where "Change answer"
// starts from); answer_delivery says the answer is still on its way.
type InteractionResolvedEvent struct {
	AnswerDelivery string                `json:"answer_delivery,omitempty"`
	AnsweredBy     string                `json:"answered_by,omitempty"`
	Answers        map[string]string     `json:"answers,omitempty"`
	CreatedAt      time.Time             `json:"created_at,omitzero"`
	ID             wireids.InteractionID `json:"id"`
	Reason         string                `json:"reason,omitempty"`
	Type           HubEventType          `json:"type"`
}

// NewInteractionResolvedEvent is the interaction_resolved message for ix.
func NewInteractionResolvedEvent(ix Interaction) InteractionResolvedEvent {
	return InteractionResolvedEvent{CreatedAt: ix.CreatedAt, ID: wireids.InteractionID(ix.ID), Type: InteractionResolvedEventType}
}

func (InteractionResolvedEvent) HubEventType() HubEventType { return InteractionResolvedEventType }
