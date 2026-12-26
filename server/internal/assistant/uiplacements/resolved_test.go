package uiplacements_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/uiplacements"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"pgregory.net/rapid"
)

func TestResolveDomainConstructorsAndGuards(t *testing.T) {
	for _, host := range []string{"web", "ios", "macos", "android", "harmony"} {
		domaintest.Ok(t, uiplacements.ParseHost(host))
	}
	for _, invalid := range []string{"", "desktop", "web:regular"} {
		domaintest.Fails(t, uiplacements.ParseHost(invalid))
	}

	for _, rule := range []string{"overflow", "content", "truncate", "protected_total", "none"} {
		domaintest.Ok(t, uiplacements.ParseCountRule(rule))
	}
	for _, invalid := range []string{"", "unknown", "limit"} {
		domaintest.Fails(t, uiplacements.ParseCountRule(invalid))
	}

	region := domaintest.Ok(t, uiplacements.ParseKey("core/agents.history-actions"))
	entryID := domaintest.Ok(t, uiplacements.ParseKey("core/agents.history-filter"))
	rule := domaintest.Ok(t, uiplacements.ParseCountRule("overflow"))
	loc := uiplacements.NewLocation(uiplacements.ParseScope("web:regular"), region)

	// Invalid visibility rejected for released entry.
	badVis := uiplacements.NewEntryPresentation(opt.Some(uiplacements.ParseVisibility("future")), opt.None[uiplacements.Slot](), opt.None[uiplacements.EntryVariant]())
	domaintest.Fails(t, uiplacements.NewReleasedEntry(entryID, badVis))

	goodVis := uiplacements.NewEntryPresentation(opt.Some(uiplacements.ParseVisibility("pinned")), opt.None[uiplacements.Slot](), opt.None[uiplacements.EntryVariant]())
	entry := domaintest.Ok(t, uiplacements.NewReleasedEntry(entryID, goodVis))

	// Invalid scope or zero count rule rejected for released target.
	var zeroRule uiplacements.CountRule
	domaintest.Fails(t, uiplacements.NewReleasedTarget(loc, opt.None[uiplacements.Label](), zeroRule))
	domaintest.Fails(t, uiplacements.NewReleasedTarget(
		uiplacements.NewLocation(uiplacements.ParseScope("bad scope"), region),
		opt.None[uiplacements.Label](),
		rule,
	))

	target := domaintest.Ok(t, uiplacements.NewReleasedTarget(loc, opt.None[uiplacements.Label](), rule))
	var emptyStyle uiplacements.Style

	// Duplicate entry in one released region is rejected.
	domaintest.Fails(t, uiplacements.RestoreReleasedRegion(target, emptyStyle, []uiplacements.ReleasedEntry{entry, entry}))
	releasedRegion := domaintest.Ok(t, uiplacements.RestoreReleasedRegion(target, emptyStyle, []uiplacements.ReleasedEntry{entry}))

	// Duplicate (scope, region, mount) in catalog is rejected; distinct mounts on same (scope, region) are accepted.
	domaintest.Fails(t, uiplacements.RestoreReleasedCatalog([]uiplacements.ReleasedRegion{releasedRegion, releasedRegion}))
	menuTarget := domaintest.Ok(t, uiplacements.NewReleasedTarget(loc, opt.Some(uiplacements.ParseLabel("context_menu")), rule))
	menuRegion := domaintest.Ok(t, uiplacements.RestoreReleasedRegion(menuTarget, emptyStyle, []uiplacements.ReleasedEntry{entry}))
	catalog := domaintest.Ok(t, uiplacements.RestoreReleasedCatalog([]uiplacements.ReleasedRegion{releasedRegion, menuRegion}))

	// Zero host fails Resolve; valid host succeeds.
	owner := domaintest.Ok(t, uiplacements.ParseOwner("hub_public", "hub-1", "mgr-1"))
	rev := domaintest.Ok(t, uiplacements.ParseRevision("r1"))
	digest := domaintest.Ok(t, uiplacements.ParseDigest("d1"))
	var emptySheet uiplacements.Sheet
	var emptyChoices uiplacements.Choices
	layout := uiplacements.NewLayout(owner, rev, emptySheet, emptySheet)
	rec := uiplacements.NewRecommendation(digest, emptySheet, emptyChoices)

	var zeroHost uiplacements.Host
	domaintest.Fails(t, uiplacements.Resolve(layout, rec, catalog, zeroHost))
	domaintest.Ok(t, uiplacements.Resolve(layout, rec, catalog, domaintest.Ok(t, uiplacements.ParseHost("web"))))
}

