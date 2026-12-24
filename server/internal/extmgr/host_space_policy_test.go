package extmgr

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/exttools"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/healthhost"
	"github.com/nwverse/persona/server/internal/identity"
)

type hostAdmitCall struct {
	extensionID string
	tool        string
	call        exttools.SpaceCall
	binding     exttools.SpaceBinding
}

func healthHostFixture(t *testing.T) (offeredTool, extension.Record, exttools.SpaceBinding) {
	t.Helper()
	installed := time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC)
	record := extension.Record{
		ID: healthhost.ProviderID, Enabled: true, InstalledAt: installed,
	}
	binding := exttools.NewSpaceBinding(
		identity.SpaceHealth, identity.SpaceHealth, record.ID,
		db.ExtensionInstallationScope(record.StorageKey(), installed),
	)
	tool := offeredTool{
		ext:  &extension.Extension{Record: record, Manifest: &extension.Manifest{}},
		item: extension.MCPToolItem{ID: healthhost.DeviceQueryTool},
	}
	return tool, record, binding
}

func newHostSpaceManager(admit bool) (*Manager, *[]hostAdmitCall) {
	var calls []hostAdmitCall
	h := &Manager{opts: Options{
		HostSpaceBound: func(extensionID, toolID string) bool {
			return extensionID == healthhost.ProviderID &&
				slices.Contains(healthhost.DeviceToolNames(), toolID)
		},
		HostSpaceAdmit: func(_ context.Context, extensionID, toolID string, call exttools.SpaceCall, binding exttools.SpaceBinding) bool {
			calls = append(calls, hostAdmitCall{extensionID, toolID, call, binding})
			return admit
		},
	}}
	return h, &calls
}

func TestHostSpaceAllowsDelegatesClaimPolicyWithEvidence(t *testing.T) {
	tool, _, binding := healthHostFixture(t)
	h, calls := newHostSpaceManager(true)
	call := exttools.NewSpaceCall(true, identity.SpaceHealth, true, "conv-1", false, false)

	if !h.hostSpaceAllows(context.Background(), tool, call, binding) {
		t.Fatal("claimed health conversation with live binding must be allowed")
	}
	if len(*calls) != 1 {
		t.Fatalf("admit calls = %d", len(*calls))
	}
	got := (*calls)[0]
	if got.extensionID != healthhost.ProviderID || got.tool != healthhost.DeviceQueryTool {
		t.Fatalf("admit target = %s/%s", got.extensionID, got.tool)
	}
	if got.call != call {
		t.Fatalf("evidence = %+v, want %+v", got.call, call)
	}
	if got.binding.Installation() != binding.Installation() || got.binding.Space() != identity.SpaceHealth {
		t.Fatalf("binding forwarded = %+v", got.binding)
	}
}

func TestHostSpaceAllowsRequiresExactLiveRecord(t *testing.T) {
	tool, record, binding := healthHostFixture(t)
	h, calls := newHostSpaceManager(true)

	// Stale generation: the plugin reinstalled, so the binding no longer matches the live record.
	stale := record
	stale.InstalledAt = record.InstalledAt.Add(time.Hour)
	staleTool := offeredTool{ext: &extension.Extension{Record: stale}, item: tool.item}
	if h.hostSpaceAllows(context.Background(), staleTool, healthSpaceCall(), binding) {
		t.Fatal("reinstalled generation must be denied before the domain admit hook")
	}
	if len(*calls) != 0 {
		t.Fatal("admit hook must not run for a stale record")
	}

	disabled := record
	disabled.Enabled = false
	disabledTool := offeredTool{ext: &extension.Extension{Record: disabled}, item: tool.item}
	if h.hostSpaceAllows(context.Background(), disabledTool, healthSpaceCall(), binding) {
		t.Fatal("disabled install must be denied")
	}

	// The domain policy itself can deny even with a matching record and binding.
	denyH, denyCalls := newHostSpaceManager(false)
	if denyH.hostSpaceAllows(context.Background(), tool, healthSpaceCall(), binding) {
		t.Fatal("domain admit false must deny")
	}
	if len(*denyCalls) != 1 {
		t.Fatal("domain admit is the shared predicate and must be consulted")
	}
}

