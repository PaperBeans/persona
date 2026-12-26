package entry

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExitQuarantineParseAndExactMatching(t *testing.T) {
	raw := []byte(`{"version":1,"ids":["i-synth001","lr-synth002","ov:abc123def4","pt-synth004"]}`)
	q, reason, count := ParseExitQuarantine(raw)
	if reason != "" || count != 4 || q == nil {
		t.Fatalf("unexpected parse result: q=%v reason=%q count=%d", q, reason, count)
	}

	// Exact matches across all four sources and their outbound wire prefixes.
	for _, id := range []string{
		"i-synth001",
		"lr-synth002", "led:lr-synth002",
		"ov:abc123def4", "ov:ov:abc123def4", "ov:pattern:abc123def4",
		"ov:guardrail:abc123def4", "ov:runbook:abc123def4", "ov:cat:work:abc123def4",
		"pt-synth004", "pt:pt-synth004",
	} {
		if !q.Has(id) {
			t.Fatalf("expected quarantine hit for %q", id)
		}
	}
	for _, clean := range []string{"i-clean999", "lr-clean999", "ov:9999999999", "ov:pattern:9999999999", "pt-clean999"} {
		if q.Has(clean) {
			t.Fatalf("unexpected quarantine hit for clean ID %q", clean)
		}
	}

	// Invalid payloads fail open with a reason.
	invalid := []struct {
		name       string
		raw        []byte
		wantReason string
	}{
		{"empty", nil, "empty_file"},
		{"corrupt_json", []byte(`{"version":1,"ids":["i-1"`), "invalid_json"},
		{"trailing_bytes", []byte(`{"version":1,"ids":["i-1"]} junk`), "invalid_json"},
		{"wrong_version", []byte(`{"version":2,"ids":["i-1"]}`), "unsupported_version"},
		{"missing_version", []byte(`{"ids":["i-1"]}`), "unsupported_version"},
		{"missing_ids", []byte(`{"version":1}`), "missing_ids"},
		{"oversized", make([]byte, exitQuarantineMaxBytes+1), "file_too_large"},
	}
	for _, tc := range invalid {
		gotQ, gotReason, _ := ParseExitQuarantine(tc.raw)
		if gotQ != nil || gotReason != tc.wantReason {
			t.Fatalf("%s: got (q=%v, reason=%q), want (nil, %q)", tc.name, gotQ, gotReason, tc.wantReason)
		}
	}

	// Valid empty list returns nil without warning.
	if emptyQ, emptyReason, emptyCount := ParseExitQuarantine([]byte(`{"version":1,"ids":[]}`)); emptyQ != nil || emptyReason != "" || emptyCount != 0 {
		t.Fatalf("expected clean empty list, got q=%v reason=%q count=%d", emptyQ, emptyReason, emptyCount)
	}

	// Stable order-independent fingerprint, empty for nil, no boundary collision.
	var nilQ *ExitQuarantine
	if nilQ.Fingerprint() != "" {
		t.Fatalf("expected empty fingerprint for nil quarantine, got %q", nilQ.Fingerprint())
	}
	qa := NewExitQuarantine([]string{"i-b", "i-a", "i-a"})
	qb := NewExitQuarantine([]string{"i-a", "i-b"})
	if qa.Fingerprint() == "" || qa.Fingerprint() != qb.Fingerprint() {
		t.Fatalf("expected equal order-independent fingerprints, got %q vs %q", qa.Fingerprint(), qb.Fingerprint())
	}
	if NewExitQuarantine([]string{"i-a", "bc"}).Fingerprint() == NewExitQuarantine([]string{"i-ab", "c"}).Fingerprint() {
		t.Fatal("unexpected fingerprint collision across element boundaries")
	}
}

func TestExitQuarantineOverviewShortIDVariants(t *testing.T) {
	q := NewExitQuarantine([]string{"ov:aa11bb22cc"})
	for _, blocked := range []string{
		"ov:pattern:aa11bb22cc",
		"ov:cat:work:aa11bb22cc",
		"ov:ov:aa11bb22cc",
	} {
		if !q.Has(blocked) {
			t.Fatalf("expected ov:<hash> quarantine entry to block %q", blocked)
		}
	}
	for _, clean := range []string{
		"ov:dd33ee44ff",
		"ov:pattern:dd33ee44ff",
		"ov:cat:work:dd33ee44ff",
		"ov:ov:dd33ee44ff",
	} {
		if q.Has(clean) {
			t.Fatalf("unexpected quarantine hit for unrelated hash %q", clean)
		}
	}
}

