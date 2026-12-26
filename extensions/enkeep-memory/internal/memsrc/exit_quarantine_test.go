package memsrc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona-extensions/extensions/enkeep-memory/internal/entry"
	"github.com/nwverse/persona-extensions/extensions/enkeep-memory/internal/store"
)

func buildSyntheticExitQuarantineFixture() (*store.State, []Extra) {
	day := "2026-12-24"
	st := &store.State{
		Switches: map[string]entry.SwitchSetting{entry.K14People: {Value: "on"}},
		Entries: map[string]*entry.Entry{
			"i-plain-bad": {
				ID: "i-plain-bad", Facet: entry.Interaction, Grain: entry.Class,
				Text: "Always rinse cobalt widgets before assembly.", Status: entry.Stable,
				Origin: entry.Behavior, Count: 8, Sessions: 6, Kinds: []string{"S1", "S3"},
				Last: day, ActiveDays: []string{"2026-12-20", day},
				Scopes: []entry.Scope{{Kind: entry.ScopeProject, Name: "atelier-kit"}},
			},
			"i-plain-merged": {
				ID: "i-plain-merged", Facet: entry.Interaction, Grain: entry.Class,
				Text: "Always align copper gears before bolting.", Status: entry.Stable,
				Origin: entry.Behavior, Count: 7, Sessions: 5, Kinds: []string{"S1", "S3"},
				Last: day, ActiveDays: []string{"2026-12-20", day},
				Members: []string{"i-member-only-bad"},
				Scopes:  []entry.Scope{{Kind: entry.ScopeProject, Name: "atelier-kit"}},
			},
			"i-plain-keep": {
				ID: "i-plain-keep", Facet: entry.Interaction, Grain: entry.Class,
				Text: "Always dry quartz valves on cedar racks.", Status: entry.Stable,
				Origin: entry.Behavior, Count: 6, Sessions: 4, Kinds: []string{"S1", "S3"},
				Last: day, ActiveDays: []string{"2026-12-20", day},
				Scopes: []entry.Scope{{Kind: entry.ScopeProject, Name: "atelier-kit"}},
			},
			"w-handoff-bad": {
				ID: "w-handoff-bad", Facet: entry.Workflow, Grain: entry.Class,
				Text: "Inspect spindle bearings before running atelier-kit.", Status: entry.Stable,
				Origin: entry.Behavior, Count: 6, Sessions: 4, Kinds: []string{"S1", "S3"},
				TaskType: "coding_agent_handoff", TaskHint: "atelier-kit handoff",
				Steps: []string{"check spindle bearings", "record calibration torque"},
				Last:  day, ActiveDays: []string{"2026-12-20", day},
				Scopes: []entry.Scope{{Kind: entry.ScopeProject, Name: "atelier-kit"}},
			},
			"w-handoff-keep": {
				ID: "w-handoff-keep", Facet: entry.Workflow, Grain: entry.Class,
				Text: "Verify coolant flow before running atelier-kit.", Status: entry.Stable,
				Origin: entry.Behavior, Count: 5, Sessions: 3, Kinds: []string{"S1", "S3"},
				TaskType: "coding_agent_handoff", TaskHint: "atelier-kit handoff",
				Steps: []string{"verify coolant flow", "log pressure gauge"},
				Last:  day, ActiveDays: []string{"2026-12-20", day},
				Scopes: []entry.Scope{{Kind: entry.ScopeProject, Name: "atelier-kit"}},
			},
		},
	}

	extras := []Extra{
		{
			Entry: Entry{
				ID: "ov:pattern:aa11bb22cc", Facet: string(entry.Interaction),
				Text: "Overview rule: seal ceramic housings with amber lacquer.", Status: "active",
				Subjects: []string{"atelier-kit", "ceramic"},
			},
			Last: day, Score: 90, Kind: entry.KindRules, L1Kind: "contract", Hard: true,
			Body: "Overview rule: seal ceramic housings with amber lacquer.",
		},
		{
			Entry: Entry{
				ID: "ov:pattern:dd33ee44ff", Facet: string(entry.Interaction),
				Text: "Overview rule: inspect anodized flanges after cooling.", Status: "active",
				Subjects: []string{"atelier-kit", "anodized"},
			},
			Last: day, Score: 85, Kind: entry.KindRules, L1Kind: "contract", Hard: true,
			Body: "Overview rule: inspect anodized flanges after cooling.",
		},
		{
			LedgerItems: []entry.ResidentLedgerItem{
				{
					ID: "lr-bad-rule", Kind: entry.LedgerKindRule, Scope: "global", Polarity: "check",
					CompactText: "Always weigh cobalt pellets before melting.",
					Text:        "Always weigh cobalt pellets before melting.",
					Status:      entry.LedgerStatusHard, HardReason: "user_confirmed",
					ViolationCount: 4, LastEvidenceAt: day,
				},
				{
					ID: "lr-backfill-rule", Kind: entry.LedgerKindRule, Scope: "global", Polarity: "check",
					CompactText: "Always vent pressure vessels before unsealing.",
					Text:        "Always vent pressure vessels before unsealing.",
					Status:      entry.LedgerStatusHard, HardReason: "user_confirmed",
					ViolationCount: 2, LastEvidenceAt: day,
				},
			},
			Portrait: &entry.PortraitExportView{
				GeneratedAt: day + "T08:00:00Z", DataThrough: day,
				Claims: []entry.PortraitExportClaim{
					{
						ID: "pt-bad-claim", Dimension: entry.PortraitDimIdentityStage, Status: entry.PortraitStatusConfirmed,
						Text: "Builds miniature wooden bridges in an attic workshop.", UpdatedAt: day,
					},
					{
						ID: "pt-keep-claim", Dimension: entry.PortraitDimIdentityStage, Status: entry.PortraitStatusConfirmed,
						Text: "Collects vintage brass compasses for navigation study.", UpdatedAt: day,
					},
				},
			},
		},
	}
	return st, extras
}

