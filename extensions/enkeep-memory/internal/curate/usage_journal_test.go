package curate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona-extensions/extensions/enkeep-memory/internal/model"
	"github.com/nwverse/persona-extensions/extensions/enkeep-memory/internal/store"
)

// paidCalls is the tests' own account of the calls a day really paid for, across every pass and process.
type paidCalls struct {
	mu   sync.Mutex
	n    int
	rows map[string]store.Usage
}

func (p *paidCalls) add(day, step string, r model.Response) {
	row := p.rows[day+" "+step]
	row.Day, row.Step = day, step
	row.In += r.InTokens
	row.Out += r.OutTokens
	row.CacheRead += r.CacheReadTokens
	row.CacheWrite += r.CacheWriteTokens
	row.Calls++
	p.rows[day+" "+step] = row
}

func (p *paidCalls) snapshot() (int, map[string]store.Usage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n, maps.Clone(p.rows)
}

// paidModel gives every reply its own token counts (so a call left out, counted twice or taken for another shows in
// the sums) and enters it in paid as it is answered. before and after run around the at-th call of this pass.
type paidModel struct {
	inner *ckptStepModel
	paid  *paidCalls

	mu     sync.Mutex
	seen   int
	at     int
	atStep string // the step of the at-th call, once it is made
	before func() error
	after  func()
}

func (m *paidModel) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	m.mu.Lock()
	m.seen++
	hit := m.seen == m.at
	if hit {
		m.atStep = req.Step
	}
	m.mu.Unlock()
	if hit && m.before != nil {
		if err := m.before(); err != nil {
			return model.Response{}, err
		}
	}
	resp, err := m.inner.Complete(ctx, req)
	if err != nil {
		return resp, err
	}
	m.paid.mu.Lock()
	m.paid.n++
	n := m.paid.n
	resp.InTokens, resp.OutTokens, resp.CacheReadTokens, resp.CacheWriteTokens = 1000+7*n, 10+3*n, 5*n, 2*n
	m.paid.add(ckptDay, req.Step, resp)
	m.paid.mu.Unlock()
	if hit && m.after != nil {
		m.after()
	}
	return resp, nil
}

// durableUsage is what dir would account for if the process ended now: the saved state and the usage journal.
func durableUsage(t *testing.T, dir string) map[string]store.Usage {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u := &bufferedUsage{}
	st.Lock()
	u.attachJournal(st, time.Now, t.Logf)
	release, err := st.AcquireLedger(store.LedgerDomainTelemetry)
	if err != nil {
		st.Unlock()
		t.Fatal(err)
	}
	u.Flush(st)
	st.Unlock()
	defer func() {
		st.Lock()
		release()
		st.Unlock()
	}()
	return ckptUsageRows(t, st)
}

// copyTree copies what is on the disk under from, as a process that ended now would leave it.
func copyTree(t *testing.T, from string) string {
	t.Helper()
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return to
}

func usageJournalFile(dir string) string {
	return filepath.Join(dir, DailyCheckpointRoot, dailyUsageFile)
}

// How a pass is stopped. A crash leaves the directory as it was at that moment, whatever the process did after it.
const (
	stopCancel       = "cancel"         // the pass's context ends before call at
	stopCancelPaid   = "cancel_paid"    // it ends while call at is answered: the reply still arrives
	stopPause        = "pause"          // background work is paused after call at; the process goes on
	stopPauseUnsaved = "pause_unsaved"  // as pause, and the process ends before the calls are saved on the state
	stopPauseSaved   = "pause_saved"    // as pause, and the process ends after that save, before the journal goes
	stopCrash        = "crash"          // the process ends before call at is answered
	stopCrashSaved   = "crash_saved"    // the process ends inside the commit, after the state is written
	stopReset        = "discard"        // cancel, then the checkpoint is found to be another prompt's: its replies go
	stopChanged      = "changed"        // cancel, then the next pass's requests are others: the replies kept match none
	stopReload       = "cancel_reload"  // cancel, and the same process resumes the day
	stopCommitted    = "stop_committed" // the pass ends right after its commit, before the stance pass
)

var usageStops = []string{stopCancel, stopCancelPaid, stopPause, stopPauseUnsaved, stopPauseSaved, stopCrash,
	stopCrashSaved, stopReset, stopChanged, stopReload, stopCommitted}

type usageStop struct {
	kind string
	at   int // which model call of the pass, from 1 (not for stopCrashSaved and stopCommitted)
}

