package traex

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestHomeDir(t *testing.T) {
	if got, want := HomeDir("/home/u", "/var/persona", false), filepath.Join("/home/u", ".trae", "cli"); got != want {
		t.Fatalf("unscoped HomeDir = %q, want %q", got, want)
	}
	if got, want := HomeDir("/home/u", "/var/persona", true), filepath.Join("/var/persona", "traex"); got != want {
		t.Fatalf("scoped HomeDir = %q, want %q", got, want)
	}
}

func TestIsLauncher(t *testing.T) {
	managed := func(base string) bool { return base == "custom-trae" }
	for _, yes := range []string{"traex", "/usr/local/bin/traecli", "trae-cli.js", "/opt/bin/custom-trae"} {
		if !IsLauncher(yes, managed) {
			t.Fatalf("IsLauncher(%q) = false, want true", yes)
		}
	}
	for _, no := range []string{"", ".", "/", "codex", "/usr/bin/other"} {
		if IsLauncher(no, managed) {
			t.Fatalf("IsLauncher(%q) = true, want false", no)
		}
	}
}

func TestLatestActivity(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	t1 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 20, 18, 5, 0, 0, loc) // 10:05 UTC

	if got := LatestActivity(time.Time{}, t2); !got.Equal(t2) || got.Location() != time.UTC {
		t.Fatalf("zero base = %v (%v), want UTC %v", got, got.Location(), t2.UTC())
	}
	if got := LatestActivity(t1, t2); !got.Equal(t2) || got.Location() != time.UTC {
		t.Fatalf("newer observed = %v, want %v", got, t2.UTC())
	}
	if got := LatestActivity(t2.UTC(), t1); !got.Equal(t2) {
		t.Fatalf("older observed overwrote newer base: %v", got)
	}
	if got := LatestActivity(t1, time.Time{}); !got.Equal(t1) {
		t.Fatalf("zero observed changed base: %v", got)
	}
}

func TestOfflineAndHistorySessionsAndSort(t *testing.T) {
	ts := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	sB := OfflineSession("b-id", "Title B", "/work/b", "m-b", "high", "terminal", ts)
	sA := OfflineSession("a-id", "Title A", "/work/a", "m-a", "xhigh", "terminal", ts)
	if sA.Agent != "traex" || sA.Status != proto.StatusOffline || sA.Model != "m-a" || sA.Effort != "xhigh" || sA.CodexRoute != "terminal" {
		t.Fatalf("OfflineSession = %+v", sA)
	}
	rows := []proto.Session{sB, sA}
	SortSessionsByID(rows)
	if got := []string{rows[0].SessionID, rows[1].SessionID}; !slices.Equal(got, []string{"a-id", "b-id"}) {
		t.Fatalf("SortSessionsByID = %v, want [a-id b-id]", got)
	}

	h := HistorySession("h-id", "Hist", "/work/h", "m-h", "low", "terminal", ts, 42, "final reply", true)
	if h.SessionID != "h-id" || h.Agent != "traex" || !h.Archived || h.Rev != 42 || h.LastText != "final reply" ||
		h.SourceKind != "traex_history" || h.SourceThreadID != "h-id" || h.Capabilities == nil || !h.Capabilities.Read || h.Capabilities.Send {
		t.Fatalf("HistorySession = %+v", h)
	}
}