func TestExitQuarantineStandingAllFourSourcesAndBackfill(t *testing.T) {
	st, extras := buildSyntheticExitQuarantineFixture()
	baseParams := Params{Contribution: "memory", Limit: 100, ResidentBytes: 800, AsOfDay: "2026-12-24"}

	baseStanding, err := StandingEntriesWith(st, nil, extras, baseParams)
	if err != nil {
		t.Fatalf("baseline StandingEntriesWith: %v", err)
	}
	hasTargetInBaseline := false
	for _, e := range baseStanding {
		if e.ID == "lr-bad-rule" || e.ID == "ov:pattern:aa11bb22cc" || e.ID == "i-plain-bad" || e.ID == "pt-bad-claim" {
			hasTargetInBaseline = true
			break
		}
	}
	if !hasTargetInBaseline {
		t.Fatalf("expected at least one quarantined target in baseline standing set, got %+v", baseStanding)
	}
	baseRes, _, err := HubPageWith(st, nil, extras, baseParams)
	if err != nil {
		t.Fatalf("baseline HubPageWith: %v", err)
	}
	baseJSON, _ := json.Marshal(baseRes)

	// Member ID is quarantined, while the merged entry itself is NOT quarantined.
	q := entry.NewExitQuarantine([]string{
		"i-plain-bad",
		"i-member-only-bad",
		"lr-bad-rule",
		"ov:aa11bb22cc",
		"pt-bad-claim",
	})
	qParams := baseParams
	qParams.ExitQuarantine = q

	qStanding, err := StandingEntriesWith(st, nil, extras, qParams)
	if err != nil {
		t.Fatalf("StandingEntriesWith: %v", err)
	}
	qRes, _, err := HubPageWith(st, nil, extras, qParams)
	if err != nil {
		t.Fatalf("HubPageWith: %v", err)
	}

	blocked := map[string]bool{
		"i-plain-bad":           true,
		"lr-bad-rule":           true,
		"ov:pattern:aa11bb22cc": true,
		"pt-bad-claim":          true,
	}
	for _, e := range qStanding {
		if blocked[e.ID] {
			t.Fatalf("quarantined ID %q leaked into StandingEntriesWith", e.ID)
		}
	}
	seenMerged := false
	seenStanding := false
	for _, e := range qRes.Entries {
		if blocked[e.ID] {
			t.Fatalf("quarantined ID %q leaked into HubPageWith", e.ID)
		}
		if e.ID == "i-plain-merged" {
			seenMerged = true
		}
		if e.Standing {
			seenStanding = true
		}
	}
	if !seenStanding || len(qStanding) == 0 {
		t.Fatal("expected remaining standing candidates to backfill freed room")
	}
	if !seenMerged {
		t.Fatal("merged entry whose own ID is not quarantined must still be returned when only a member ID is quarantined")
	}

	restoredRes, _, err := HubPageWith(st, nil, extras, baseParams)
	if err != nil {
		t.Fatalf("restored HubPageWith: %v", err)
	}
	restoredJSON, _ := json.Marshal(restoredRes)
	if !bytes.Equal(baseJSON, restoredJSON) {
		t.Fatalf("HubPageWith not verbatim identical after removing quarantine")
	}
}