// runUsagePlan runs ckptDay once per stop of plan, stopped that way, then once to its end. After every stop the disk
// must account for exactly the calls paid so far, and the finished day's State.Usage for all of them. It returns the
// step each stop's call was of ("" when the pass made fewer calls, or the stop is not at a call).
func runUsagePlan(t *testing.T, plan []usageStop) (steps []string) {
	t.Helper()
	paid := &paidCalls{rows: map[string]store.Usage{}}
	dir := t.TempDir()
	var c *Curator // kept only when the same process goes on
	seed := true
	for i, stop := range append(slices.Clone(plan), usageStop{}) {
		label := fmt.Sprintf("plan %+v, pass %d", plan, i+1)
		mdl := &paidModel{inner: newCkptStepModel(ckptClock()), paid: paid, at: stop.at}
		if c == nil {
			c = openCkptCurator(t, dir, mdl, ckptClock(), seed)
			seed = false
		}
		c.Model, c.IsPaused, c.Logf, c.DailyStageHook, c.CommitPhaseObserver = mdl, nil, nil, nil, nil
		ctx, cancel := context.WithCancel(context.Background())

		crashDir := ""
		crashPaid := map[string]store.Usage{}
		crash := func() { // the disk as it is now is what the next process finds
			if crashDir == "" {
				crashDir = copyTree(t, dir)
				_, crashPaid = paid.snapshot()
			}
		}
		paused := false
		var journal []byte
		switch stop.kind {
		case stopCancel, stopReset, stopChanged, stopReload:
			mdl.before = func() error { cancel(); return context.Canceled }
		case stopCancelPaid:
			mdl.after = cancel
		case stopCrash:
			mdl.before = func() error { crash(); cancel(); return context.Canceled }
		case stopPause, stopPauseUnsaved, stopPauseSaved:
			c.IsPaused = func() bool { mdl.mu.Lock(); defer mdl.mu.Unlock(); return paused }
			mdl.after = func() { mdl.mu.Lock(); paused = true; mdl.mu.Unlock() }
			c.Logf = func(format string, _ ...any) {
				if !strings.HasPrefix(format, "store: state read again from the disk") {
					return
				}
				// The pass is over and its calls are not on the state yet.
				if stop.kind == stopPauseUnsaved {
					crash()
				}
				journal, _ = os.ReadFile(usageJournalFile(dir))
			}
		case stopCrashSaved:
			c.CommitPhaseObserver = func(phase, _ string) {
				if phase == "save_done" {
					crash()
				}
			}
		case stopCommitted:
			c.DailyStageHook = func(stage string) {
				if stage == DailyStageS5 {
					cancel()
				}
			}
		}

		_, err := c.RunDaily(ctx, ckptDay, false)
		cancel()
		if i < len(plan) {
			steps = append(steps, mdl.atStep)
		}
		if stop.kind == "" && err != nil {
			t.Fatalf("%s: the last pass: %v", label, err)
		}
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrBackgroundPaused) {
			t.Fatalf("%s: %v", label, err)
		}
		_, want := paid.snapshot()
		if stop.kind == "" {
			assertCkptUsageEqual(t, ckptUsageRows(t, c.St), want, label+": State.Usage")
		}
		if stop.kind == stopPauseSaved && len(journal) > 0 {
			if err := os.MkdirAll(filepath.Dir(usageJournalFile(dir)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(usageJournalFile(dir), journal, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		assertCkptUsageEqual(t, durableUsage(t, dir), want, label+": on the disk")
		if crashDir != "" {
			// What the stopped process did after the copy never happened.
			dir, want = crashDir, crashPaid
			paid.mu.Lock()
			paid.rows = maps.Clone(crashPaid)
			paid.mu.Unlock()
			assertCkptUsageEqual(t, durableUsage(t, dir), want, label+": on the disk after the crash")
		}
		if stop.kind == stopReset {
			if meta, merr := readDailyMeta(DailyCheckpointDir(dir, ckptDay)); merr == nil {
				meta.PromptVer = "daily/another"
				if werr := store.WriteJSONAtomic(filepath.Join(DailyCheckpointDir(dir, ckptDay), dailyMetaFile), meta); werr != nil {
					t.Fatal(werr)
				}
			}
		}
		if stop.kind == stopChanged {
			for _, name := range dailyStageFiles {
				path := filepath.Join(DailyCheckpointDir(dir, ckptDay), name)
				b, rerr := os.ReadFile(path)
				if errors.Is(rerr, os.ErrNotExist) {
					continue
				}
				if rerr == nil {
					rerr = os.WriteFile(path, bytes.ReplaceAll(b, []byte(`"key":"`), []byte(`"key":"other-`)), 0o600)
				}
				if rerr != nil {
					t.Fatal(rerr)
				}
			}
		}
		if stop.kind != stopReload && stop.kind != stopPause {
			c = nil // the next pass is a new process
		}
	}
	return steps
}

// TestDailyUsage_EveryStopCountsEachCallOnce pins the stops worth naming, and the sequences (found_…) the property test
// below failed on when the journal, or the rows' note of what they hold of it, was taken out.
func TestDailyUsage_EveryStopCountsEachCallOnce(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plan  []usageStop
		steps []string // where the stops land
	}{
		{"uninterrupted", nil, nil},
		{"cancel_in_digest", []usageStop{{stopCancel, 4}}, []string{"daily"}},
		{"cancel_with_the_reply_on_its_way", []usageStop{{stopCancelPaid, 4}}, []string{"daily"}},
		{"cancel_in_consolidate_twice", []usageStop{{stopCancel, 16}, {stopCancel, 2}}, []string{"consolidate", "consolidate"}},
		{"cancel_in_signals_then_exports", []usageStop{{stopCancel, 22}, {stopCancel, 3}}, []string{"signals_issues", "export_emptiness"}},
		{"crash_in_every_stage", []usageStop{{stopCrash, 3}, {stopCrash, 14}, {stopCrash, 6}, {stopCrash, 2}, {stopCrash, 9}},
			[]string{"daily", "consolidate", "signals_correct", "signals_issues", "stance"}},
		{"same_process_resumes", []usageStop{{stopReload, 17}}, []string{"consolidate"}},
		{"pause_then_resume", []usageStop{{stopPause, 5}}, []string{"daily"}},
		{"pause_crash_before_the_save", []usageStop{{stopPauseUnsaved, 5}}, []string{"daily"}},
		{"pause_crash_after_the_save", []usageStop{{stopPauseSaved, 5}}, []string{"daily"}},
		{"crash_after_the_state_is_written", []usageStop{{stopCrashSaved, 0}}, []string{""}},
		{"crash_in_stance", []usageStop{{stopCrash, 32}}, []string{"stance"}},
		{"stance_left_after_the_commit", []usageStop{{stopCommitted, 0}, {stopCancel, 2}}, []string{"", "stance"}},
		{"checkpoint_discarded", []usageStop{{stopReset, 17}}, []string{"consolidate"}},
		{"found_commit_then_stance", []usageStop{{stopCrashSaved, 5}, {stopCommitted, 9}}, []string{"daily", ""}},
		{"found_pause_pause_crash", []usageStop{{stopPause, 30}, {stopPause, 5}, {stopCrash, 9}}, []string{"stance", "", ""}},
		{"found_discard_then_commit", []usageStop{{stopReload, 26}, {stopReset, 8}, {stopCrashSaved, 2}}, []string{"export_emptiness", "stance", "export_emptiness"}},
		{"requests_changed", []usageStop{{stopChanged, 17}, {stopCancel, 3}}, []string{"consolidate", "consolidate"}},
		{"pause_crash_pause", []usageStop{{stopPause, 3}, {stopCrash, 3}, {stopPauseSaved, 3}}, []string{"daily", "daily", "daily"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if steps := runUsagePlan(t, tc.plan); !slices.Equal(steps, tc.steps) {
				t.Errorf("the stops landed in %q, want %q", steps, tc.steps)
			}
		})
	}
}

// TestDailyUsage_RandomStopsCountEachCallOnce is the property: whatever stops a day and however often, each call the
// model answered is in State.Usage exactly once. The seeds are fixed; a failure names the plan to pin above.
func TestDailyUsage_RandomStopsCountEachCallOnce(t *testing.T) {
	seeds := uint64(16)
	if testing.Short() {
		seeds = 4
	}
	for seed := range seeds {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 41856))
			plan := make([]usageStop, 1+r.IntN(4))
			for i := range plan {
				calls := 33 // an uninterrupted day makes 33 calls; a resumed one has fewer left
				if i > 0 {
					calls = 12
				}
				plan[i] = usageStop{kind: usageStops[r.IntN(len(usageStops))], at: 1 + r.IntN(calls)}
			}
			runUsagePlan(t, plan)
		})
	}
}

