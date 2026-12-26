package traex

import (
	"path/filepath"
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// HomeDir returns the TRAE CLI data directory for a node: under dir/traex when scoped,
// otherwise under home/.trae/cli.
func HomeDir(home, dir string, scoped bool) string {
	if scoped {
		return filepath.Join(dir, "traex")
	}
	return filepath.Join(home, ".trae", "cli")
}

// IsLauncher reports whether name is a built-in TRAE CLI binary or a managed launcher whose agent type is TRAE.
func IsLauncher(name string, isManaged func(base string) bool) bool {
	if IsProgram(name) {
		return true
	}
	base := filepath.Base(name)
	if base == "" || base == "." || base == "/" {
		return false
	}
	return isManaged != nil && isManaged(base)
}

// LatestActivity returns the newer of base and observed (normalized to UTC when observed wins).
func LatestActivity(base, observed time.Time) time.Time {
	if !observed.IsZero() && (base.IsZero() || observed.After(base)) {
		return observed.UTC()
	}
	return base
}

// OfflineSession constructs an offline live-list session row for a paginated TRAE conversation thread.
func OfflineSession(id, title, cwd, model, effort, route string, updated time.Time) proto.Session {
	return proto.Session{
		SessionID:  id,
		Agent:      agent,
		Title:      title,
		Cwd:        cwd,
		Model:      model,
		Effort:     effort,
		Status:     proto.StatusOffline,
		UpdatedAt:  updated,
		CodexRoute: route,
	}
}

// HistorySession constructs a read-only sessions.history row for a TRAE conversation thread.
func HistorySession(id, title, cwd, model, effort, route string, updated time.Time, rev int64, lastText string, archived bool) proto.Session {
	return proto.Session{
		SessionID:      id,
		Agent:          agent,
		Title:          title,
		Cwd:            cwd,
		Model:          model,
		Effort:         effort,
		Status:         proto.StatusOffline,
		UpdatedAt:      updated,
		Rev:            rev,
		LastText:       lastText,
		CodexRoute:     route,
		Archived:       archived,
		SourceKind:     "traex_history",
		SourceThreadID: id,
		Capabilities:   &proto.SessionCapabilities{Read: true},
	}
}

// SortSessionsByID sorts TRAE session rows stably by SessionID so downstream stable time sorts
// never inherit random Go map iteration order for equal timestamps.
func SortSessionsByID(rows []proto.Session) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].SessionID < rows[j].SessionID })
}