func TestExitQuarantineStandingCacheReuseSwapAndRestore(t *testing.T) {
	ClearPagePoolCache()
	st, extras := buildSyntheticExitQuarantineFixture()
	baseParams := Params{Contribution: "memory", Limit: 100, ResidentBytes: 800, AsOfDay: "2026-12-24"}

	baseRes, _, err := HubPageWith(st, nil, extras, baseParams)
	if err != nil {
		t.Fatalf("baseline HubPageWith: %v", err)
	}
	baseJSON, _ := json.Marshal(baseRes)

	// Same quarantine list: first call builds standing, second call reuses standingCache & poolRoomView.
	qA := entry.NewExitQuarantine([]string{"lr-bad-rule"})
	paramsA := baseParams
	paramsA.ExitQuarantine = qA
	beforeFirst := standingBuilds.Load()
	resA1, _, err := HubPageWith(st, nil, extras, paramsA)
	if err != nil {
		t.Fatalf("first HubPageWith with qA: %v", err)
	}
	afterFirst := standingBuilds.Load()
	if afterFirst <= beforeFirst {
		t.Fatalf("expected first quarantined build to increment standingBuilds: before=%d after=%d", beforeFirst, afterFirst)
	}
	for _, e := range resA1.Entries {
		if e.ID == "lr-bad-rule" {
			t.Fatal("qA leaked lr-bad-rule on first call")
		}
	}

	// Second call with the same quarantine list (including via StandingEntriesWith) must NOT rebuild.
	if _, _, err := HubPageWith(st, nil, extras, paramsA); err != nil {
		t.Fatalf("second HubPageWith with qA: %v", err)
	}
	if _, err := StandingEntriesWith(st, nil, extras, paramsA); err != nil {
		t.Fatalf("StandingEntriesWith with qA: %v", err)
	}
	if got := standingBuilds.Load(); got != afterFirst {
		t.Fatalf("expected second request with same quarantine to hit cache without rebuilding: got=%d want=%d", got, afterFirst)
	}

	// Swapping to a different quarantine list takes effect immediately with a new cache key.
	qB := entry.NewExitQuarantine([]string{"ov:aa11bb22cc"})
	paramsB := baseParams
	paramsB.ExitQuarantine = qB
	resB, _, err := HubPageWith(st, nil, extras, paramsB)
	if err != nil {
		t.Fatalf("HubPageWith with qB: %v", err)
	}
	if standingBuilds.Load() <= afterFirst {
		t.Fatal("expected swapped quarantine list to miss cache and rebuild standing")
	}
	seenLRAfterSwap := false
	for _, e := range resB.Entries {
		if e.ID == "ov:pattern:aa11bb22cc" {
			t.Fatal("qB leaked ov:pattern:aa11bb22cc")
		}
		if e.ID == "lr-bad-rule" {
			seenLRAfterSwap = true
		}
	}
	if !seenLRAfterSwap {
		t.Fatal("expected lr-bad-rule to reappear after swapping away from qA")
	}

	// Removing quarantine restores verbatim identical output.
	restoredRes, _, err := HubPageWith(st, nil, extras, baseParams)
	if err != nil {
		t.Fatalf("restored HubPageWith: %v", err)
	}
	restoredJSON, _ := json.Marshal(restoredRes)
	if !bytes.Equal(baseJSON, restoredJSON) {
		t.Fatal("output after removing quarantine is not byte-identical")
	}
}

