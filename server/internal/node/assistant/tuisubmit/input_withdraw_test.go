//go:build unix

package tuisubmit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// withdrawFixture runs the bridge's submit loop over an accepted queue.
type withdrawFixture struct {
	*inputFixture
	journal *InputJournal
	waiting *Waiting
	inputs  chan []byte
	mu      sync.Mutex
	typed   []string
	reports []devicewire.ModelInputReport
	notes   int
	last    []string
}

func newWithdrawFixture(t *testing.T, tracked bool, ids ...string) *withdrawFixture {
	f := &withdrawFixture{inputFixture: newInputFixture(t), inputs: make(chan []byte, 256)}
	if tracked {
		f.journal = f.open()
	}
	f.waiting = NewWaiting(f.journal, f.inputFixture.journal, func(tokens []string, _ string) { f.last = tokens })
	for _, id := range ids {
		line := f.accept(id)
		f.waiting.Add(line)
		f.inputs <- line
	}
	return f
}

func (f *withdrawFixture) withdraw(id string, want bool) {
	f.t.Helper()
	reports, ok, err := f.waiting.Withdraw("token-" + id)
	if err != nil || ok != want {
		f.t.Fatalf("withdraw %s = %v, %v; want %v", id, ok, err, want)
	}
	if want && f.journal != nil && (len(reports) != 1 || reports[0].State != devicewire.ModelInputCancelled) {
		f.t.Fatalf("reports %+v", reports)
	}
}

// run types until the loop drained its input. typing runs inside each message's typing.
func (f *withdrawFixture) run(ctx context.Context, typing func(id string) error) {
	close(f.inputs)
	NewSubmitter(f.journal, f.inputFixture.journal, InputPane{}).Typing("", func(_ context.Context, text string) error {
		id, _, _ := strings.Cut(text, "\n")
		f.mu.Lock()
		f.typed = append(f.typed, id)
		f.mu.Unlock()
		if typing != nil {
			return typing(id)
		}
		return nil
	}, func() string { return f.session }).Withdrawing(f.waiting).Telling(io.Discard, func(r []devicewire.ModelInputReport) {
		f.reports = append(f.reports, r...)
	}, func(_ error, n int) { f.notes += n }).Loop(ctx, nil, f.inputs)
}

func (f *withdrawFixture) line(id, token string) []byte {
	return []byte(strings.TrimSuffix(string(f.inputFixture.line(id, token)), "}") + `,"type":"user","message":{"content":"` + id + `"}}`)
}

func (f *withdrawFixture) accept(id string) []byte {
	line := f.line(id, "token-"+id)
	if err := AcceptInput(f.inputFixture.journal, line); err != nil {
		f.t.Fatal(err)
	}
	return line
}

// replayed is what the next process would type.
func (f *withdrawFixture) replayed() []string {
	f.t.Helper()
	if f.journal != nil {
		_ = f.journal.Close()
	}
	j, lines, _, err := PrepareInputJournal(context.Background(), f.inputFixture.journal)
	if err != nil {
		f.t.Fatal(err)
	}
	defer j.Close()
	var ids []string
	for _, l := range lines {
		in, _ := ownedInput(l)
		ids = append(ids, in.ID)
	}
	return ids
}

// Only the named message goes; the others keep their order, and a restart replays none of it.
func TestWithdrawnInputIsNeverTyped(t *testing.T) {
	for _, tracked := range []bool{true, false} {
		t.Run(fmt.Sprint("tracked=", tracked), func(t *testing.T) {
			f := newWithdrawFixture(t, tracked, "a", "b", "c")
			f.withdraw("b", true)
			if !slices.Equal(f.last, []string{"token-a", "token-c"}) {
				t.Fatalf("waiting %q", f.last)
			}
			f.withdraw("b", false)
			f.run(t.Context(), nil)
			if !slices.Equal(f.typed, []string{"a", "c"}) || f.notes != 0 {
				t.Fatalf("typed %q, %d undelivered", f.typed, f.notes)
			}
			if got := f.replayed(); slices.Contains(got, "b") {
				t.Fatalf("replayed %q", got)
			}
		})
	}
}

