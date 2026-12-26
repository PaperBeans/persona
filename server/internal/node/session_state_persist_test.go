//go:build !node_shard || node_session

package node

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// An older record whose persistence is blocked must not reach the durable store after a newer launcher switch. Every
// writer releases state.mu around the callback so reads can proceed, while the persistence sequence keeps the switch
// from committing and writing ahead of the older callback.
func TestStatePersistenceSerializesOlderWritesBeforeSwitches(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000867"
	started := time.Now().UTC()
	older := sessionState{Launcher: "older-launcher", Model: "older-model", Cwd: "/older", Pane: "older-pane",
		StartedAt: started, ModelRecovery: &proto.ModelRecovery{From: "configured-model", To: "recovery-model"}}
	newer := sessionState{Launcher: "newer-launcher", Model: "newer-model", Cwd: "/newer", Pane: "newer-pane",
		StartedAt: started.Add(time.Minute)}
	tests := []struct {
		name       string
		writeOlder func(*stateFile)
	}{
		{name: "put", writeOlder: func(s *stateFile) { s.put(id, older) }},
		{name: "update", writeOlder: func(s *stateFile) {
			s.update(id, func(v *sessionState) bool { v.AppMode = "older-mode"; return true })
		}},
		{name: "adoptSwitch", writeOlder: func(s *stateFile) { s.adoptSwitch(id, older) }},
		{name: "restoreLaunch", writeOlder: func(s *stateFile) { s.restoreLaunch(id, older, true, "") }},
		{name: "setUltracode", writeOlder: func(s *stateFile) {
			s.setUltracode(id, ultracodeRecord{Since: started, Value: ultraBool(true), At: started})
		}},
		{name: "setPane", writeOlder: func(s *stateFile) { s.setPane(id, older.Pane) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newState()
			initial := older
			initial.Launcher, initial.Model, initial.Cwd, initial.Pane = "initial-launcher", "initial-model", "/initial", "initial-pane"
			s.Sessions[id] = initial

			oldStarted := make(chan struct{})
			releaseOld := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(releaseOld) })
			defer unblock()
			var mu sync.Mutex
			var callbacks atomic.Int32
			var durable []sessionState
			s.persist = func(_ string, v sessionState) {
				if callbacks.Add(1) == 1 {
					close(oldStarted)
					<-releaseOld
				}
				mu.Lock()
				durable = append(durable, v)
				mu.Unlock()
			}

			oldDone := make(chan struct{})
			go func() { tc.writeOlder(s); close(oldDone) }()
			awaitState(t, oldStarted, "the older write did not reach persistence")
			secondCalling := make(chan struct{})
			secondDone := make(chan struct{})
			go func() {
				close(secondCalling)
				s.adoptSwitch(id, newer)
				close(secondDone)
			}()
			<-secondCalling
			select {
			case <-secondDone: // the unordered implementation commits and persists the switch here
			case <-time.After(200 * time.Millisecond): // a serialized switch waits for the older callback
			}

			readDone := make(chan struct{})
			go func() { s.get(id); close(readDone) }()
			awaitState(t, readDone, "a state read blocked behind the older persistence callback")
			unblock()
			awaitState(t, oldDone, "the older write did not finish")
			awaitState(t, secondDone, "the switch write did not finish")

			memory, _ := s.get(id)
			requireLaunchState(t, "memory", memory, newer)
			if memory.ModelRecovery == nil || memory.ModelRecovery.To != "recovery-model" {
				t.Fatalf("the switch lost model recovery: %+v", memory.ModelRecovery)
			}
			if len(durable) != 2 { // both writers are done
				t.Fatalf("persistence callback count = %d, want 2", len(durable))
			}
			last := durable[1]
			requireLaunchState(t, "durable", last, memory)
			reloaded := newState()
			reloaded.merge(map[string]sessionState{id: last})
			restored, _ := reloaded.get(id)
			requireLaunchState(t, "reloaded", restored, memory)
		})
	}
}

func awaitState(t *testing.T, done <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal(failure)
	}
}

func requireLaunchState(t *testing.T, where string, got, want sessionState) {
	t.Helper()
	if got.Launcher != want.Launcher || got.Model != want.Model || got.Cwd != want.Cwd || got.Pane != want.Pane {
		t.Fatalf("%s launch state = {%q %q %q %q}, want {%q %q %q %q}", where,
			got.Launcher, got.Model, got.Cwd, got.Pane, want.Launcher, want.Model, want.Cwd, want.Pane)
	}
}

type stateRPCBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *stateRPCBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

// statePuts decodes the records of the state.put notifications written so far.
func (b *stateRPCBuffer) statePuts(t *testing.T) (puts []sessionState) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for line := range bytes.Lines(b.b.Bytes()) {
		var event struct {
			Event  string
			Params struct{ State sessionState }
		}
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("decode RPC line: %v", err)
		}
		if event.Event == "state.put" {
			puts = append(puts, event.Params.State)
		}
	}
	return puts
}