func TestExitQuarantineEntriesPoolAllFourSourcesAndBackfill(t *testing.T) {
	st, extras := buildSyntheticExitQuarantineFixture()
	day := "2026-12-24"
	q := entry.NewExitQuarantine([]string{
		"i-plain-bad",
		"i-member-only-bad",
		"w-handoff-bad",
		"lr-bad-rule",
		"ov:aa11bb22cc",
		"pt-bad-claim",
	})

	basePage, _, err := HubPageWith(st, nil, extras, Params{Contribution: "memory", Limit: 3, AsOfDay: day, ResidentBytes: 800})
	if err != nil {
		t.Fatal(err)
	}
	baseJSON, _ := json.Marshal(basePage)

	// Tight limit verifies slot backfill by later entries.
	qPage, _, err := HubPageWith(st, nil, extras, Params{Contribution: "memory", Limit: 3, AsOfDay: day, ResidentBytes: 800, ExitQuarantine: q})
	if err != nil {
		t.Fatal(err)
	}
	if len(qPage.Entries) != 3 {
		t.Fatalf("expected Limit=3 backfilled, got %d", len(qPage.Entries))
	}

	// Full pool, topic query, and coding_agent_handoff.
	fullQ, _, err := HubPageWith(st, nil, extras, Params{Contribution: "memory", Limit: 100, AsOfDay: day, ResidentBytes: 800, ExitQuarantine: q})
	if err != nil {
		t.Fatal(err)
	}
	seenMerged := false
	for _, e := range fullQ.Entries {
		switch e.ID {
		case "i-plain-bad", "w-handoff-bad", "lr-bad-rule", "ov:pattern:aa11bb22cc", "pt-bad-claim":
			t.Fatalf("quarantined ID %q leaked into memory.entries pool", e.ID)
		case "i-plain-merged":
			seenMerged = true
		}
	}
	if !seenMerged {
		t.Fatal("merged entry whose own ID is not quarantined must remain in memory.entries pool")
	}

	topicQ, _, err := HubPageWith(st, nil, extras, Params{Contribution: "memory", Limit: 20, AsOfDay: day, Query: "atelier-kit", ExitQuarantine: q})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range topicQ.Entries {
		if e.ID == "i-plain-bad" || e.ID == "w-handoff-bad" || e.ID == "ov:pattern:aa11bb22cc" {
			t.Fatalf("quarantined ID %q leaked into topic query", e.ID)
		}
	}

	handoffQ, _, err := HubPageWith(st, nil, extras, Params{Contribution: "memory", Limit: 20, AsOfDay: day, TaskType: "coding_agent_handoff", Projects: []string{"atelier-kit"}, ExitQuarantine: q})
	if err != nil {
		t.Fatal(err)
	}
	seenKeep := false
	for _, e := range handoffQ.Entries {
		if e.ID == "w-handoff-bad" {
			t.Fatal("quarantined handoff item leaked")
		}
		if e.ID == "w-handoff-keep" {
			seenKeep = true
		}
	}
	if !seenKeep {
		t.Fatal("expected w-handoff-keep in handoff result")
	}

	restoredPage, _, err := HubPageWith(st, nil, extras, Params{Contribution: "memory", Limit: 3, AsOfDay: day, ResidentBytes: 800})
	if err != nil {
		t.Fatal(err)
	}
	restoredJSON, _ := json.Marshal(restoredPage)
	if !bytes.Equal(baseJSON, restoredJSON) {
		t.Fatal("pool page not verbatim restored after removing quarantine")
	}
}

