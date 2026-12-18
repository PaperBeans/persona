package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/sessionauth"
	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// pageRoutineDependentTools are the tools whose listing depends on whether a conversation is a page routine's run.
var pageRoutineDependentTools = []string{views.PageToolName, "notify_user", "inbox_post", "phone_notify", assistantwire.ArtifactToolName}

func sortedToolNames(tools []proto.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// delayedWaitsReadFailing fails every read of the schedule's delayed waits while failing is set.
type delayedWaitsReadFailing struct {
	planUpdateStore
	failing *atomic.Bool
}

func (st delayedWaitsReadFailing) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == schedule.DelayedWaitsKey && st.failing.Load() {
		return false, errors.New("database unavailable")
	}
	return st.planUpdateStore.Setting(ctx, key, out)
}

// TestPageRoutineIdentityFailureKeepsOtherTools: when the page routine lookup cannot read the schedule's delayed waits,
// only the page-routine-dependent tools fail closed. Every other tool is still listed (without a revision, so the list
// is not cached), and a page write is still refused (#34674).
func TestPageRoutineIdentityFailureKeepsOtherTools(t *testing.T) {
	st := delayedWaitsReadFailing{planUpdateStore: planUpdateStore{&planMemStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}}, failing: &atomic.Bool{}}
	s, _, _ := newSupervisedServiceOn(t, st)
	ctx := context.Background()
	list := func() ([]proto.Tool, error) {
		return s.sessionMCPToolsVisible(ctx, "server", "conv1", true, false, s.toolVisibilityDecision(ctx, "server", "conv1", true), "en")
	}
	healthy, err := list()
	if err != nil || len(healthy) == 0 {
		t.Fatalf("healthy list: %v err=%v", sortedToolNames(healthy), err)
	}
	if !slices.ContainsFunc(healthy, func(tool proto.Tool) bool { return slices.Contains(pageRoutineDependentTools, tool.Name) }) {
		t.Fatalf("healthy list has no page-routine-dependent tool to remove: %v", sortedToolNames(healthy))
	}
	want := sortedToolNames(slices.DeleteFunc(slices.Clone(healthy), func(tool proto.Tool) bool {
		return slices.Contains(pageRoutineDependentTools, tool.Name)
	}))

	st.failing.Store(true)
	got, err := list()
	var identity *sessionauth.PageRoutineAuthorization
	if !errors.As(err, &identity) {
		t.Fatalf("listing err = %v, want the page routine identity failure", err)
	}
	if !slices.Equal(sortedToolNames(got), want) {
		t.Fatalf("tools while the identity is unavailable = %v, want the healthy list without the page-routine tools %v", sortedToolNames(got), want)
	}
	if names := sortedToolNames(s.ToolsFor(ctx, "server", "conv1")); len(names) == 0 || slices.ContainsFunc(names, func(name string) bool {
		return slices.Contains(pageRoutineDependentTools, name)
	}) {
		t.Fatalf("ToolsFor while the identity is unavailable = %v", names)
	}
	answer := s.sessionMCPToolsSince(ctx, "server", "conv1", true, false, "")
	if answer["revision"] != nil || answer["error"] != nil {
		t.Fatalf("discovery while the identity is unavailable is cacheable or failed: %v", answer)
	}
	tools, _ := answer["tools"].([]proto.Tool)
	if !slices.Equal(sortedToolNames(tools), want) {
		t.Fatalf("discovered tools = %v, want %v", sortedToolNames(tools), want)
	}

	patch := json.RawMessage(`{"action":"patch","id":"pg_0000000000000001","reading":{"value":1}}`)
	if _, err := s.viewsComp().ToolPage(ctx, "server", "conv1", patch); !errors.As(err, &identity) {
		t.Fatalf("page write while the identity is unavailable: err = %v, want the identity refusal", err)
	}
}
