package healthhost

import "github.com/nwverse/persona/server/internal/identity"

// Tool names of the claimed official Health plugin. The two legacy module tools keep their historical names; the five
// device tools are contributed by the plugin's ToolCatalog. All names are host-stable contracts even though the plugin
// reports the catalog itself.
const (
	DeviceQueryTool    = "health_devices_query"
	TellListTool       = "health_tell_list"
	TellReceiveTool    = "health_tell_receive"
	WorkoutReceiptTool = "health_workout_receipt"
	WorkoutReportTool  = "health_workout_report"
)

// PluginToolNames is the full CLAIMED tool set: the preserved legacy contracts plus the device catalog.
func PluginToolNames() []string {
	return []string{Tool, StrengthTool, DeviceQueryTool, TellListTool, TellReceiveTool,
		WorkoutReceiptTool, WorkoutReportTool}
}

// DeviceToolNames is the catalog subset served by the plugin's devices package.
func DeviceToolNames() []string {
	return []string{DeviceQueryTool, TellListTool, TellReceiveTool, WorkoutReceiptTool, WorkoutReportTool}
}

// ToolEvidence is the trusted caller evidence for a Health tool listing or execution. Every field is derived by the
// Manager from the live session, node attestation and the current installation runtime. Tool arguments can never set
// any of it (no approved, space, conversation or installation value comes from the model call).
type ToolEvidence struct {
	assistant  bool
	space      string
	spaceKnown bool
	sessionID  string
	guest      bool
	visitor    bool
}

// NewToolEvidence builds trusted evidence from the host-derived caller facts.
func NewToolEvidence(assistant bool, space string, spaceKnown bool, sessionID string, guest, visitor bool) ToolEvidence {
	return ToolEvidence{
		assistant: assistant, space: space, spaceKnown: spaceKnown, sessionID: sessionID,
		guest: guest, visitor: visitor,
	}
}

// Assistant marks a Persona assistant conversation; coding agents call with false.
func (e ToolEvidence) Assistant() bool { return e.assistant }

// Space is the run space derived from the live session row or attested working directory.
func (e ToolEvidence) Space() string { return e.space }

// SpaceKnown says the Manager confirmed the space rather than guessing it.
func (e ToolEvidence) SpaceKnown() bool { return e.spaceKnown }

// SessionID is the verified conversation the call belongs to.
func (e ToolEvidence) SessionID() string { return e.sessionID }

// Guest marks a temporary/limited caller.
func (e ToolEvidence) Guest() bool { return e.guest }

// Visitor marks a visitor caller.
func (e ToolEvidence) Visitor() bool { return e.visitor }

// ToolDecision is the single listing/execution verdict. Reason is a stable machine code for tests and telemetry;
// user-facing text stays in the assistant layer.
type ToolDecision struct {
	allow          bool
	reason         string
	installationID string
	generation     int64
}

// Allow reports whether the call is admitted.
func (d ToolDecision) Allow() bool { return d.allow }

// Reason is the denial code (empty when allowed).
func (d ToolDecision) Reason() string { return d.reason }

// InstallationID is the claimed stable storage identity.
func (d ToolDecision) InstallationID() string { return d.installationID }

// Generation is the claimed installation generation scope.
func (d ToolDecision) Generation() int64 { return d.generation }

// DenyDecision builds a verdict with the given stable reason and no installation identity.
func DenyDecision(reason string) ToolDecision { return ToolDecision{reason: reason} }

const (
	ReasonOK             = ""
	ReasonAuthority      = "authority_closed"
	ReasonInstallation   = "installation_not_matched"
	ReasonNotAssistant   = "not_assistant"
	ReasonGuest          = "guest_caller"
	ReasonSpaceUnknown   = "space_unknown"
	ReasonWrongSpace     = "wrong_space"
	ReasonNoConversation = "no_conversation"
)

// RestrictedSpaceBinding is the Manager-established binding of the pre-existing builtin Health space to the one
// claimed official installation generation. It carries only manager-private stable identity; it is never sent to a
// device and never derived from tool input. The space itself stays identity.SpaceHealth: the Manager creates no
// same-named space and copies no memory directory.
type RestrictedSpaceBinding struct {
	space           string
	storageKey      string
	storageSpace    string
	generation      int64
	providerVersion string
}