type rpResolvedOrderVisitor struct {
	buckets []struct {
		scope  uiplacements.Scope
		region uiplacements.Key
		ids    []uiplacements.Key
	}
}

func (v *rpResolvedOrderVisitor) VisitResolvedBucket(bucket uiplacements.ResolvedBucket) {
	bv := rpResolvedBucketOrderVisitor{}
	bucket.Accept(&bv)
	v.buckets = append(v.buckets, struct {
		scope  uiplacements.Scope
		region uiplacements.Key
		ids    []uiplacements.Key
	}{scope: bv.scope, region: bv.region, ids: bv.ids})
}

type rpResolvedBucketOrderVisitor struct {
	scope  uiplacements.Scope
	region uiplacements.Key
	ids    []uiplacements.Key
}

func (v *rpResolvedBucketOrderVisitor) VisitResolvedTarget(scope uiplacements.Scope, region uiplacements.Key, _ opt.Option[uiplacements.Label], _ uiplacements.CountRule) {
	v.scope, v.region = scope, region
}
func (v *rpResolvedBucketOrderVisitor) VisitResolvedStyle(opt.Option[uiplacements.Limit], opt.Option[uiplacements.Label]) {
}
func (v *rpResolvedBucketOrderVisitor) VisitResolvedIndent(opt.Option[uiplacements.HeadingUnits], opt.Option[uiplacements.RowUnits], uiplacements.IndentAnchor) {
}
func (v *rpResolvedBucketOrderVisitor) VisitResolvedEntryItem(entry uiplacements.ResolvedEntry) {
	ev := rpResolvedEntryIDVisitor{}
	entry.Accept(&ev)
	v.ids = append(v.ids, ev.id)
}

type rpResolvedEntryIDVisitor struct{ id uiplacements.Key }

func (v *rpResolvedEntryIDVisitor) VisitResolvedEntry(id uiplacements.Key, _ uiplacements.ResolvedSource) {
	v.id = id
}
func (v *rpResolvedEntryIDVisitor) VisitResolvedPresentation(opt.Option[uiplacements.Visibility], opt.Option[uiplacements.Slot], opt.Option[uiplacements.EntryVariant]) {
}

func rpDrawSubsetPerm(rt *rapid.T, pool []uiplacements.Key, label string) []uiplacements.Key {
	if len(pool) == 0 {
		return nil
	}
	perm := rapid.Permutation(pool).Draw(rt, label+"_perm")
	n := rapid.IntRange(0, len(perm)).Draw(rt, label+"_len")
	return slices.Clone(perm[:n])
}

