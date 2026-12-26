package channelpace_test

import (
	"context"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/channelpace"
	"github.com/nwverse/persona/server/internal/proto"
)

type fakeProvenanceHost struct {
	canonical       map[string]string
	restricted      map[[2]string]bool
	nodeSessions    map[[2]string]proto.Session
	nodeErr         map[[2]string]bool
	subagentLaunch  map[[2]string]bool
	custodyFound    map[[2]string]bool
	custodyResolved map[[2]string]bool
	custodyOrigin   map[[2]string]string
	originFound     map[string]bool
	originByStart   map[string]bool
	originVisitor   map[string]bool
	originMachine   map[string]string
	starting        map[[2]string]bool
	ledger          channelpace.Ledger
}

func (f *fakeProvenanceHost) Canonical(m string) string {
	if c, ok := f.canonical[m]; ok {
		return c
	}
	return m
}

func (f *fakeProvenanceHost) sameMachine(a, b string) bool {
	return f.Canonical(a) == f.Canonical(b)
}

func (f *fakeProvenanceHost) SessionRestricted(_ context.Context, machine, session string) bool {
	return f.restricted[[2]string{f.Canonical(machine), session}]
}

func (f *fakeProvenanceHost) ReadNodeSession(machine, session string) (startedByPersona, found, failed bool) {
	key := [2]string{f.Canonical(machine), session}
	if f.nodeErr[key] {
		return false, false, true
	}
	row, ok := f.nodeSessions[key]
	return row.StartedByPersona, ok, false
}

func (f *fakeProvenanceHost) HasSubagentLaunch(_ context.Context, machine, session string) bool {
	return f.subagentLaunch[[2]string{f.Canonical(machine), session}]
}

func (f *fakeProvenanceHost) ReadCustodyLaunch(_ context.Context, machine, session string) (found, hasResolvedLaunch bool, origin string) {
	key := [2]string{f.Canonical(machine), session}
	return f.custodyFound[key], f.custodyResolved[key], f.custodyOrigin[key]
}

func (f *fakeProvenanceHost) ReadStartOrigin(_ context.Context, machine, session string) (found, byStart, visitor, machineMatches bool) {
	if !f.originFound[session] {
		return false, false, false, false
	}
	om := f.originMachine[session]
	return true, f.originByStart[session], f.originVisitor[session], om == "" || f.sameMachine(machine, om)
}

func (f *fakeProvenanceHost) StartingAssistant(machine, session string) bool {
	return f.starting[[2]string{f.Canonical(machine), session}]
}

func (f *fakeProvenanceHost) NodeOwnedFallback(machine, session string) bool {
	return f.ledger.NodeOwned(f.Canonical(machine), session)
}

