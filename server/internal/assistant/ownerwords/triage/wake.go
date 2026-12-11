package triage

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Waking a task's supervisor (#29394, docs/assistant/owner-utterances.md "Triage"): when a round attaches a line to an
// open task that waits on the owner (waiting_kind owner_decision or owner_action), the task's supervisor is told what
// the owner said, when and where (Host.WakeSupervisor, a supervision message). It changes nothing on the task: the
// supervisor decides whether the words answer what it waits for.
//
//   - Only a round's attaches: a window run and a dry run tell nobody.
//   - Only new lines: not one written before the loop saw the triage turned on (the backlog that sorts then), not one
//     the backfill wrote, not one written longer than wakeFresh (or twice the owner's interval) before its round began.
//   - Not a line written in the supervising conversation itself: it was read there.
//   - At most one message per task in wakeEvery: what is attached meanwhile is held and goes together, in one message,
//     once wakeEvery has passed (the loop's tick, flush), when the task still waits on the owner.
const (
	wakeEvery = 15 * time.Minute
	wakeFresh = time.Hour
	// wakeLines is the most lines one message quotes (the newest), wakeText how much of each, in characters.
	wakeLines = 5
	wakeText  = 300
)

// waking is what the triage remembers of the supervisors it tells: whether triage was on when the loop last looked,
// since when it is on (zero: on when the loop started, or not seen turned on), when each task's supervisor was last told
// and the lines held for each task until wakeEvery has passed.
type waking struct {
	mu     sync.Mutex
	looked bool
	on     bool
	since  time.Time
	told   map[string]time.Time
	held   map[string][]db.OwnerUtteranceRow
}

// seen is what the loop saw of the triage's switch at now: a line written before it was turned on tells nobody.
func (w *waking) seen(on bool, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if on && w.looked && !w.on {
		w.since = now
	}
	w.looked, w.on = true, on
}

// wake tells the supervisors of the tasks a round that began at start attached new lines to (read: the round's lines by
// id), or holds the lines while a task's supervisor was told less than wakeEvery ago.
func (t *Triage) wake(ctx context.Context, st Store, start time.Time, read map[int64]db.OwnerUtteranceRow, attached []db.TaskWordsLink) {
	if len(attached) == 0 {
		return
	}
	fresh := start.Add(-max(2*t.every(ctx), wakeFresh))
	t.waking.mu.Lock()
	defer t.waking.mu.Unlock()
	fresh = later(fresh, t.waking.since)
	var tasks []string
	lines := map[string][]db.OwnerUtteranceRow{}
	for _, l := range attached {
		r, ok := read[l.UtteranceID]
		if !ok || r.At.Before(fresh) || backfilled(r.Evidence) {
			continue
		}
		if _, ok := lines[l.TaskID]; !ok {
			tasks = append(tasks, l.TaskID)
		}
		lines[l.TaskID] = append(lines[l.TaskID], r)
	}
	ctx = context.WithoutCancel(ctx) // a round that lost its lease still tells what it attached
	for _, task := range tasks {
		if last, ok := t.waking.told[task]; ok && t.now().Sub(last) < wakeEvery {
			if t.waitsOnOwner(ctx, st, task) != "" {
				t.waking.held[task] = append(t.waking.held[task], lines[task]...)
			}
			continue
		}
		t.tell(ctx, st, task, lines[task])
	}
}

// flush tells the lines held for each task whose supervisor was told wakeEvery ago or more.
func (t *Triage) flush(ctx context.Context) {
	t.waking.mu.Lock()
	defer t.waking.mu.Unlock()
	if len(t.waking.held) == 0 {
		return
	}
	st := t.store()
	for task, lines := range t.waking.held {
		if t.now().Sub(t.waking.told[task]) < wakeEvery {
			continue
		}
		delete(t.waking.held, task)
		if st != nil {
			t.tell(ctx, st, task, lines)
		}
	}
}

// tell tells task's supervisor lines in one message while the task is open and waits on the owner, but for those written
// in the supervisor's own conversation. Called with t.waking.mu held.
func (t *Triage) tell(ctx context.Context, st Store, task string, lines []db.OwnerUtteranceRow) {
	waiting := t.waitsOnOwner(ctx, st, task)
	if waiting == "" {
		return
	}
	supervisor := t.host.Supervisor(ctx, task)
	lines = slices.DeleteFunc(slices.Clone(lines), func(r db.OwnerUtteranceRow) bool { return r.SessionID == supervisor })
	if supervisor == "" || len(lines) == 0 {
		return
	}
	slices.SortStableFunc(lines, func(a, b db.OwnerUtteranceRow) int { return a.At.Compare(b.At) })
	lines = lines[max(0, len(lines)-wakeLines):]
	loc := t.host.Location(ctx)
	w := prompts.OwnerWordsWake{Language: languageName(t.host.Lang(ctx)), Waiting: waiting}
	for _, r := range lines {
		w.Lines = append(w.Lines, prompts.OwnerWordsWakeLine{At: r.At.In(loc).Format("01-02 15:04"),
			Where: cmp.Or(r.ConversationTitle, r.TabTitle, r.Directory), Text: strings.Join(strings.Fields(textfmt.Clip(r.Text, wakeText)), " ")})
	}
	if t.waking.told == nil {
		t.waking.told, t.waking.held = map[string]time.Time{}, map[string][]db.OwnerUtteranceRow{}
	}
	t.waking.told[task] = t.now()
	t.host.WakeSupervisor(task, "line:"+strconv.FormatInt(lines[len(lines)-1].ID, 10), prompts.RenderOwnerWordsWake(w))
}

// waitsOnOwner is what open task waits on of the owner (db.WaitingKindOwnerDecision or db.WaitingKindOwnerAction), ""
// for nothing (or a task it cannot read).
func (t *Triage) waitsOnOwner(ctx context.Context, st Store, task string) string {
	todo, err := withTimeout(ctx, func(ctx context.Context) (*db.TodoRow, error) { return st.GetTodo(ctx, task) })
	if err != nil || todo == nil || todo.DoneAt != nil {
		return ""
	}
	if todo.WaitingKind == db.WaitingKindOwnerDecision || todo.WaitingKind == db.WaitingKindOwnerAction {
		return todo.WaitingKind
	}
	return ""
}

// backfilled says the line's evidence marks it written by the backfill (`assistant owner-utterances backfill`).
func backfilled(evidence json.RawMessage) bool {
	var e struct {
		Backfill bool `json:"backfill"`
	}
	_ = json.Unmarshal(evidence, &e)
	return e.Backfill
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