// This uses the production Node.persistState and rpc.Peer.Notify path. The old record is still being JSON-encoded
// when the smaller switch record reaches the writer semaphore; the semaphore alone does not restore mutation order.
func TestStatePersistenceOrdersActualRPCNotifications(t *testing.T) {
	wire := new(stateRPCBuffer)
	n := &Node{state: newState()}
	n.peer = rpc.New("n", wire)
	n.state.persist = n.persistState
	const id = "00000000-0000-4000-8000-000000000001"
	n.state.Sessions[id] = sessionState{Launcher: "initial", Cwd: "/tmp", StartedAt: time.Now()}
	old := sessionState{Launcher: "claude", Model: "claude-sonnet-5-5", Cwd: "/tmp", StartedAt: time.Now(),
		PendingHandoff: &pendingHandoff{Text: strings.Repeat("handoff", 4<<20)}}
	oldDone := make(chan struct{})
	go func() {
		n.state.put(id, old)
		close(oldDone)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		current, _ := n.state.get(id)
		if current.Launcher == "claude" {
			break // put committed its old snapshot and released state.mu
		}
		if time.Now().After(deadline) {
			t.Fatal("the older put did not commit its in-memory snapshot")
		}
		runtime.Gosched()
	}
	n.state.adoptSwitch(id, sessionState{Launcher: "codex", Model: "gpt-5.3-codex", Cwd: "/private/tmp",
		StartedAt: old.StartedAt.Add(time.Minute)})
	<-oldDone
	current, _ := n.state.get(id)
	if current.Launcher != "codex" {
		t.Fatalf("in-memory launcher = %q, want codex", current.Launcher)
	}
	puts := wire.statePuts(t)
	if len(puts) != 2 {
		t.Fatalf("state.put count = %d, want 2", len(puts))
	}
	if puts[1].Launcher != current.Launcher {
		t.Fatalf("wire leaves durable launcher %q; memory has %q", puts[1].Launcher, current.Launcher)
	}
}

// Restrictions that arrive before the session has a record, or with a switch, are in what the hub is sent.
func TestStatePersistenceSendsPendingRestrictions(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000002"
	row := sessionState{Launcher: "claude", Cwd: "/tmp", StartedAt: time.Now().UTC()}
	pending := &proto.BoundaryConstraints{NoGitPushMerge: true}
	switched, both := row, &proto.BoundaryConstraints{NoGitPushMerge: true, NoOutwardSend: true}
	switched.BoundaryConstraints = &proto.BoundaryConstraints{NoOutwardSend: true}
	for name, tc := range map[string]struct {
		write func(*stateFile)
		want  *proto.BoundaryConstraints
	}{
		"create":            {func(s *stateFile) { s.updateOrCreate(id, row, func(*sessionState) bool { return true }) }, pending},
		"load":              {func(s *stateFile) { s.merge(map[string]sessionState{id: row}) }, pending},
		"load over record":  {func(s *stateFile) { s.Sessions[id] = row; s.merge(map[string]sessionState{id: row}) }, pending},
		"switch, no record": {func(s *stateFile) { s.adoptSwitch(id, row) }, pending},
		"switch":            {func(s *stateFile) { s.put(id, row); s.adoptSwitch(id, switched) }, both},
		"switch without":    {func(s *stateFile) { s.put(id, row); s.adoptSwitch(id, row) }, pending},
		"revoke":            {func(s *stateFile) { s.revokeGuest(id, guestMeeting) }, pending},
		"delete":            {func(s *stateFile) { s.setProvisionalGuestRoom(id, "room"); s.delete(id) }, pending},
	} {
		t.Run(name, func(t *testing.T) {
			wire, n := new(stateRPCBuffer), &Node{state: newState()}
			n.peer, n.state.persist = rpc.New("n", wire), n.persistState
			n.state.setBoundaryConstraints(id, pending)
			n.state.setContentTaint(id, &proto.ContentTaint{SourceClass: proto.TaintSourceWeb}, false)
			tc.write(n.state)
			puts := wire.statePuts(t)
			if len(puts) == 0 {
				t.Fatal("nothing was sent to the hub")
			}
			sent := puts[len(puts)-1]
			if !sent.BoundaryConstraints.Equal(tc.want) || !sent.ContentTaint.Active() {
				t.Errorf("sent boundary %+v, taint %+v; want %+v and the web taint", sent.BoundaryConstraints, sent.ContentTaint, tc.want)
			}
			if bc, ct := n.state.boundaryConstraints(id), n.state.contentTaint(id); !bc.Equal(tc.want) || !ct.Active() {
				t.Errorf("memory boundary %+v, taint %+v; want %+v and the web taint", bc, ct, tc.want)
			}
			if stored, ok := n.state.get(id); ok {
				got, _ := json.Marshal(sent)
				if want, _ := json.Marshal(stored); !bytes.Equal(got, want) {
					t.Errorf("sent %s\nstored %s", got, want)
				}
			}
		})
	}
}