// TestDailyUsage_CheckpointWithoutUsage resumes a checkpoint an older version left, which kept no usage: it is read
// as before, its replies are used, and only the calls made from then on are noted.
func TestDailyUsage_CheckpointWithoutUsage(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := &paidModel{inner: newCkptStepModel(ckptClock()), paid: &paidCalls{rows: map[string]store.Usage{}}, at: 17}
	first.before = func() error { cancel(); return context.Canceled }
	if _, err := openCkptCurator(t, dir, first, ckptClock(), true).RunDaily(ctx, ckptDay, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped RunDaily err = %v", err)
	}
	if err := os.Remove(usageJournalFile(dir)); err != nil {
		t.Fatal(err)
	}

	paid := &paidCalls{rows: map[string]store.Usage{}}
	c := openCkptCurator(t, dir, &paidModel{inner: newCkptStepModel(ckptClock()), paid: paid}, ckptClock(), false)
	if _, err := c.RunDaily(context.Background(), ckptDay, false); err != nil {
		t.Fatalf("resumed RunDaily: %v", err)
	}
	_, want := paid.snapshot()
	if want[ckptDay+" daily"].Calls != 0 || want[ckptDay+" consolidate"].Calls == 0 {
		t.Fatalf("the resumed pass must reuse the digests and finish the consolidation; it paid for %+v", want)
	}
	assertCkptUsageEqual(t, ckptUsageRows(t, c.St), want, "resumed older checkpoint")
}

