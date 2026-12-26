package channelpace_test

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/channelpace"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// TestRapidPersonaStartedOracle pins the fail-closed provenance predicate against
// an independent boolean specification across every combination of visitor/guest
// restriction, node state, manager launch records, custody rows, and origins.
func TestRapidPersonaStartedOracle(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		hasMachine := rapid.Bool().Draw(rt, "hasMachine")
		hasSession := rapid.Bool().Draw(rt, "hasSession")
		restricted := rapid.Bool().Draw(rt, "restricted")
		nodeFound := rapid.Bool().Draw(rt, "nodeFound")
		nodeOwned := rapid.Bool().Draw(rt, "nodeOwned")
		nodeErr := rapid.Bool().Draw(rt, "nodeErr")
		fallbackOwned := rapid.Bool().Draw(rt, "fallbackOwned")
		subagent := rapid.Bool().Draw(rt, "subagent")
		custodyFound := rapid.Bool().Draw(rt, "custodyFound")
		custodyResolved := rapid.Bool().Draw(rt, "custodyResolved")
		origins := []string{"", "todo", "assistant_start", "dispatch", "a2a", "spawned"}
		custodyOrigin := origins[rapid.IntRange(0, len(origins)-1).Draw(rt, "custodyOrigin")]
		originFound := rapid.Bool().Draw(rt, "originFound")
		originByStart := rapid.Bool().Draw(rt, "originByStart")
		originVisitor := rapid.Bool().Draw(rt, "originVisitor")
		originMatches := rapid.Bool().Draw(rt, "originMatches")
		starting := rapid.Bool().Draw(rt, "starting")

		h := &fakeProvenanceHost{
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
		machine, session := "", ""
		if hasMachine {
			machine = "mac"
		}
		if hasSession {
			session = "s1"
		}
		key := [2]string{"mac", "s1"}
		h.restricted[key] = restricted
		if nodeErr {
			h.nodeErr[key] = true
		} else if nodeFound {
			h.nodeSessions[key] = proto.Session{SessionID: "s1", StartedByPersona: nodeOwned}
		}
		if fallbackOwned {
			h.ledger.UpdateNodeOwned("mac", []proto.Session{{SessionID: "s1", StartedByPersona: true}})
		}
		h.subagentLaunch[key] = subagent
		h.custodyFound[key] = custodyFound
		h.custodyResolved[key] = custodyResolved
		h.custodyOrigin[key] = custodyOrigin
		h.originFound["s1"] = originFound
		h.originByStart["s1"] = originByStart
		h.originVisitor["s1"] = originVisitor
		if originMatches {
			h.originMachine["s1"] = "mac"
		} else {
			h.originMachine["s1"] = "other-machine"
		}
		h.starting[key] = starting

		want := false
		if hasMachine && hasSession && !restricted && !(originFound && originVisitor) {
			nodeVerified := (!nodeErr && nodeFound && nodeOwned) || (!nodeErr && !nodeFound && fallbackOwned)
			custodyVerified := custodyFound && (custodyResolved || (custodyOrigin != "" && custodyOrigin != "todo"))
			originVerified := originFound && originByStart && originMatches
			want = nodeVerified || subagent || custodyVerified || originVerified || starting
		}
		if got := channelpace.PersonaStarted(context.Background(), h, machine, session); got != want {
			rt.Fatalf("PersonaStarted=%v, want %v (restricted=%v nodeFound=%v nodeOwned=%v nodeErr=%v fallback=%v subagent=%v custodyFound=%v custodyResolved=%v custodyOrigin=%q originFound=%v originByStart=%v visitor=%v match=%v starting=%v)",
				got, want, restricted, nodeFound, nodeOwned, nodeErr, fallbackOwned, subagent, custodyFound, custodyResolved, custodyOrigin, originFound, originByStart, originVisitor, originMatches, starting)
		}
	})
}
