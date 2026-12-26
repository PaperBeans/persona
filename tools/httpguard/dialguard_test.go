package httpguard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestExtensionsNoNoCtxDial scans the real extensions/ tree and enforces the
// zero baseline. Set UPDATE_DIALGUARD_BASELINE=1 to regenerate the baseline;
// new files and raised counts are refused.
func TestExtensionsNoNoCtxDial(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	findings, checked, err := ScanDialExtensionsDir(repoRoot)
	if err != nil {
		t.Fatalf("ScanDialExtensionsDir: %v", err)
	}
	if checked == 0 {
		t.Fatal("no Go files under extensions/ were checked")
	}

	var baseline Baseline
	if os.Getenv("UPDATE_DIALGUARD_BASELINE") == "1" {
		actual := CountByFile(findings)
		baseline = Baseline{Description: dialBaselineDescription, Files: actual}
		if prev, err := LoadBaseline(DialBaselineFilename); err == nil {
			// Shrink-only update: refuse to add unlisted files or raise counts.
			for file, got := range actual {
				if got > prev.Files[file] {
					t.Fatalf("refusing to raise baseline for %s (%d -> %d)", file, prev.Files[file], got)
				}
			}
			baseline.Description = prev.Description
		}
		raw, err := json.MarshalIndent(baseline, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(DialBaselineFilename, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		baseline, err = LoadBaseline(DialBaselineFilename)
		if err != nil {
			t.Fatalf("LoadBaseline: %v", err)
		}
	}

	t.Logf("checked %d non-test Go files under extensions/: %d context-free dial call(s) across %d file(s)",
		checked, len(findings), len(CountByFile(findings)))

	// If a git base ref already carries the baseline, verify it only shrank.
	if prev, ok := loadDialBaselineAtBase(t, repoRoot); ok {
		for _, problem := range EvaluateBaselineDelta(prev.Files, baseline.Files) {
			t.Error(problem)
		}
	}

	for _, problem := range EvaluateDialBaseline(findings, baseline.Files) {
		t.Error(problem)
	}
}

func loadDialBaselineAtBase(t *testing.T, repoRoot string) (Baseline, bool) {
	t.Helper()
	baseRef := strings.TrimSpace(os.Getenv("CI_BASE_SHA"))
	if baseRef == "" {
		return Baseline{}, false
	}
	cmd := exec.Command("git", "-C", repoRoot, "show", baseRef+":tools/httpguard/"+DialBaselineFilename)
	out, err := cmd.Output()
	if err != nil {
		// Baseline did not exist at baseRef (the PR introducing the ratchet).
		return Baseline{}, false
	}
	var b Baseline
	if err := json.Unmarshal(out, &b); err != nil {
		t.Fatalf("parse base baseline at %s: %v", baseRef, err)
	}
	if b.Files == nil {
		b.Files = map[string]int{}
	}
	return b, true
}

func TestDialGuardConstants(t *testing.T) {
	if string(KindNoContextDial) != "net_dial_without_context" {
		t.Fatalf("KindNoContextDial = %q", KindNoContextDial)
	}
	if DialBaselineFilename != "noctx_dial_baseline.json" {
		t.Fatalf("DialBaselineFilename = %q", DialBaselineFilename)
	}
}

func TestPlantedNoContextDial(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantCount int
	}{
		{
			name: "net.Dial",
			src: `package p
import "net"
func f() {
	_, _ = net.Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "net.DialTimeout",
			src: `package p
import (
	"net"
	"time"
)
func f() {
	_, _ = net.DialTimeout("tcp", "example.invalid:80", time.Second)
}
`,
			wantCount: 1,
		},
		{
			name: "tls.Dial",
			src: `package p
import (
	"crypto/tls"
	"net"
)
func f() {
	_, _ = tls.Dial("tcp", "example.invalid:443", &tls.Config{})
}
`,
			wantCount: 1,
		},
		{
			name: "tls.DialWithDialer",
			src: `package p
import (
	"crypto/tls"
	"net"
)
func f() {
	dialer := &net.Dialer{}
	_, _ = tls.DialWithDialer(dialer, "tcp", "example.invalid:443", &tls.Config{})
}
`,
			wantCount: 1,
		},
		{
			name: "aliased net import",
			src: `package p
import mynet "net"
func f() {
	_, _ = mynet.Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "aliased crypto/tls import",
			src: `package p
import mytls "crypto/tls"
func f() {
	_, _ = mytls.Dial("tcp", "example.invalid:443", &mytls.Config{})
}
`,
			wantCount: 1,
		},
		{
			name: "parenthesized net.Dialer literal",
			src: `package p
import "net"
func f() {
	_, _ = (&net.Dialer{}).Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "unparenthesized net.Dialer literal",
			src: `package p
import "net"
func f() {
	_, _ = net.Dialer{}.Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "net.Dialer var declared without value",
			src: `package p
import "net"
func f() {
	var dialer net.Dialer
	_, _ = dialer.Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "net.Dialer short declaration",
			src: `package p
import "net"
func f() {
	dialer := net.Dialer{Timeout: 0}
	_, _ = dialer.Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "pointer net.Dialer reassigned",
			src: `package p
import "net"
func f() {
	var dialer *net.Dialer
	dialer = &net.Dialer{}
	_, _ = dialer.Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "aliased net.Dialer local var",
			src: `package p
import mynet "net"
func f() {
	var dialer mynet.Dialer
	_, _ = dialer.Dial("tcp", "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "tls.Dialer literal",
			src: `package p
import "crypto/tls"
func f() {
	_, _ = (&tls.Dialer{}).Dial("tcp", "example.invalid:443")
}
`,
			wantCount: 1,
		},
		{
			name: "tls.Dialer local var",
			src: `package p
import "crypto/tls"
func f() {
	dialer := &tls.Dialer{}
	_, _ = dialer.Dial("tcp", "example.invalid:443")
}
`,
			wantCount: 1,
		},
		{
			name: "non-literal network is still flagged",
			src: `package p
import "net"
func f(network string) {
	_, _ = net.Dial(network, "example.invalid:80")
}
`,
			wantCount: 1,
		},
		{
			name: "multiple calls across branches",
			src: `package p
import "net"
func f(secure bool) {
	if secure {
		_, _ = net.Dial("tcp", "example.invalid:443")
	} else {
		_, _ = net.DialTimeout("tcp", "example.invalid:80", 1000000000)
	}
}
`,
			wantCount: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := ScanDialFile("extensions/planted/bad.go", []byte(tc.src))
			if err != nil {
				t.Fatalf("ScanDialFile: %v", err)
			}
			if len(findings) != tc.wantCount {
				t.Fatalf("expected %d finding(s), got %v", tc.wantCount, findings)
			}
			for i, f := range findings {
				if f.Kind != KindNoContextDial {
					t.Errorf("finding[%d].Kind = %q, want %q", i, f.Kind, KindNoContextDial)
				}
				if !strings.Contains(f.Detail, "DialContext(ctx") {
					t.Errorf("finding[%d].Detail %q must guide to DialContext(ctx, ...)", i, f.Detail)
				}
			}
		})
	}
}

func TestPlantedContextSafeDial(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "net.Dialer.DialContext literal",
			src: `package p
import (
	"context"
	"net"
)
func f(ctx context.Context) {
	_, _ = (&net.Dialer{}).DialContext(ctx, "tcp", "example.invalid:80")
}
`,
		},
		{
			name: "net.Dialer.DialContext local var",
			src: `package p
import (
	"context"
	"net"
)
func f(ctx context.Context) {
	dialer := &net.Dialer{}
	_, _ = dialer.DialContext(ctx, "tcp", "example.invalid:80")
}
`,
		},
		{
			name: "tls.Dialer.DialContext literal",
			src: `package p
import (
	"context"
	"crypto/tls"
)
func f(ctx context.Context) {
	_, _ = (&tls.Dialer{}).DialContext(ctx, "tcp", "example.invalid:443", &tls.Config{})
}
`,
		},
		{
			name: "custom struct Dial method",
			src: `package p
import "net"
type customDialer struct{}
func (customDialer) Dial(string, string) (net.Conn, error) { return nil, nil }
func f() {
	dialer := customDialer{}
	_, _ = dialer.Dial("tcp", "example.invalid:80")
}
`,
		},
		{
			name: "same-name Dial without net/tls import",
			src: `package p
type dialer struct{}
func (dialer) Dial(string, string) {}
func f() {
	dialer := dialer{}
	dialer.Dial("tcp", "example.invalid:80")
}
`,
		},
		{
			name: "interface dialer returned by external constructor",
			src: `package p
type Conn interface{ Close() error }
type Dialer interface { Dial(string, string) (Conn, error) }
func newDialer() Dialer { return nil }
func f() {
	dialer := newDialer()
	_, _ = dialer.Dial("tcp", "example.invalid:80")
}
`,
		},
		{
			name: "field receiver Dial",
			src: `package p
type host struct{ dial func(string, string) error }
func (h host) Dial(ctx any, network, addr string) error { return nil }
func f(h host) {
	h.Dial(nil, "tcp", "example.invalid:80")
}
`,
		},
		{
			name: "local Unix socket net.DialTimeout is IPC",
			src: `package p
import (
	"net"
	"time"
)
func f() {
	_, _ = net.DialTimeout("unix", "example-node.sock", time.Second)
}
`,
		},
		{
			name: "local Unix socket net.Dial is IPC",
			src: `package p
import "net"
func f() {
	_, _ = net.Dial("unix", "example-node.sock")
}
`,
		},
		{
			name: "local Unix socket net.Dialer.Dial is IPC",
			src: `package p
import "net"
func f() {
	_, _ = (&net.Dialer{}).Dial("unixpacket", "example-node.sock")
}
`,
		},
		{
			name: "shadowed net package name parameter",
			src: `package p
import "net"
type wrap struct{}
func (wrap) Dial(string, string) {}
func f(net wrap) {
	net.Dial("tcp", "example.invalid:80")
}
`,
		},
		{
			name: "blank net import",
			src: `package p
import _ "net"
type dialer struct{}
func (dialer) Dial(string, string) {}
func f() {
	dialer := dialer{}
	dialer.Dial("tcp", "example.invalid:80")
}
`,
		},
		{
			name: "dot net import bare Dial is not attributed",
			src: `package p
import . "net"
func f() {
	_, _ = Dial("tcp", "example.invalid:80")
}
`,
		},
		{
			name: "comments and strings only",
			src: `package p
import "net"
// net.Dial("tcp", exampleAddr) is forbidden without context.
const doc = "net.Dial(\"tcp\", exampleAddr)"
var _ = net.Dialer{}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := ScanDialFile("extensions/planted/safe.go", []byte(tc.src))
			if err != nil {
				t.Fatalf("ScanDialFile: %v", err)
			}
			if len(findings) != 0 {
				t.Fatalf("expected 0 findings, got %v", findings)
			}
		})
	}
}

func TestScanDialExtensionsDirSkipsTestFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "extensions", "planted")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bad := `package planted
import "net"
func f() { _, _ = net.Dial("tcp", "example.invalid:80") }
`
	if err := os.WriteFile(filepath.Join(dir, "client.go"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client_test.go"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	vendorDir := filepath.Join(dir, "vendor")
	if err := os.MkdirAll(vendorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vendorDir, "ignored.go"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}

	findings, checked, err := ScanDialExtensionsDir(root)
	if err != nil {
		t.Fatalf("ScanDialExtensionsDir: %v", err)
	}
	if checked != 1 {
		t.Fatalf("checked = %d, want 1 (test and vendor files skipped)", checked)
	}
	if len(findings) != 1 {
		t.Fatalf("expected exactly 1 finding from the non-test file, got %v", findings)
	}
	if findings[0].File != filepath.ToSlash(filepath.Join("extensions", "planted", "client.go")) {
		t.Fatalf("unexpected file %q", findings[0].File)
	}
}

func TestDialBaselineRatchet(t *testing.T) {
	baseline := map[string]int{
		"extensions/a/client.go": 1,
		"extensions/b/site.go":   2,
	}

	exact := []Finding{
		{File: "extensions/a/client.go", Line: 10, Kind: KindNoContextDial, Detail: "net.Dial"},
		{File: "extensions/b/site.go", Line: 20, Kind: KindNoContextDial, Detail: "net.DialTimeout"},
		{File: "extensions/b/site.go", Line: 30, Kind: KindNoContextDial, Detail: "Dialer.Dial"},
	}
	if problems := EvaluateDialBaseline(exact, baseline); len(problems) != 0 {
		t.Fatalf("exact baseline match failed: %v", problems)
	}

	// An unlisted file with a violation must fail and point at DialContext.
	unlisted := append(append([]Finding(nil), exact...), Finding{
		File: "extensions/new/client.go", Line: 12, Kind: KindNoContextDial, Detail: "net.Dial",
	})
	problems := EvaluateDialBaseline(unlisted, baseline)
	if len(problems) != 1 || !strings.Contains(problems[0], "extensions/new/client.go") ||
		!strings.Contains(problems[0], "baseline allows 0") ||
		!strings.Contains(problems[0], "DialContext(ctx") {
		t.Fatalf("unlisted file regression not caught: %v", problems)
	}

	// Growth in an already-baselined file must fail.
	grown := append(append([]Finding(nil), exact...), Finding{
		File: "extensions/b/site.go", Line: 40, Kind: KindNoContextDial, Detail: "Dialer.Dial",
	})
	problems = EvaluateDialBaseline(grown, baseline)
	if len(problems) != 1 || !strings.Contains(problems[0], "extensions/b/site.go") ||
		!strings.Contains(problems[0], "found 3") {
		t.Fatalf("baseline growth not caught: %v", problems)
	}

	// A reduction with a stale baseline must fail until the baseline is tightened.
	shrunk := exact[2:] // only one of the two b findings remains
	problems = EvaluateDialBaseline(shrunk, baseline)
	if len(problems) != 2 {
		t.Fatalf("expected tighten problems for both shrunk files, got %v", problems)
	}
	var sawA, sawB bool
	for _, p := range problems {
		switch {
		case strings.Contains(p, "extensions/a/client.go") && strings.Contains(p, "1 -> 0"):
			sawA = true
		case strings.Contains(p, "extensions/b/site.go") && strings.Contains(p, "2 -> 1"):
			sawB = true
		}
		if !strings.Contains(p, DialBaselineFilename) || !strings.Contains(p, "UPDATE_DIALGUARD_BASELINE=1") {
			t.Errorf("tighten message must name the baseline file and update command: %s", p)
		}
	}
	if !sawA || !sawB {
		t.Fatalf("missing shrink guidance: a=%v b=%v in %v", sawA, sawB, problems)
	}

	// The baseline JSON itself may only shrink relative to the base revision.
	if delta := EvaluateBaselineDelta(baseline, map[string]int{
		"extensions/a/client.go": 1,
		"extensions/b/site.go":   1,
	}); len(delta) != 0 {
		t.Fatalf("shrinking baseline rejected: %v", delta)
	}
	delta := EvaluateBaselineDelta(baseline, map[string]int{
		"extensions/a/client.go":   2,
		"extensions/new/client.go": 1,
	})
	if len(delta) != 2 {
		t.Fatalf("baseline rise/new entry not caught: %v", delta)
	}
}
