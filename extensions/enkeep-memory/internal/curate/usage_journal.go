package curate

// The daily pass's usage journal: <dataDir>/checkpoints/usage.jsonl, one line per completed model call.
//
// A pass keeps its token usage in memory until its commit, while the replies it paid for are kept in the day's
// checkpoint. A pass stopped in between is answered from the checkpoint without calling the model again, so the usage
// itself has to survive the stop too. Every completed call of a daily pass is therefore appended here before its reply
// is used, and the next daily pass (of any day) notes on the state what an earlier one left.
//
// Counting a call exactly once does not depend on the order in which the journal and the state reach the disk: the
// records are numbered, a usage row of the state keeps the number of the last one it holds (store.Usage.JournalSeq),
// written with the tokens themselves, and store.RecordJournaled skips a record the row already holds. The journal is
// removed once a saved state holds all of it; the numbers go on from the state's highest.
//
// It is kept beside the per-day checkpoints, not inside them: a checkpoint that is discarded (another prompt or
// ruleset, a force flag, unreadable, a forgotten source) takes its replies with it, but its calls were still paid for.
// It holds days, step names and token counts only.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/nwverse/persona-extensions/extensions/enkeep-memory/internal/store"
)

const dailyUsageFile = "usage.jsonl"

// ckptUsage is what one completed call used (dailyCkptRecord of kind "usage").
type ckptUsage struct {
	Day        string `json:"day"`
	In         int    `json:"in"`
	Out        int    `json:"out"`
	CacheRead  int    `json:"cache_read,omitempty"`
	CacheWrite int    `json:"cache_write,omitempty"`
}

// usageJournal is the open journal of one daily pass. bufferedUsage's lock guards it; the run lock keeps it to one
// pass at a time.
type usageJournal struct {
	path   string
	last   int64 // the highest number given out
	failed bool  // a write failed: later calls are kept in memory only, as without a journal
	now    func() time.Time
	logf   func(string, ...any)
}

// openUsageJournal opens st's journal and returns the records an earlier pass left in it, oldest first. When it cannot
// be read, or the state's own usage cannot, it is left as it is and the pass keeps its usage in memory only (a nil
// journal). Call it with st's lock held.
func openUsageJournal(st *store.Store, now func() time.Time, logf func(string, ...any)) (*usageJournal, []usageDelta) {
	last, err := st.UsageJournalSeq()
	if err != nil {
		logf("daily usage journal not opened, this pass keeps its usage in memory only: %v", err)
		return nil, nil
	}
	j := &usageJournal{path: filepath.Join(st.Dir, DailyCheckpointRoot, dailyUsageFile), last: last, now: now, logf: logf}
	var left []usageDelta
	_, rep, err := readDailyJSONLReport(j.path, func(r dailyCkptRecord) {
		if r.Kind != "usage" || r.Seq <= 0 || r.Usage == nil {
			return
		}
		j.last = max(j.last, r.Seq)
		left = append(left, usageDelta{day: r.Usage.Day, step: r.Step, in: r.Usage.In, out: r.Usage.Out,
			cacheRead: r.Usage.CacheRead, cacheWrite: r.Usage.CacheWrite, seq: r.Seq})
	})
	if err != nil {
		logf("daily usage journal unreadable, this pass keeps its usage in memory only: %v", err)
		return nil, nil
	}
	if rep.skipped > 0 || rep.cut > 0 {
		logf("daily usage journal: %d unreadable line(s) skipped, %d byte(s) of a torn last line cut, %d record(s) kept", rep.skipped, rep.cut, len(left))
	}
	return j, left
}

// append numbers d and writes it.
func (j *usageJournal) append(d *usageDelta) {
	if j == nil || j.failed {
		return
	}
	j.last++
	d.seq = j.last
	b, err := json.Marshal(dailyCkptRecord{Seq: d.seq, Kind: "usage", Step: d.step, At: j.now().UTC().Format(time.RFC3339),
		Usage: &ckptUsage{Day: d.day, In: d.in, Out: d.out, CacheRead: d.cacheRead, CacheWrite: d.cacheWrite}})
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(j.path), 0o700); err == nil {
			err = appendSync(j.path, append(b, '\n'))
		}
	}
	if err != nil {
		j.failed = true
		j.logf("daily usage journal not written, the pass goes on without it: %v", err)
	}
}

// clear removes the journal: a saved state holds every record of it.
func (j *usageJournal) clear() {
	if j == nil {
		return
	}
	if err := os.Remove(j.path); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			j.logf("daily usage journal not removed: %v", err) // the state's rows hold its numbers: nothing is noted twice
		}
		return
	}
	_ = store.SyncDir(filepath.Dir(j.path))
}
