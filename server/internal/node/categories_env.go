package node

import (
	"cmp"

	nodeassistant "github.com/nwverse/persona/server/internal/node/assistant"
	"github.com/nwverse/persona/server/internal/node/runtimeextras"
)

// The information categories of an assistant process's conversation (#13246, docs/extensions/extensions.md
// "Assistant"): next to PERSONA_SPACE and PERSONA_TRACK_KIND, the process gets PERSONA_CATEGORIES. Pure normalization,
// env extraction and strictness rules live in internal/node/assistant/categories.go; this file keeps only Node's lock
// and per-session state map.

const categoriesEnv = nodeassistant.CategoriesEnv

// sessionCategoriesState is the last manager-attested categories state for one assistant conversation.
type sessionCategoriesState struct {
	value string
	known bool
}

func categoriesValue(cats []string) (string, bool) { return nodeassistant.CategoriesValue(cats) }

// setSessionCategories records the manager-attested categories for conversation id (assistant.send, session.send,
// assistant.model). An older manager that sends neither categories nor categories_unknown leaves existing state alone.
func (n *Node) setSessionCategories(id string, cats *[]string, unknown bool) {
	if id == "" || (!unknown && cats == nil) {
		return
	}
	var st sessionCategoriesState
	if !unknown && cats != nil {
		st.value, st.known = categoriesValue(*cats)
	}
	n.mu.Lock()
	if n.assistantState.assistantCategories == nil {
		n.assistantState.assistantCategories = map[string]sessionCategoriesState{}
	}
	n.assistantState.assistantCategories[id] = st
	n.mu.Unlock()
}

// failClosedUnattestedSessionCategories marks conversation id's categories as unknown (PERSONA_CATEGORIES unset)
// when recovery or cold start has no fresh manager attestation and no prior session state on this node.
func (n *Node) failClosedUnattestedSessionCategories(id string) {
	if id == "" {
		return
	}
	n.mu.Lock()
	if n.assistantState.assistantCategories == nil {
		n.assistantState.assistantCategories = map[string]sessionCategoriesState{}
	}
	if _, ok := n.assistantState.assistantCategories[id]; !ok {
		n.assistantState.assistantCategories[id] = sessionCategoriesState{}
	}
	n.mu.Unlock()
}

func (n *Node) processCategoriesLocked(cwd, session string) sessionCategoriesState {
	key := assistantPrepareDir(cwd)
	if session != "" {
		if st, ok := n.assistantState.assistantCategories[session]; ok {
			return st
		}
	}
	prep := n.assistantPrepared[key]
	return sessionCategoriesState{value: prep.categories, known: prep.categoriesKnown}
}

func (n *Node) processCategories(cwd, session string) (string, bool) {
	n.mu.Lock()
	st := n.processCategoriesLocked(cwd, session)
	n.mu.Unlock()
	return st.value, st.known
}

func categoriesFromEnv(env []string) sessionCategoriesState {
	v, ok := nodeassistant.CategoriesFromEnv(env)
	return sessionCategoriesState{value: v, known: ok}
}

func categoriesStricter(have, want sessionCategoriesState) bool {
	return nodeassistant.CategoriesStricter(have.value, have.known, want.value, want.known)
}

func (n *Node) categoriesStale(p *assistantProc, cwd string) bool {
	if p == nil || p.guest {
		return false
	}
	n.mu.Lock()
	want := n.processCategoriesLocked(cmp.Or(cwd, p.cwd), p.id)
	n.mu.Unlock()
	return categoriesStricter(p.categories, want)
}

func (n *Node) categoriesStaleSpareLocked(p *assistantProc) bool {
	if p == nil || p.guest {
		return false
	}
	return p.categories != n.processCategoriesLocked(p.cwd, "")
}

func (n *Node) categoriesChangeWord(p *assistantProc, cwd string) string {
	n.mu.Lock()
	want := n.processCategoriesLocked(cmp.Or(cwd, p.cwd), p.id)
	n.mu.Unlock()
	return runtimeextras.CategoriesChangeWord(p.categories.value, p.categories.known, want.value, want.known, categoriesStricter(p.categories, want))
}
