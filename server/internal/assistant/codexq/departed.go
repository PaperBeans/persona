package codexq

import (
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Departed reports positive evidence that the session of a native question is over, so that its card ends instead
// of waiting for a rollout fact that can no longer come. archived is the archive ledger holding the session
// archived, by the owner or by a retired task, since the question was asked: a question an archived session asks
// later is new activity, which restores the session. unlisted is the node's latest listing with native evidence leaving
// the question out, and ended its own session inventory saying that no running terminal can own it; either alone
// is not enough, since a listing leaves a question out while its inventory is partial or its rollout cannot be
// read, and a desktop chat that is not running still lists its questions. A node that went offline says neither.
func Departed(archived, unlisted, ended bool) bool {
	return archived || unlisted && ended
}

// Held is a pending Codex card as the manager held it when it looked: the card, its interaction and whether the
// node's latest listing left it out, all read under the manager's lock. The zero Held holds no card; make one with
// Holding.
type Held[P any] struct {
	card     P
	ix       proto.Interaction
	unlisted bool
}

// Holding is card with its interaction ix and unlisted, as read under the manager's lock.
func Holding[P any](card P, ix proto.Interaction, unlisted bool) Held[P] {
	return Held[P]{card: card, ix: ix, unlisted: unlisted}
}

// HeldOn is Holding for a Codex card on machine, every machine's for "". Any other card is reported as not held
// and is not copied.
func HeldOn[P any](machine string, card P, codex bool, ix *proto.Interaction, unlisted bool) (Held[P], bool) {
	if !codex || machine != "" && ix.MachineID != machine {
		return Held[P]{}, false
	}
	return Holding(card, *ix, unlisted), true
}

// EndDeparted calls end for each held native question whose session is over (Departed). archived asks the archive
// ledger whether the session was archived since the question was asked, and ended whether the node lists the
// session as ended; ended is asked only about a question the listing left out. The manager's lock is not held, so
// both may read other books, and end takes the lock again and looks at the card afresh.
func EndDeparted[P any](held []Held[P], archived func(machine, session string, asked time.Time) bool,
	ended func(proto.Interaction) bool, end func(P)) {
	for _, h := range held {
		if !h.ix.IsNativeCodexQuestion() {
			continue
		}
		if Departed(archived(h.ix.MachineID, h.ix.SessionID, h.ix.CreatedAt), h.unlisted, h.unlisted && ended(h.ix)) {
			end(h.card)
		}
	}
}

// SessionOver is the outcome of a native question whose session is over (Departed): withdrawn, with no answer
// kept. It yields to a delivery attempt that is at the node (Hold), whose own result then settles the card.
func SessionOver() Outcome {
	return Outcome{status: "cancelled", by: db.EndedByWithdrawn, yields: true}
}

// Hold takes the card's attempt slot for as long as the outcome is being saved, and reports whether the outcome
// may be saved now. Rollout facts and a confirmed answer always may, and take nothing. A SessionOver outcome may
// not while an answer is at the node: that attempt's result decides, and the caller asks again once it is back.
func (o Outcome) Hold(slot chan struct{}) (release func(), ok bool) {
	if !o.yields {
		return func() {}, true
	}
	return holdSlots([]chan struct{}{slot})
}

// Close updates the queued-answer fields of the card the outcome just ended: a SessionOver outcome drops the saved
// answer and wakes its delivery worker, which finds the card gone and sends nothing; any other marks it delivered.
func (o Outcome) Close(intent **db.CodexQuestionIntent, delivery *proto.AnswerDelivery, waitReason *string, recheckCh chan<- struct{}) {
	if o.yields {
		DropQueuedAnswer(intent, delivery, waitReason, recheckCh)
		return
	}
	*delivery = delivery.AfterAttempt("")
}