func TestExitQuarantineSelfCardSurface(t *testing.T) {
	st, extras := buildSyntheticExitQuarantineFixture()
	day := "2026-12-24"
	surface := &SelfCardSurface{
		AsOf: day,
		Entries: []Entry{
			{ID: "i-plain-bad", Text: "Always rinse cobalt widgets before assembly.", Status: "active", Standing: true, Rank: 990},
			{ID: "i-plain-keep", Text: "Always dry quartz valves on cedar racks.", Status: "active", Standing: true, Rank: 980},
		},
	}
	q := entry.NewExitQuarantine([]string{"i-plain-bad", "lr-bad-rule"})
	res, _, err := HubPageWith(st, nil, extras, Params{Contribution: "memory", Limit: 50, AsOfDay: day, SelfCardSurface: surface, ExitQuarantine: q})
	if err != nil {
		t.Fatal(err)
	}
	seenKeep := false
	for _, e := range res.Entries {
		if e.ID == "i-plain-bad" || e.ID == "lr-bad-rule" {
			t.Fatalf("quarantined ID %q leaked through SelfCardSurface", e.ID)
		}
		if e.ID == "i-plain-keep" {
			seenKeep = true
		}
	}
	if !seenKeep {
		t.Fatal("expected clean self-card entry i-plain-keep to remain")
	}
}

