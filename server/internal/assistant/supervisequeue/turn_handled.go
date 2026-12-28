package supervisequeue

import (
	"encoding/json"
	"maps"
	"strings"
	"time"
)

// TurnHandledMark is what the turn ledger keeps, by task, of the turn-scoped report and stop that were delivered or
// retracted last, so that a late sibling signal for the same turn cannot wake the supervisor again.
type TurnHandledMark struct {
	ReportKey string    `json:"report_key,omitempty"`
	ReportAt  time.Time `json:"report_at,omitzero"`
	IdleKey   string    `json:"idle_key,omitempty"`
	IdleAt    time.Time `json:"idle_at,omitzero"`
	HandledAt time.Time `json:"handled_at,omitzero"`
}

// TurnScoped is a supervision signal as the handled marks read it: its task and key, whether it is a turn-scoped
// report or a turn-scoped stop (neither: the marks leave it alone), the time of the turn it speaks of (TurnAt,
// SignalTurnTime) and its own time.
type TurnScoped struct {
	Todo, Key    string
	Report, Idle bool
	TurnAt, At   time.Time
}

func (g TurnScoped) scoped() bool { return g.Todo != "" && (g.Report || g.Idle) }

// laterOf is the later of a and b: b when neither is.
func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// TurnScopedReportKey reports whether key is the key of a report about a turn, and not one of the reports that stand
// for something else (a missing delivery PR, a promise, a wait).
func TurnScopedReportKey(key string) bool {
	for _, prefix := range []string{"missing-delivery-pr:", "promise:", "wait-until-dialog@", "agent-wait-linked@", "closeout-wait@"} {
		if strings.HasPrefix(key, prefix) {
			return false
		}
	}
	return true
}

// SignalTurnTime is the time of the turn a signal speaks of: for a report, the later of its latest report and the
// time its key names; for a stop, the time a supervisor follow-up key names; otherwise, and when neither says, at.
func SignalTurnTime(report, idle bool, key string, latestReportAt, at time.Time) time.Time {
	stamp := func(prefix string) time.Time {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(key, prefix))
		if err != nil {
			return time.Time{}
		}
		return t
	}
	if report {
		if keyAt := stamp(ReadonlyStopKey); !latestReportAt.IsZero() || !keyAt.IsZero() {
			return laterOf(latestReportAt, keyAt)
		}
	} else if idle {
		if keyAt := stamp("supervisor-follow-up:"); !keyAt.IsZero() {
			return keyAt
		}
	}
	return at
}

// RecordTurnHandled records the delivered or retracted turn-scoped reports and stops of list (scoped reads each) in
// handled, so a late sibling signal for the same turn cannot re-wake the supervisor. It returns what it replaced, for
// RestoreTurnHandled: the marks before, by task, and whether each task had one; changed false: nothing was written.
func RecordTurnHandled[G any](handled *map[string]TurnHandledMark, list []G, scoped func(G) TurnScoped, now time.Time) (map[string]TurnHandledMark, map[string]bool, bool) {
	type batchKinds struct{ report, idle bool }
	inBatch := map[string]batchKinds{}
	signals := make([]TurnScoped, 0, len(list))
	for _, raw := range list {
		g := scoped(raw)
		if !g.scoped() {
			continue
		}
		k := inBatch[g.Todo]
		if g.Report {
			k.report = true
		} else {
			k.idle = true
		}
		inBatch[g.Todo] = k
		signals = append(signals, g)
	}
	if len(inBatch) == 0 {
		return nil, nil, false
	}
	prev := map[string]TurnHandledMark{}
	had := map[string]bool{}
	changed := false
	for _, g := range signals {
		if *handled == nil {
			*handled = map[string]TurnHandledMark{}
		}
		cur, ok := (*handled)[g.Todo]
		if _, saved := prev[g.Todo]; !saved {
			prev[g.Todo] = cur
			had[g.Todo] = ok
		}
		next := cur
		if g.Report {
			repAt := g.TurnAt
			if repAt.IsZero() {
				repAt = now
			}
			if !inBatch[g.Todo].idle && next.IdleKey != "" && repAt.After(next.HandledAt) {
				next.IdleKey, next.IdleAt = "", time.Time{}
			}
			next.ReportKey = g.Key
			next.ReportAt = laterOf(next.ReportAt, repAt)
			next.HandledAt = laterOf(next.HandledAt, now)
		} else {
			if !inBatch[g.Todo].report && next.ReportKey != "" && g.TurnAt.After(next.ReportAt) {
				next.ReportKey, next.ReportAt = "", time.Time{}
			}
			next.IdleKey = g.Key
			next.IdleAt = laterOf(next.IdleAt, g.TurnAt)
			next.HandledAt = laterOf(next.HandledAt, laterOf(g.At, now))
		}
		if next != cur {
			(*handled)[g.Todo] = next
			changed = true
		}
	}
	return prev, had, changed
}

// RestoreTurnHandled puts back in handled what RecordTurnHandled replaced (prev, had): its write did not land.
func RestoreTurnHandled(handled map[string]TurnHandledMark, prev map[string]TurnHandledMark, had map[string]bool) {
	for id := range prev {
		if had[id] {
			handled[id] = prev[id]
		} else {
			delete(handled, id)
		}
	}
}