// TestDailyUsage_DryRunLeavesTheJournal checks that a dry run neither takes in nor adds to what a stopped pass left.
func TestDailyUsage_DryRunLeavesTheJournal(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := &paidModel{inner: newCkptStepModel(ckptClock()), paid: &paidCalls{rows: map[string]store.Usage{}}, at: 5}
	stopped.before = func() error { cancel(); return context.Canceled }
	if _, err := openCkptCurator(t, dir, stopped, ckptClock(), true).RunDaily(ctx, ckptDay, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped RunDaily err = %v", err)
	}
	before, err := os.ReadFile(usageJournalFile(dir))
	if err != nil || bytes.Count(before, []byte("\n")) != 4 {
		t.Fatalf("journal after four calls: %v\n%s", err, before)
	}

	paid := &paidCalls{rows: map[string]store.Usage{}}
	c := openCkptCurator(t, dir, &paidModel{inner: newCkptStepModel(ckptClock()), paid: paid}, ckptClock(), false)
	if _, err := c.RunDaily(context.Background(), ckptDay, true); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if after, err := os.ReadFile(usageJournalFile(dir)); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("the dry run changed the journal (%v):\n%s", err, after)
	}
	_, want := paid.snapshot()
	assertCkptUsageEqual(t, ckptUsageRows(t, c.St), want, "dry run")
}

// TestDailyUsage_PrefetchedCallsAreKeptWhenAnswered checks that a digest prefetched ahead of its use is on the disk
// once it is answered: a process that ends before the reply is used has paid for it.
func TestDailyUsage_PrefetchedCallsAreKeptWhenAnswered(t *testing.T) {
	dir := t.TempDir()
	paid := &paidCalls{rows: map[string]store.Usage{}}
	c := openCkptCurator(t, dir, &paidModel{inner: newCkptStepModel(ckptClock()), paid: paid}, ckptClock(), true)
	c.Workers = 4
	checked := false
	c.DailyUnitHook = func(done int) {
		if done != 1 {
			return
		}
		checked = true
		// The workers go on by themselves until the window is full; the pass waits here and uses none of their replies.
		deadline := time.Now().Add(20 * time.Second)
		for {
			n, _ := paid.snapshot()
			b, _ := os.ReadFile(usageJournalFile(dir))
			if n >= 5 && bytes.Count(b, []byte("\n")) == n {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("%d calls answered, %d in the journal", n, bytes.Count(b, []byte("\n")))
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if _, err := c.RunDaily(context.Background(), ckptDay, false); err != nil {
		t.Fatal(err)
	}
	if !checked {
		t.Fatal("the unit hook never ran")
	}
	_, want := paid.snapshot()
	assertCkptUsageEqual(t, ckptUsageRows(t, c.St), want, "prefetched day")
}

// TestUsageJournal_BrokenFiles checks what is left of a journal whose last append was cut short, and that one that
// cannot be read or written costs the pass nothing but the journal.
func TestUsageJournal_BrokenFiles(t *testing.T) {
	open := func(dir string) *bufferedUsage {
		st, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		u := &bufferedUsage{keepAll: true}
		st.Lock()
		defer st.Unlock()
		u.attachJournal(st, time.Now, t.Logf)
		return u
	}
	t.Run("torn_tail", func(t *testing.T) {
		dir := t.TempDir()
		u := open(dir)
		u.RecordCache(ckptDay, "daily", 10, 1, 4, 2)
		u.RecordCache(ckptDay, "daily", 20, 2, 5, 3)
		f, err := os.OpenFile(usageJournalFile(dir), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(f, `{"seq":3,"kind":"usage","ke`)
		f.Close()
		u = open(dir)
		u.RecordCache(ckptDay, "daily", 40, 4, 6, 4)
		if left := open(dir).records; len(left) != 3 || left[0].seq != 1 || left[2].seq != 3 || left[2].in != 40 {
			t.Fatalf("records after the torn line = %+v", left)
		}
	})
	t.Run("not_a_file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(usageJournalFile(dir), 0o700); err != nil {
			t.Fatal(err)
		}
		u := open(dir)
		u.RecordCache(ckptDay, "daily", 10, 1, 4, 2)
		if len(u.records) != 1 || u.records[0].seq != 0 {
			t.Fatalf("records without a journal = %+v", u.records)
		}
		u.records = nil
		u.saved()
		if _, err := os.Stat(usageJournalFile(dir)); err != nil {
			t.Fatalf("an unreadable journal is left alone: %v", err)
		}
	})
}