func TestExitQuarantineRecallAllTriggersAndDirectLookup(t *testing.T) {
	day := "2026-12-24"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	sources := []RecallSource{
		{
			ID: "wf-bad-1", Kind: RecallKindWorkflowCard, Facet: "workflow",
			TaskType: "incident_debug", TaskHint: "cobalt pump fault",
			Steps:  []string{"check cobalt pump intake", "measure impeller speed"},
			Domain: "work", ActiveDays: []string{"2026-12-10", day}, Sessions: 3, Count: 4,
			Confirmed: true, Durable: true, SpeakerUser: true, LastDay: day, UpdatedAt: day,
		},
		{
			ID: "wf-keep-2", Kind: RecallKindWorkflowCard, Facet: "workflow",
			TaskType: "incident_debug", TaskHint: "cobalt pump fault",
			Steps:  []string{"verify cobalt pump seal", "drain bypass manifold"},
			Domain: "work", ActiveDays: []string{"2026-12-10", day}, Sessions: 2, Count: 2,
			Confirmed: true, Durable: true, SpeakerUser: true, LastDay: day, UpdatedAt: day,
		},
		{
			ID: "tp-bad-1", Kind: RecallKindToolPitfall, Facet: "tools",
			ToolScope: "cli:lathe", ErrorSigs: []string{"spindle_lock_mismatch"},
			Pitfall: "spindle lock mismatch on cold start", Fix: "run lathe --preheat before cutting",
			Domain: "work", ActiveDays: []string{"2026-12-10", day}, Sessions: 4, Count: 5,
			Confirmed: true, Durable: true, SpeakerUser: true, LastDay: day, UpdatedAt: day,
		},
		{
			ID: "tp-keep-2", Kind: RecallKindToolPitfall, Facet: "tools",
			ToolScope: "cli:lathe", ErrorSigs: []string{"spindle_lock_mismatch"},
			Pitfall: "spindle lock mismatch after brake reset", Fix: "cycle lathe --release-brake once",
			Domain: "work", ActiveDays: []string{"2026-12-10", day}, Sessions: 2, Count: 2,
			Confirmed: true, Durable: true, SpeakerUser: true, LastDay: day, UpdatedAt: day,
		},
		{
			ID: "led:lr-rec-bad", Kind: RecallKindRuleScoped, Facet: "interaction",
			Text: "Always chill quartz bearings before pressing.", LineageKey: "lr-rec-bad",
			Domain: "work", ActiveDays: []string{"2026-12-10", day}, Sessions: 3, Count: 3,
			Confirmed: true, Durable: true, SpeakerUser: true, LastDay: day, UpdatedAt: day,
			Entities: []string{"quartz", "bearings"},
		},
		{
			ID: "ov:ov:778899aabb", Kind: RecallKindRuleScoped, Facet: "interaction",
			Text: "Always dry quartz bearings on mesh trays.", LineageKey: "ov:778899aabb",
			Domain: "work", ActiveDays: []string{"2026-12-10", day}, Sessions: 3, Count: 3,
			Confirmed: true, Durable: true, SpeakerUser: true, LastDay: day, UpdatedAt: day,
			Entities: []string{"quartz", "bearings"},
		},
		{
			ID: "pt:pt-rec-bad", Kind: RecallKindPersonProfile, Facet: "persona",
			Text: "Prefers mechanical quartz calipers over digital gauges.", LineageKey: "pt-rec-bad",
			Domain: "work", ActiveDays: []string{"2026-12-10", day}, Sessions: 3, Count: 3,
			Confirmed: true, Durable: true, SpeakerUser: true, LastDay: day, UpdatedAt: day,
			Entities: []string{"quartz", "calipers"},
		},
	}

	idx := BuildRecallIndex(sources, RecallIndexOptions{NowDay: day, IncludesSidecars: true})
	q := entry.NewExitQuarantine([]string{"wf-bad-1", "tp-bad-1", "lr-rec-bad", "ov:778899aabb", "pt-rec-bad"})

	// 1. turn_open blocks wf-bad-1 and backfills wf-keep-2.
	reqOpen := RecallRequest{
		Contribution: "memory", Trigger: RecallTriggerTurnOpen, Domain: "work",
		TaskType: "incident_debug", Query: "cobalt pump fault", NowDay: day,
	}
	baseOpenJSON, _ := json.Marshal(SelectRecallWithStats(reqOpen, idx, nil, nil, nil, now).Items)
	reqOpenQ := reqOpen
	reqOpenQ.ExitQuarantine = q
	qOpen := SelectRecallWithStats(reqOpenQ, idx, nil, nil, nil, now)
	seenKeep := false
	for _, it := range qOpen.Items {
		if it.ID == "wf-bad-1" {
			t.Fatal("turn_open leaked wf-bad-1")
		}
		if it.ID == "wf-keep-2" {
			seenKeep = true
		}
	}
	if !seenKeep {
		t.Fatalf("expected wf-keep-2 backfill in turn_open, got %+v", qOpen.Items)
	}

	// 2. phase_shift blocks ledger/overview/portrait.
	qShift := SelectRecallWithStats(RecallRequest{
		Contribution: "memory", Trigger: RecallTriggerPhaseShift, Domain: "work",
		Query: "quartz bearings calipers", Entities: []string{"quartz", "bearings", "calipers"},
		NowDay: day, ExitQuarantine: q,
	}, idx, nil, nil, nil, now)
	for _, it := range qShift.Items {
		if it.ID == "led:lr-rec-bad" || it.ID == "ov:ov:778899aabb" || it.ID == "pt:pt-rec-bad" {
			t.Fatalf("phase_shift leaked %q", it.ID)
		}
	}

	// 3. tool_error blocks tp-bad-1 and backfills tp-keep-2.
	qErr := SelectRecallWithStats(RecallRequest{
		Contribution: "memory", Trigger: RecallTriggerToolError, Domain: "work",
		ToolScopes: []string{"cli:lathe"}, ErrorSig: "spindle_lock_mismatch",
		NowDay: day, ExitQuarantine: q,
	}, idx, nil, nil, nil, now)
	if len(qErr.Items) != 1 || qErr.Items[0].ID != "tp-keep-2" {
		t.Fatalf("expected tool_error backfill tp-keep-2, got %+v", qErr.Items)
	}

	// 4. miss_retry + direct ItemIDs across all 4 sources.
	qDirect := SelectRecallWithStats(RecallRequest{
		Contribution: "memory", Trigger: RecallTriggerMissRetry, Domain: "work",
		ItemIDs: []string{"wf-bad-1", "led:lr-rec-bad", "ov:ov:778899aabb", "pt:pt-rec-bad", "wf-keep-2"},
		NowDay:  day, ExitQuarantine: q,
	}, idx, nil, nil, nil, now)
	if len(qDirect.Items) != 1 || qDirect.Items[0].ID != "wf-keep-2" {
		t.Fatalf("expected direct ItemIDs lookup to return only wf-keep-2, got %+v", qDirect.Items)
	}

	// 5. Removing quarantine restores verbatim identical output without rebuilding idx.
	restoredOpenJSON, _ := json.Marshal(SelectRecallWithStats(reqOpen, idx, nil, nil, nil, now).Items)
	if !bytes.Equal(baseOpenJSON, restoredOpenJSON) {
		t.Fatalf("turn_open not verbatim restored:\nwant: %s\ngot:  %s", baseOpenJSON, restoredOpenJSON)
	}
}

