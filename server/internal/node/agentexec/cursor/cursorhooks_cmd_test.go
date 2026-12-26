package cursor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestRunHooksCommandStatusInstallUninstall(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".persona")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERSONA_CURSOR_HOME", "")
	path := HooksFile(home)
	if want := filepath.Join(home, ".cursor", "hooks.json"); path != want {
		t.Fatalf("HooksFile = %q, want %q", path, want)
	}
	bin := "/usr/local/bin/personad"

	// Default subcommand is status -> missing.
	var out bytes.Buffer
	if err := RunHooksCommand(path, bin, dir, home, nil, &out); err != nil {
		t.Fatalf("status missing: %v", err)
	}
	if !strings.Contains(out.String(), "cursor-hooks: missing") {
		t.Fatalf("status missing output = %q", out.String())
	}

	// Install creates hooks.json and clears opt-out.
	out.Reset()
	if err := RunHooksCommand(path, bin, dir, home, []string{"install"}, &out); err != nil {
		t.Fatalf("install: %v", err)
	}
	if !strings.Contains(out.String(), "cursor-hooks: installed in") {
		t.Fatalf("install output = %q", out.String())
	}
	if !Installed(home) {
		t.Fatal("Installed(home) = false after ~/.cursor dir created")
	}
	if HooksOptedOut(dir) {
		t.Fatal("HooksOptedOut(dir) = true after install")
	}

	out.Reset()
	if err := RunHooksCommand(path, bin, dir, home, []string{"status"}, &out); err != nil {
		t.Fatalf("status installed: %v", err)
	}
	if !strings.Contains(out.String(), "cursor-hooks: installed") {
		t.Fatalf("status installed output = %q", out.String())
	}

	// Uninstall writes opt-out marker and removes Persona entries; status reports "off".
	out.Reset()
	if err := RunHooksCommand(path, bin, dir, home, []string{"uninstall"}, &out); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if !strings.Contains(out.String(), "cursor-hooks: removed") {
		t.Fatalf("uninstall output = %q", out.String())
	}
	if !HooksOptedOut(dir) {
		t.Fatal("HooksOptedOut(dir) = false after uninstall")
	}
	out.Reset()
	if err := RunHooksCommand(path, bin, dir, home, []string{"status"}, &out); err != nil {
		t.Fatalf("status off: %v", err)
	}
	if !strings.Contains(out.String(), "cursor-hooks: off") {
		t.Fatalf("status off output = %q", out.String())
	}

	// Invalid subcommand or too many args return usage error.
	if err := RunHooksCommand(path, bin, dir, home, []string{"bogus"}, &out); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("bogus arg err = %v, want usage error", err)
	}
	if err := RunHooksCommand(path, bin, dir, home, []string{"status", "extra"}, &out); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("extra arg err = %v, want usage error", err)
	}
}

func TestSnapshotDeltaAndItemByID(t *testing.T) {
	s1 := &Snapshot{
		history: "h1",
		toSeq:   2,
		items: []proto.Item{
			{ID: "1#0", Seq: 1, Text: "first"},
			{ID: "2#0", Seq: 2, Text: "second"},
		},
	}
	s2 := &Snapshot{
		history: "h1",
		toSeq:   3,
		items: []proto.Item{
			{ID: "1#0", Seq: 1, Text: "first"},
			{ID: "2#0", Seq: 2, Text: "second"},
			{ID: "3#0", Seq: 3, Text: "third"},
		},
	}
	sReset := &Snapshot{history: "h2", toSeq: 1}

	if _, _, _, _, _, changed := SnapshotDelta(s1, s1); changed {
		t.Fatal("identical snapshot reported changed=true")
	}
	if _, _, _, _, _, changed := SnapshotDelta(s1, nil); changed {
		t.Fatal("nil now snapshot reported changed=true")
	}
	items, from, to, hist, reset, changed := SnapshotDelta(nil, s1)
	if !changed || !reset || from != 0 || to != 2 || hist != "h1" || len(items) != 0 {
		t.Fatalf("nil before delta = (%v, %d, %d, %q, reset=%v, changed=%v)", items, from, to, hist, reset, changed)
	}
	items, from, to, hist, reset, changed = SnapshotDelta(s1, sReset)
	if !changed || !reset || to != 1 || hist != "h2" {
		t.Fatalf("history change delta = (%v, %d, %d, %q, reset=%v, changed=%v)", items, from, to, hist, reset, changed)
	}
	items, from, to, hist, reset, changed = SnapshotDelta(s1, s2)
	if !changed || reset || from != 2 || to != 3 || hist != "h1" || len(items) != 1 || items[0].ID != "3#0" {
		t.Fatalf("incremental delta = (%+v, %d, %d, %q, reset=%v, changed=%v)", items, from, to, hist, reset, changed)
	}
	if it, ok := s2.ItemByID("2#0"); !ok || it.Text != "second" {
		t.Fatalf("ItemByID(2#0) = (%+v, %v)", it, ok)
	}
	if _, ok := s2.ItemByID("missing"); ok {
		t.Fatal("ItemByID(missing) = true")
	}
}

func TestCursorRoutingAndPaneTransitionHelpers(t *testing.T) {
	if !ShouldFallbackStartError(CodeACPUnavailable) || !ShouldFallbackStartError(CodeACPHandshakeFailed) {
		t.Fatal("expected unavailable and handshake_failed to allow terminal fallback")
	}
	if ShouldFallbackStartError(CodeACPAuthRequired) || ShouldFallbackStartError("other") {
		t.Fatal("auth_required and unknown errors must not fall back to terminal")
	}

	validSID := IDPrefix + "11111111-2222-4333-8444-555555555555"
	otherSID := IDPrefix + "22222222-2222-4333-8444-555555555555"
	if !IsAuthoritativeAssistantID(validSID) {
		t.Fatalf("IsAuthoritativeAssistantID(%q) = false", validSID)
	}
	for _, bad := range []string{"", "   ", AssistantPendingPrefix + "123", "cursor-w1-p1"} {
		if IsAuthoritativeAssistantID(bad) {
			t.Fatalf("IsAuthoritativeAssistantID(%q) = true, want false", bad)
		}
	}

	if upg, reb := ClassifyPaneTransition("cursor-w1-p1", "cursor-w1-p1", validSID); !upg || reb {
		t.Fatalf("fallback upgrade = (%v, %v), want (true, false)", upg, reb)
	}
	if upg, reb := ClassifyPaneTransition(validSID, validSID, otherSID); upg || !reb {
		t.Fatalf("conversation switch = (%v, %v), want (false, true)", upg, reb)
	}
	if upg, reb := ClassifyPaneTransition("", "cursor-w1-p1", validSID); upg || !reb {
		t.Fatalf("restart first link = (%v, %v), want (false, true)", upg, reb)
	}
	if upg, reb := ClassifyPaneTransition(validSID, validSID, validSID); upg || reb {
		t.Fatalf("unchanged session = (%v, %v), want (false, false)", upg, reb)
	}
	if upg, reb := ClassifyPaneTransition("cursor-w1-p1", "cursor-w1-p1", "cursor-w1-p1"); upg || reb {
		t.Fatalf("unlinked placeholder = (%v, %v), want (false, false)", upg, reb)
	}
}