func TestExitQuarantineLoaderLifecycleThrottleAndWarnings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ExitQuarantineFilename)
	loader := NewExitQuarantineLoader(dir)

	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var warns []string
	loader.CheckInterval = 2 * time.Second
	loader.WarnInterval = 60 * time.Second
	loader.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	loader.Warnf = func(reason string, count int) {
		mu.Lock()
		defer mu.Unlock()
		warns = append(warns, fmt.Sprintf("%s:%d", reason, count))
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	// Missing file is normal: nil and zero warnings.
	if loader.Current() != nil || len(warns) != 0 {
		t.Fatalf("missing file should be nil with 0 warnings, got warns=%v", warns)
	}

	// Place valid file: throttled within window, active after advancing clock.
	if err := os.WriteFile(path, []byte(`{"version":1,"ids":["i-alpha1"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if loader.Current() != nil {
		t.Fatal("expected throttle to defer stat within CheckInterval")
	}
	advance(3 * time.Second)
	if q := loader.Current(); !q.Has("i-alpha1") {
		t.Fatal("expected i-alpha1 quarantined after throttle window")
	}

	// Same-length swap activates on next window.
	if err := os.WriteFile(path, []byte(`{"version":1,"ids":["i-bravo2"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	advance(3 * time.Second)
	if q := loader.Current(); q.Has("i-alpha1") || !q.Has("i-bravo2") {
		t.Fatal("expected swapped list to take effect")
	}

	// Truncated file fails open with one rate-limited sanitized warning.
	if err := os.WriteFile(path, []byte(`{"version":1,"ids":["i-secret-id"`), 0o600); err != nil {
		t.Fatal(err)
	}
	advance(3 * time.Second)
	if loader.Current() != nil {
		t.Fatal("expected fail-open nil on truncated JSON")
	}
	advance(5 * time.Second)
	if loader.Current() != nil {
		t.Fatal("expected fail-open nil on repeated truncated JSON")
	}
	if len(warns) != 1 || warns[0] != "invalid_json:0" || strings.Contains(warns[0], "i-secret") {
		t.Fatalf("expected 1 rate-limited sanitized warning, got %v", warns)
	}

	// Empty file and wrong version fail open with warnings.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	advance(3 * time.Second)
	if loader.Current() != nil {
		t.Fatal("expected fail-open nil on empty file")
	}
	if err := os.WriteFile(path, []byte(`{"version":9,"ids":["i-ver9"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	advance(3 * time.Second)
	if loader.Current() != nil {
		t.Fatal("expected fail-open nil on unsupported version")
	}

	// Removing file restores nil with no new warning.
	beforeRemove := len(warns)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	advance(3 * time.Second)
	if loader.Current() != nil || len(warns) != beforeRemove {
		t.Fatalf("removing file must restore nil without warning, warns=%v", warns)
	}
}

func TestExitQuarantineLoaderConcurrentSwapRace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ExitQuarantineFilename)
	loader := NewExitQuarantineLoader(dir)
	loader.CheckInterval = 0
	loader.Warnf = func(string, int) {}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		payloads := [][]byte{
			[]byte(`{"version":1,"ids":["i-race-a","lr-race-a","ov:1111aaaa","pt-race-a"]}`),
			[]byte(`{"version":1,"ids":["i-race-b","lr-race-b","ov:2222bbbb","pt-race-b"]}`),
			[]byte(`{"version":1,"ids":["i-race-broken"`),
			nil,
		}
		for i := 0; i < 80; i++ {
			p := payloads[i%len(payloads)]
			if p == nil {
				_ = os.Remove(path)
				continue
			}
			tmp := fmt.Sprintf("%s.tmp.%d", path, i)
			if err := os.WriteFile(tmp, p, 0o600); err == nil {
				_ = os.Rename(tmp, path)
			}
		}
		close(stop)
	}()

	for r := 0; r < 6; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					q := loader.Current()
					_ = q.Has("i-race-a")
					_ = q.Has("led:lr-race-b")
					_ = q.Has("ov:pattern:1111aaaa")
					_ = q.Has("pt:pt-race-b")
				}
			}
		}()
	}
	wg.Wait()
}