func TestExitQuarantineBenchmark60kState1500List(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 60k latency benchmark in -short mode")
	}
	day := "2026-12-24"
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	const totalEntries = 60000
	const quarantineCount = 1500
	entries := make(map[string]*entry.Entry, totalEntries)
	qIDs := make([]string, 0, quarantineCount)
	recallSources := make([]RecallSource, 0, 200)

	for i := 0; i < totalEntries; i++ {
		id := fmt.Sprintf("i-bench-%05d", i)
		status := entry.Candidate
		if i < 600 {
			status = entry.Stable
		}
		e := &entry.Entry{
			ID: id, Facet: entry.Interaction, Grain: entry.Class,
			Text:   fmt.Sprintf("Synthetic bench rule %d for cobalt widget calibration.", i),
			Status: status, Origin: entry.Behavior, Count: 2 + (i % 5), Sessions: 2,
			Kinds: []string{"S1", "S3"}, Last: day, ActiveDays: []string{"2026-12-20", day},
		}
		entries[id] = e
		if i < quarantineCount {
			qIDs = append(qIDs, id)
		}
		if i < 200 {
			recallSources = append(recallSources, RecallSource{
				ID: id, Kind: RecallKindRuleScoped, Facet: "interaction",
				Text: e.Text, Domain: "work", ActiveDays: e.ActiveDays,
				Sessions: 2, Count: 3, Confirmed: true, Durable: true, SpeakerUser: true,
				LastDay: day, UpdatedAt: day, Entities: []string{"cobalt", "widget"},
			})
		}
	}
	st := &store.State{Entries: entries}
	q := entry.NewExitQuarantine(qIDs)
	idx := BuildRecallIndex(recallSources, RecallIndexOptions{NowDay: day, IncludesSidecars: true})

	baseParams := Params{Contribution: "memory", Limit: 50, AsOfDay: day, ResidentBytes: 4096}
	if _, _, err := HubPageWith(st, nil, nil, baseParams); err != nil {
		t.Fatalf("warm baseline HubPageWith: %v", err)
	}
	qParams := baseParams
	qParams.ExitQuarantine = q

	tCold := time.Now()
	if _, err := StandingEntriesWith(st, nil, nil, qParams); err != nil {
		t.Fatal(err)
	}
	qStandCold := time.Since(tCold)

	const iters = 20
	t0 := time.Now()
	for i := 0; i < iters; i++ {
		if _, err := StandingEntriesWith(st, nil, nil, baseParams); err != nil {
			t.Fatal(err)
		}
	}
	baseStandAvg := time.Since(t0) / iters

	t1 := time.Now()
	for i := 0; i < iters; i++ {
		if _, err := StandingEntriesWith(st, nil, nil, qParams); err != nil {
			t.Fatal(err)
		}
	}
	qStandAvg := time.Since(t1) / iters

	reqBase := RecallRequest{
		Contribution: "memory", Trigger: RecallTriggerTurnOpen, Domain: "work",
		Query: "cobalt widget calibration", Entities: []string{"cobalt", "widget"}, NowDay: day,
	}
	reqQ := reqBase
	reqQ.ExitQuarantine = q

	const recallIters = 100
	tR0 := time.Now()
	for i := 0; i < recallIters; i++ {
		_ = SelectRecallWithStats(reqBase, idx, nil, nil, nil, now)
	}
	baseRecallAvg := time.Since(tR0) / recallIters

	tR1 := time.Now()
	for i := 0; i < recallIters; i++ {
		_ = SelectRecallWithStats(reqQ, idx, nil, nil, nil, now)
	}
	qRecallAvg := time.Since(tR1) / recallIters

	t.Logf("BENCH_60K_1500 standing_base=%s standing_q_cold=%s standing_q_warm=%s standing_delta=%s | recall_base=%s recall_q=%s recall_delta=%s",
		baseStandAvg, qStandCold, qStandAvg, qStandAvg-baseStandAvg, baseRecallAvg, qRecallAvg, qRecallAvg-baseRecallAvg)
}