func TestPersonaStartedFailClosedAndLaunchSources(t *testing.T) {
	base := func() *fakeProvenanceHost {
		return &fakeProvenanceHost{
			restricted:      map[[2]string]bool{},
			nodeSessions:    map[[2]string]proto.Session{},
			nodeErr:         map[[2]string]bool{},
			subagentLaunch:  map[[2]string]bool{},
			custodyFound:    map[[2]string]bool{},
			custodyResolved: map[[2]string]bool{},
			custodyOrigin:   map[[2]string]string{},
			originFound:     map[string]bool{},
			originByStart:   map[string]bool{},
			originVisitor:   map[string]bool{},
			originMachine:   map[string]string{},
			starting:        map[[2]string]bool{},
		}
	}

	t.Run("missing session or machine fails closed", func(t *testing.T) {
		h := base()
		if channelpace.PersonaStarted(context.Background(), h, "mac", "") {
			t.Fatal("empty session_id must fail closed")
		}
		if channelpace.PersonaStarted(context.Background(), h, "", "s1") {
			t.Fatal("empty machine_id must fail closed")
		}
		if channelpace.PersonaStarted(context.Background(), nil, "mac", "s1") {
			t.Fatal("nil host must fail closed")
		}
	})

	t.Run("unverified session stays out of scope", func(t *testing.T) {
		h := base()
		if channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
			t.Fatal("unverified session must fail closed")
		}
	})

	t.Run("independent desktop session on same machine excluded", func(t *testing.T) {
		h := base()
		h.nodeSessions[[2]string{"mac", "s_persona"}] = proto.Session{SessionID: "s_persona", StartedByPersona: true}
		h.nodeSessions[[2]string{"mac", "s1"}] = proto.Session{SessionID: "s1", StartedByPersona: false}
		if !channelpace.PersonaStarted(context.Background(), h, "mac", "s_persona") {
			t.Fatal("node StartedByPersona=true should be admitted")
		}
		if channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
			t.Fatal("independent desktop session with StartedByPersona=false must be excluded")
		}
	})

	t.Run("manual todo custody without resolved launch stays excluded", func(t *testing.T) {
		h := base()
		h.nodeSessions[[2]string{"mac", "s1"}] = proto.Session{SessionID: "s1", StartedByPersona: false}
		h.custodyFound[[2]string{"mac", "s1"}] = true
		h.custodyOrigin[[2]string{"mac", "s1"}] = "todo"
		if channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
			t.Fatal("todo-only custody without resolved launch must not admit a manually linked desktop session")
		}
	})

	t.Run("manager subagent launch record admits before node list catches up", func(t *testing.T) {
		h := base()
		h.subagentLaunch[[2]string{"mac", "s1"}] = true
		if !channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
			t.Fatal("manager subagent launch record must admit Persona-started agent")
		}
	})

	t.Run("durable custody with resolved launch or launch origin admits", func(t *testing.T) {
		h := base()
		h.custodyFound[[2]string{"mac", "s1"}] = true
		h.custodyResolved[[2]string{"mac", "s1"}] = true
		h.custodyOrigin[[2]string{"mac", "s1"}] = "todo"
		if !channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
			t.Fatal("durable custody with ResolvedLaunch must admit")
		}
		h2 := base()
		h2.custodyFound[[2]string{"mac", "s1"}] = true
		h2.custodyOrigin[[2]string{"mac", "s1"}] = "dispatch"
		if !channelpace.PersonaStarted(context.Background(), h2, "mac", "s1") {
			t.Fatal("durable custody with launch origin must admit")
		}
	})

	t.Run("start origin admits owner assistant chat but rejects backfill and visitor", func(t *testing.T) {
		h := base()
		h.originFound["s1"] = true
		h.originByStart["s1"] = true
		h.originMachine["s1"] = "mac"
		if !channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
			t.Fatal("originByStart owner conversation must admit")
		}

		hBackfill := base()
		hBackfill.originFound["s1"] = true
		hBackfill.originByStart["s1"] = false
		hBackfill.originMachine["s1"] = "mac"
		if channelpace.PersonaStarted(context.Background(), hBackfill, "mac", "s1") {
			t.Fatal("backfill origin must fail closed")
		}

		hVisitor := base()
		hVisitor.originFound["s1"] = true
		hVisitor.originByStart["s1"] = true
		hVisitor.originVisitor["s1"] = true
		hVisitor.originMachine["s1"] = "mac"
		if channelpace.PersonaStarted(context.Background(), hVisitor, "mac", "s1") {
			t.Fatal("visitor conversation must not enter owner Persona-started scope")
		}
	})

	t.Run("visitor or restricted session fails closed before every positive ownership signal", func(t *testing.T) {
		for _, markKind := range []struct {
			name string
			mark func(h *fakeProvenanceHost)
		}{
			{
				name: "origin Visitor flag",
				mark: func(h *fakeProvenanceHost) {
					h.originFound["s1"] = true
					h.originByStart["s1"] = true
					h.originVisitor["s1"] = true
					h.originMachine["s1"] = "mac"
				},
			},
			{
				name: "restricted visitor or guest book",
				mark: func(h *fakeProvenanceHost) {
					h.restricted[[2]string{"mac", "s1"}] = true
				},
			},
		} {
			for _, tc := range []struct {
				name  string
				setup func(h *fakeProvenanceHost)
			}{
				{
					name: "node StartedByPersona",
					setup: func(h *fakeProvenanceHost) {
						h.nodeSessions[[2]string{"mac", "s1"}] = proto.Session{SessionID: "s1", StartedByPersona: true}
					},
				},
				{
					name: "node owned fallback",
					setup: func(h *fakeProvenanceHost) {
						h.ledger.UpdateNodeOwned("mac", []proto.Session{{SessionID: "s1", StartedByPersona: true}})
					},
				},
				{
					name: "subagent launch record",
					setup: func(h *fakeProvenanceHost) {
						h.subagentLaunch[[2]string{"mac", "s1"}] = true
					},
				},
				{
					name: "durable custody launch",
					setup: func(h *fakeProvenanceHost) {
						h.custodyFound[[2]string{"mac", "s1"}] = true
						h.custodyResolved[[2]string{"mac", "s1"}] = true
						h.custodyOrigin[[2]string{"mac", "s1"}] = "assistant_start"
					},
				},
				{
					name: "in-flight starting assistant",
					setup: func(h *fakeProvenanceHost) {
						h.starting[[2]string{"mac", "s1"}] = true
					},
				},
				{
					name: "all positive signals combined",
					setup: func(h *fakeProvenanceHost) {
						h.nodeSessions[[2]string{"mac", "s1"}] = proto.Session{SessionID: "s1", StartedByPersona: true}
						h.ledger.UpdateNodeOwned("mac", []proto.Session{{SessionID: "s1", StartedByPersona: true}})
						h.subagentLaunch[[2]string{"mac", "s1"}] = true
						h.custodyFound[[2]string{"mac", "s1"}] = true
						h.custodyResolved[[2]string{"mac", "s1"}] = true
						h.custodyOrigin[[2]string{"mac", "s1"}] = "assistant_start"
						h.starting[[2]string{"mac", "s1"}] = true
					},
				},
			} {
				t.Run(markKind.name+"/"+tc.name, func(t *testing.T) {
					h := base()
					markKind.mark(h)
					tc.setup(h)
					if channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
						t.Fatalf("%s + %s: restricted/visitor session must fail closed", markKind.name, tc.name)
					}
				})
			}
		}
	})

	t.Run("node lookup failure fails closed without stale fallback", func(t *testing.T) {
		h := base()
		h.ledger.UpdateNodeOwned("mac", []proto.Session{{SessionID: "s1", StartedByPersona: true}})
		h.nodeErr[[2]string{"mac", "s1"}] = true
		if channelpace.PersonaStarted(context.Background(), h, "mac", "s1") {
			t.Fatal("node lookup error without manager launch record must fail closed")
		}
	})
}