// ForgetTurnHandled takes out of handled the report or stop each signal of list was recorded with, by its key, and a
// task's mark once it keeps neither: a queued copy that was removed before delivery handled nothing.
func ForgetTurnHandled[G any](handled map[string]TurnHandledMark, list []G, scoped func(G) TurnScoped) (changed bool) {
	for _, raw := range list {
		g := scoped(raw)
		mark, ok := handled[g.Todo]
		if g.Todo == "" || !ok {
			continue
		}
		updated := false
		if g.Report && mark.ReportKey == g.Key {
			mark.ReportKey, mark.ReportAt, updated = "", time.Time{}, true
		} else if g.Idle && mark.IdleKey == g.Key {
			mark.IdleKey, mark.IdleAt, updated = "", time.Time{}, true
		}
		if updated {
			if mark.ReportKey == "" && mark.IdleKey == "" {
				delete(handled, g.Todo)
			} else {
				handled[g.Todo] = mark
			}
			changed = true
		}
	}
	return changed
}

// Suppresses reports whether the mark makes g a late sibling of what was handled already: a stop of a turn whose
// report was handled no earlier, or a report of a turn whose stop was. A signal with no turn time is never one.
func (m TurnHandledMark) Suppresses(g TurnScoped) bool {
	if g.TurnAt.IsZero() {
		return false
	}
	if g.Idle {
		return m.ReportKey != "" && m.IdleKey != g.Key && !g.TurnAt.After(m.ReportAt)
	}
	return g.Report && m.IdleKey != "" && m.ReportKey != g.Key && !g.TurnAt.After(m.HandledAt)
}

// SiblingSaid reports whether g, a turn-scoped report or stop of kind, is the late sibling of what the deduplication
// history last accepted for its task's turn (prevKind at prevAt; "": nothing): the other kind, for a turn no later.
func (g TurnScoped) SiblingSaid(kind, prevKind string, prevAt time.Time) bool {
	return g.scoped() && prevKind != "" && prevKind != kind && !g.TurnAt.IsZero() && !g.TurnAt.After(prevAt)
}

// BatchMark is the kind and the time the deduplication history keeps of a task's turn once g, of kind, is accepted
// at now: g's turn time (a stop's own time when that is later; now when it has none), and, when the same batch
// accepted a signal of the turn before (inBatch: prevKind at prevAt), "both" for the other kind and the later time.
func (g TurnScoped) BatchMark(kind string, now time.Time, prevKind string, prevAt time.Time, inBatch bool) (string, time.Time) {
	at := g.TurnAt
	if g.Idle && g.At.After(at) {
		at = g.At
	}
	if at.IsZero() {
		at = now.UTC()
	}
	if inBatch {
		if prevKind != "" && prevKind != kind {
			kind = "both"
		}
		at = laterOf(prevAt, at)
	}
	return kind, at.UTC()
}

// ToldMark is the next told mark of a turn's signal on the ledger: told at told (nil: not yet), taken back before
// anybody got it or not (wasTakenBack). takenBack: it is being marked as taken back, not as told; accepted: though it
// is told already, because its queued copy left its queue before any send of it began. A signal that is told from now
// on is told now, also one that was taken back before; one that nobody was told yet is taken back; one that is told
// stays told unless accepted. ok false: the mark stays as it is.
func ToldMark(told *time.Time, wasTakenBack, takenBack, accepted bool, now time.Time) (next *time.Time, ok bool) {
	if told != nil && (wasTakenBack == takenBack || takenBack && !accepted) {
		return told, false
	}
	if told == nil || !takenBack {
		return &now, true
	}
	return told, true
}

// RetractedStop says what a retraction makes of a signal it retires. A directive or a verdict dealt with what it
// retires: told. A start only takes back what still waits (waits), and leaves what the ledger has as taken back
// before (ledgerTakenBack: it matches the ledger's signal, which is taken back) as nobody having got it: neither.
func RetractedStop(fromDirective, waits, ledgerTakenBack bool) (told, back bool) {
	if !fromDirective && waits {
		return false, true
	}
	return fromDirective || !ledgerTakenBack, false
}

// WithdrawnStop is the parts of an agent's stop that name its slot in the deduplication history: the signal's own
// parts of the fingerprint's key, and the stretch it reserved (Key).
type WithdrawnStop struct {
	Todo, Machine, Session, Kind, Report, To, Key string
}

// ForgetWithdrawnStops is history without the slots of stops: the words last accepted for those agents' stops of
// their tasks reached nobody, so the same words are told when the turn's judgment is put back (#42491). A slot is
// found by the signal's own parts of the fingerprint's key (a JSON list of seven or eight parts), without rendering
// an entry; stretch is the stretch a fingerprint reserved ("" before #5732: any). history itself is left as it is.
func ForgetWithdrawnStops[F any](history map[string]F, stops []WithdrawnStop, stretch func(F) string) map[string]F {
	next := maps.Clone(history)
	for _, g := range stops {
		maps.DeleteFunc(next, func(key string, seen F) bool {
			var parts []string
			if json.Unmarshal([]byte(key), &parts) != nil || len(parts) < 7 || len(parts) > 8 || stretch(seen) != "" && stretch(seen) != g.Key {
				return false
			}
			to := ""
			if len(parts) == 8 {
				to = parts[7]
			}
			return parts[0] == g.Todo && parts[1] == g.Machine && parts[3] == g.Session && parts[5] == g.Kind && parts[6] == g.Report && to == g.To
		})
	}
	return next
}