// Space is the builtin Health space name.
func (b RestrictedSpaceBinding) Space() string { return b.space }

// StorageKey is the stable claimed storage identity.
func (b RestrictedSpaceBinding) StorageKey() string { return b.storageKey }

// StorageSpace is the provider's stable space id.
func (b RestrictedSpaceBinding) StorageSpace() string { return b.storageSpace }

// Generation is the exact installation generation scope.
func (b RestrictedSpaceBinding) Generation() int64 { return b.generation }

// ProviderVersion is the claimed package version.
func (b RestrictedSpaceBinding) ProviderVersion() string { return b.providerVersion }

// Binding derives the restricted binding from a current, matched claimed provider. A nil or non-health provider, a
// missing stable storage identity or a generation mismatch fails closed. The returned binding is valid only while
// status stays current; callers must not cache it across reinstalls.
func Binding(status ProviderStatus) (RestrictedSpaceBinding, bool) {
	if status.Authority != AuthorityClaimed || !status.Matched || !status.Enabled || status.Provider == nil {
		return RestrictedSpaceBinding{}, false
	}
	p := status.Provider
	if p.Extension != ProviderID || p.StorageKey == "" || p.SpaceID == "" || p.InstallationGeneration <= 0 {
		return RestrictedSpaceBinding{}, false
	}
	return RestrictedSpaceBinding{
		space:           identity.SpaceHealth,
		storageKey:      p.StorageKey,
		storageSpace:    string(p.SpaceID),
		generation:      p.InstallationGeneration,
		providerVersion: p.Version,
	}, true
}

// AuthorizeTool is the one predicate shared by Health tool discovery and execution. It admits only the active
// claimed installation and a verified owner assistant conversation in the existing Health space. Reinstalls change
// the generation and make Matched false, so old tool references are denied; revoked or disabled installs fail Writes.
func AuthorizeTool(status ProviderStatus, ev ToolEvidence) ToolDecision {
	if status.Authority != AuthorityClaimed {
		return ToolDecision{reason: ReasonAuthority}
	}
	if !status.Writes() {
		// Writes covers Matched (provenance, stable space, generation, grants) + Enabled + Active. A stale generation,
		// revoked grant, disabled module or stopped process lands here.
		if !status.Matched || status.Provider == nil {
			return ToolDecision{reason: ReasonInstallation}
		}
		return ToolDecision{reason: ReasonAuthority}
	}
	binding, ok := Binding(status)
	if !ok {
		return ToolDecision{reason: ReasonInstallation}
	}
	if !ev.assistant {
		return ToolDecision{reason: ReasonNotAssistant, installationID: binding.storageKey, generation: binding.generation}
	}
	if ev.guest || ev.visitor {
		return ToolDecision{reason: ReasonGuest, installationID: binding.storageKey, generation: binding.generation}
	}
	if !ev.spaceKnown {
		return ToolDecision{reason: ReasonSpaceUnknown, installationID: binding.storageKey, generation: binding.generation}
	}
	if ev.space != identity.SpaceHealth {
		return ToolDecision{reason: ReasonWrongSpace, installationID: binding.storageKey, generation: binding.generation}
	}
	if ev.sessionID == "" {
		return ToolDecision{reason: ReasonNoConversation, installationID: binding.storageKey, generation: binding.generation}
	}
	return ToolDecision{allow: true, installationID: binding.storageKey, generation: binding.generation}
}

// DeviceWriteTool reports whether a tool changes device state or sends a message and therefore needs the trusted
// approval envelope rather than a plain verified caller.
func DeviceWriteTool(name string) bool {
	return name == TellReceiveTool || name == WorkoutReportTool
}

// IsPluginTool reports whether name is one of the CLAIMED Health plugin's tools.
func IsPluginTool(name string) bool {
	for _, n := range PluginToolNames() {
		if n == name {
			return true
		}
	}
	return false
}