func TestStartedSessionIDsAndNodeOwnedSnapshot(t *testing.T) {
	var l channelpace.Ledger
	ids := channelpace.StartedSessionIDs([]proto.Session{
		{SessionID: "", StartedByPersona: true},
		{SessionID: "desktop", StartedByPersona: false},
		{SessionID: "p1", StartedByPersona: true},
		{SessionID: "p1", StartedByPersona: true},
		{SessionID: "p2", StartedByPersona: true},
	})
	if !slices.Equal(ids, []string{"p1", "p2"}) {
		t.Fatalf("StartedSessionIDs = %v, want [p1 p2]", ids)
	}

	l.UpdateNodeOwned("mac", []proto.Session{
		{SessionID: "p1", StartedByPersona: true},
		{SessionID: "desktop", StartedByPersona: false},
	})
	if !l.NodeOwned("mac", "p1") || l.NodeOwned("mac", "desktop") || l.NodeOwned("other", "p1") {
		t.Fatal("unexpected NodeOwned state after first snapshot")
	}
	l.UpdateNodeOwned("mac", []proto.Session{{SessionID: "desktop", StartedByPersona: false}})
	if l.NodeOwned("mac", "p1") {
		t.Fatal("NodeOwned should clear sessions no longer listed as StartedByPersona=true")
	}
}