// TestRapidResolveOrderParityWithEffective verifies that when no unbound/dormant or unknown IDs
// appear in layout layers, Resolve's entry order always equals the released order with occupied
// adopted slots filled in Project (effective) order — across multi-layer scopes, partial adoption,
// presentation-only narrower baselines, and optional explicit order fields.
func TestRapidResolveOrderParityWithEffective(t *testing.T) {
	allKeys := rpKeys(rpEntryRaws)
	webHost := domaintest.Ok(t, uiplacements.ParseHost("web"))
	webLabel := uiplacements.ParseLabel("web")
	webBinding := uiplacements.NewBinding(rpZeroLabel, []uiplacements.Label{webLabel})
	rule := domaintest.Ok(t, uiplacements.ParseCountRule("overflow"))
	rev := domaintest.Ok(t, uiplacements.ParseRevision("r1"))
	digest := domaintest.Ok(t, uiplacements.ParseDigest("d1"))
	scopes := []string{"global", "regular", "web:regular"}
	targetScope := uiplacements.ParseScope("web:regular")
	var emptyStyle uiplacements.Style
	var emptyChoices uiplacements.Choices

	recEntries := make([]uiplacements.Entry, 0, len(allKeys))
	for _, id := range allKeys {
		pres := uiplacements.NewEntryPresentation(opt.Some(rpVisibilities[0]), opt.None[uiplacements.Slot](), opt.None[uiplacements.EntryVariant]())
		recEntries = append(recEntries, uiplacements.NewEntry(id, opt.Some(webBinding), pres))
	}
	recBucket := domaintest.Ok(t, uiplacements.RestoreBucket(uiplacements.NewLocation(uiplacements.ParseScope("global"), rpRegion), recEntries, nil, emptyStyle))
	rec := uiplacements.NewRecommendation(digest, domaintest.Ok(t, uiplacements.RestoreSheet([]uiplacements.Bucket{recBucket})), emptyChoices)

	rapid.Check(t, func(rt *rapid.T) {
		releasedOrder := rapid.Permutation(allKeys).Draw(rt, "releasedOrder")
		releasedEntries := make([]uiplacements.ReleasedEntry, 0, len(releasedOrder))
		for _, id := range releasedOrder {
			vis := rapid.SampledFrom(rpVisibilities).Draw(rt, "relVis")
			pres := uiplacements.NewEntryPresentation(opt.Some(vis), opt.None[uiplacements.Slot](), opt.None[uiplacements.EntryVariant]())
			releasedEntries = append(releasedEntries, domaintest.Ok(t, uiplacements.NewReleasedEntry(id, pres)))
		}
		target := domaintest.Ok(t, uiplacements.NewReleasedTarget(uiplacements.NewLocation(targetScope, rpRegion), opt.None[uiplacements.Label](), rule))
		relRegion := domaintest.Ok(t, uiplacements.RestoreReleasedRegion(target, emptyStyle, releasedEntries))
		catalog := domaintest.Ok(t, uiplacements.RestoreReleasedCatalog([]uiplacements.ReleasedRegion{relRegion}))

		adopted := rpDrawSubsetPerm(rt, allKeys, "adopted")

		// Assign each adopted entry's binding to one baseline scope layer, then allow narrower
		// baseline layers to repeat already-bound entries for presentation overrides (with or without order).
		bindLayer := make(map[uiplacements.Key]int, len(adopted))
		for _, id := range adopted {
			bindLayer[id] = rapid.IntRange(0, len(scopes)-1).Draw(rt, "bindLayer")
		}

		var baselineBuckets []uiplacements.Bucket
		for layerIdx, scopeName := range scopes {
			var layerIDs []uiplacements.Key
			for _, id := range adopted {
				if bindLayer[id] == layerIdx {
					layerIDs = append(layerIDs, id)
				} else if bindLayer[id] < layerIdx && rapid.Bool().Draw(rt, "repeatInNarrowBase") {
					layerIDs = append(layerIDs, id)
				}
			}
			if len(layerIDs) > 1 {
				layerIDs = rapid.Permutation(layerIDs).Draw(rt, "baseEntriesOrder")
			}
			layerEntries := make([]uiplacements.Entry, 0, len(layerIDs))
			for _, id := range layerIDs {
				vis := rapid.SampledFrom(rpVisibilities).Draw(rt, "baseVis")
				pres := uiplacements.NewEntryPresentation(opt.Some(vis), opt.None[uiplacements.Slot](), opt.None[uiplacements.EntryVariant]())
				binding := opt.None[uiplacements.Binding]()
				if bindLayer[id] == layerIdx {
					binding = opt.Some(webBinding)
				}
				layerEntries = append(layerEntries, uiplacements.NewEntry(id, binding, pres))
			}
			var layerOrder []uiplacements.Key
			if rapid.Bool().Draw(rt, "baseHasOrder") {
				layerOrder = rpDrawSubsetPerm(rt, adopted, "baseOrder")
			}
			if len(layerEntries) == 0 && len(layerOrder) == 0 {
				continue
			}
			loc := uiplacements.NewLocation(uiplacements.ParseScope(scopeName), rpRegion)
			baselineBuckets = append(baselineBuckets, domaintest.Ok(t, uiplacements.RestoreBucket(loc, layerEntries, layerOrder, emptyStyle)))
		}

		var overrideBuckets []uiplacements.Bucket
		for _, scopeName := range scopes {
			var layerEntries []uiplacements.Entry
			if rapid.Bool().Draw(rt, "ovrHasEntries") {
				ovrIDs := rpDrawSubsetPerm(rt, adopted, "ovrEntries")
				for _, id := range ovrIDs {
					vis := rapid.SampledFrom(rpVisibilities).Draw(rt, "ovrVis")
					pres := uiplacements.NewEntryPresentation(opt.Some(vis), opt.None[uiplacements.Slot](), opt.None[uiplacements.EntryVariant]())
					layerEntries = append(layerEntries, uiplacements.NewEntry(id, opt.None[uiplacements.Binding](), pres))
				}
			}
			var layerOrder []uiplacements.Key
			if rapid.Bool().Draw(rt, "ovrHasOrder") {
				layerOrder = rpDrawSubsetPerm(rt, adopted, "ovrOrder")
			}
			if len(layerEntries) == 0 && len(layerOrder) == 0 {
				continue
			}
			loc := uiplacements.NewLocation(uiplacements.ParseScope(scopeName), rpRegion)
			overrideBuckets = append(overrideBuckets, domaintest.Ok(t, uiplacements.RestoreBucket(loc, layerEntries, layerOrder, emptyStyle)))
		}

		layout := uiplacements.NewLayout(
			rpOwner,
			rev,
			domaintest.Ok(t, uiplacements.RestoreSheet(baselineBuckets)),
			domaintest.Ok(t, uiplacements.RestoreSheet(overrideBuckets)),
		)

		resolvedView := domaintest.Ok(t, uiplacements.Resolve(layout, rec, catalog, webHost))
		rv := rpResolvedOrderVisitor{}
		resolvedView.Accept(&rv)
		if len(rv.buckets) != 1 {
			rt.Fatalf("expected 1 resolved bucket, got %d", len(rv.buckets))
		}
		gotResolved := rv.buckets[0].ids

		effectiveSheet := domaintest.Ok(t, uiplacements.Project(layout, rec, targetScope))
		var effectiveIDs []uiplacements.Key
		if bucket, ok := rpFindBucketIn(rpSnapshotSheet(effectiveSheet), "web:regular", rpRegion); ok {
			effectiveIDs = make([]uiplacements.Key, 0, len(bucket.entries))
			for _, e := range bucket.entries {
				effectiveIDs = append(effectiveIDs, e.id)
			}
		}

		effectiveSet := make(map[uiplacements.Key]bool, len(effectiveIDs))
		for _, id := range effectiveIDs {
			effectiveSet[id] = true
		}
		want := make([]uiplacements.Key, len(releasedOrder))
		next := 0
		for i, id := range releasedOrder {
			if effectiveSet[id] {
				want[i] = effectiveIDs[next]
				next++
			} else {
				want[i] = id
			}
		}
		if next != len(effectiveIDs) {
			rt.Fatalf("effective contained entry absent from released: effective=%v released=%v", effectiveIDs, releasedOrder)
		}
		if !slices.Equal(gotResolved, want) {
			rt.Fatalf("resolved order %v != expected %v (released=%v effective=%v)", gotResolved, want, releasedOrder, effectiveIDs)
		}
	})
}