// A process that ends before typing leaves what waited to the next one, without the withdrawn message.
func TestWithdrawnInputIsNotReplayed(t *testing.T) {
	for _, tracked := range []bool{true, false} {
		t.Run(fmt.Sprint("tracked=", tracked), func(t *testing.T) {
			f := newWithdrawFixture(t, tracked, "a", "b", "c")
			f.withdraw("b", true)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			f.run(ctx, nil)
			if got := f.replayed(); len(f.typed) != 0 || !slices.Equal(got, []string{"a", "c"}) {
				t.Fatalf("typed %q, replayed %q", f.typed, got)
			}
		})
	}
}

// From the first keystroke on nothing can be taken back, also when the typing fails.
func TestInputBeingTypedCannotBeWithdrawn(t *testing.T) {
	f := newWithdrawFixture(t, true, "a", "b", "c")
	f.run(t.Context(), func(id string) error {
		f.withdraw(id, false)
		if id == "a" {
			f.withdraw("b", true)
			return errors.New("the box took nothing")
		}
		return nil
	})
	f.withdraw("c", false)
	if !slices.Equal(f.typed, []string{"a"}) || f.notes != 2 { // c waited behind a, as before
		t.Fatalf("typed %q, %d undelivered", f.typed, f.notes)
	}
	for _, r := range f.reports {
		if r.ClientMsgID == "b" {
			t.Fatalf("the withdrawn message was reported again: %+v", f.reports)
		}
	}
}

// Withdraw and the start of typing race on many messages: each one is typed or withdrawn, never both or neither.
func TestWithdrawRacesTyping(t *testing.T) {
	var ids []string
	for i := range 60 {
		ids = append(ids, fmt.Sprint("m", i))
	}
	f := newWithdrawFixture(t, false, ids...)
	done := make(chan map[string]bool)
	go func() {
		back := map[string]bool{}
		for _, id := range slices.Backward(ids) {
			_, ok, err := f.waiting.Withdraw("token-" + id)
			back[id] = ok && err == nil
		}
		done <- back
	}()
	f.run(t.Context(), nil)
	back := <-done
	for _, id := range ids {
		if back[id] == slices.Contains(f.typed, id) {
			t.Fatalf("%s: withdrawn=%v, typed=%v", id, back[id], !back[id])
		}
	}
	if !slices.IsSortedFunc(f.typed, func(a, b string) int { return slices.Index(ids, a) - slices.Index(ids, b) }) {
		t.Fatalf("typed out of order: %q", f.typed)
	}
}

// When the accepted file may still be there, nothing was withdrawn: a restart after it was reachable again would type it.
func TestWithdrawalRefusedWhenItsFileStays(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores the directory's mode")
	}
	for _, tracked := range []bool{true, false} {
		for _, mode := range []os.FileMode{0o500, 0} {
			t.Run(fmt.Sprintf("tracked=%v mode=%o", tracked, mode), func(t *testing.T) {
				f := newWithdrawFixture(t, tracked, "a", "b", "c")
				path := f.inputFixture.journal
				if err := os.Chmod(acceptedDir(path), mode); err != nil {
					t.Fatal(err)
				}
				_, ok, err := f.waiting.Withdraw("token-b")
				if e := os.Chmod(acceptedDir(path), 0o700); e != nil {
					t.Fatal(e)
				}
				if ok || err == nil || !slices.Equal(f.last, []string{"token-a", "token-b", "token-c"}) {
					t.Fatalf("withdrawn %v, %v, waiting %q", ok, err, f.last)
				}
				f.withdraw("b", true) // it can be asked for again
				if tracked {          // and the hub's receipt drops the record without bringing it back
					if _, err := FlushInputReports(t.Context(), path, func(context.Context, devicewire.ModelInputReport) error { return nil }); err != nil {
						t.Fatal(err)
					}
				}
				f.withdraw("c", true)
				if got := f.replayed(); !slices.Equal(got, []string{"a"}) {
					t.Fatalf("replayed %q", got)
				}
			})
		}
	}
}