func TestHostSpaceToolClassificationIsStaticAndNarrow(t *testing.T) {
	tool, _, _ := healthHostFixture(t)
	h, _ := newHostSpaceManager(true)
	if !h.hostSpaceTool(tool) {
		t.Fatal("health device tool must be host-space classified")
	}

	legacy := tool
	legacy.item = extension.MCPToolItem{ID: healthhost.Tool}
	if h.hostSpaceTool(legacy) {
		t.Fatal("legacy health_intake keeps the assistant root's own wiring and is not host-classified here")
	}

	other := tool
	other.ext = &extension.Extension{Record: extension.Record{
		ID: "lookalike-health", Enabled: true, InstalledAt: time.Now(),
	}}
	if h.hostSpaceTool(other) {
		t.Fatal("another extension must not be classified as the builtin Health space tool")
	}

	manifestBound := tool
	manifestBound.item = extension.MCPToolItem{ID: "some_track_tool"}
	if h.hostSpaceTool(manifestBound) {
		t.Fatal("non-device plugin tool must not use the host-space path")
	}
}

func healthSpaceCall() exttools.SpaceCall {
	return exttools.NewSpaceCall(true, identity.SpaceHealth, true, "conv-1", false, false)
}

func TestScopeAllowsHostSpaceMatrix(t *testing.T) {
	tool, _, binding := healthHostFixture(t)
	h, calls := newHostSpaceManager(true)

	allowed := mcpCallScope{marked: true, known: true, space: identity.SpaceHealth, session: "conv-1", binding: binding}
	if !h.scopeAllows(context.Background(), allowed, tool, true) {
		t.Fatal("owner assistant in Health space allowed")
	}

	cases := []struct {
		name      string
		scope     mcpCallScope
		assistant bool
	}{
		{"coding agent", allowed, false},
		{"unknown space", mcpCallScope{marked: true, known: false, session: "c", binding: binding}, true},
		{"main chat", mcpCallScope{marked: true, main: true, binding: binding}, true},
		{"guest", mcpCallScope{marked: true, known: true, space: identity.SpaceHealth, guest: true, binding: binding}, true},
		{"space mismatch", mcpCallScope{marked: true, known: true, space: "travel", session: "c", binding: binding}, true},
		{"empty binding", mcpCallScope{marked: true, known: true, space: identity.SpaceHealth, session: "c"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if h.scopeAllows(context.Background(), tc.scope, tool, tc.assistant) {
				t.Fatalf("scope %+v assistant=%v must be denied", tc.scope, tc.assistant)
			}
		})
	}

	// A false domain verdict denies discovery and execution alike.
	denyH, _ := newHostSpaceManager(false)
	if denyH.scopeAllows(context.Background(), allowed, tool, true) {
		t.Fatal("domain denial must deny scope")
	}
	if len(*calls) != 1 {
		t.Fatalf("admit calls after matrix = %d (only the one allowed case should reach the hook)", len(*calls))
	}
}

func TestMcpToolCallAllowedReadsTrustedContext(t *testing.T) {
	tool, _, binding := healthHostFixture(t)
	h, calls := newHostSpaceManager(true)

	ctx := connector.WithSpaceToolCallScope(
		context.Background(), true, identity.SpaceHealth, true, false, "conv-from-ctx", binding,
	)
	if !h.mcpToolCallAllowed(ctx, true, tool) {
		t.Fatal("context-scoped owner call must be allowed")
	}
	if len(*calls) != 1 || (*calls)[0].call.SessionID() != "conv-from-ctx" || !(*calls)[0].call.Assistant() {
		t.Fatalf("context evidence not forwarded: %+v", *calls)
	}

	// The atomic gate re-runs the same decision for an execution marked as a coding agent.
	if h.mcpToolCallAllowed(ctx, false, tool) {
		t.Fatal("execution with assistant=false must be denied even with a valid context binding")
	}

	// No scope marked (direct in-process manager call) keeps the pre-existing offer-level behavior: the generic
	// allows() path returns true for a marked-absent context; host policy is not consulted.
	if !h.mcpToolCallAllowed(context.Background(), true, tool) {
		t.Fatal("unmarked context follows legacy offer-level eligibility")
	}
}

func TestGenericTrackKindToolKeepsGenericPath(t *testing.T) {
	// A declarative track-kind extension must be decided by spaceOfferAllows, never by the Health host hook.
	record, binding := spaceBindingFixture()
	tool := spaceOfferFixture(record)
	h, calls := newHostSpaceManager(true)

	scope := mcpCallScope{marked: true, known: true, space: binding.Space(), session: "c", binding: binding}
	if !h.scopeAllows(context.Background(), scope, tool, true) {
		t.Fatal("generic spaces-granted track-kind tool should be allowed")
	}
	if len(*calls) != 0 {
		t.Fatal("HostSpaceAdmit must not run for a declarative track-kind tool")
	}
}

func TestInstallationScopeWithoutRegistryFailsClosed(t *testing.T) {
	h := &Manager{}
	if scope, ok := h.InstallationScope(healthhost.ProviderID); ok || scope != "" {
		t.Fatalf("nil registry scope = %q ok=%v", scope, ok)
	}
}
