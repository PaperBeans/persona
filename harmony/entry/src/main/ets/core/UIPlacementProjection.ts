import { parseUIPlacementVisibility } from '../models/UIPlacementsWire';
import type { UIPlacementBucket, UIPlacementEntry, UIPlacementID, UIPlacementLayout, UIPlacementOp, UIPlacementPatch,
  UIPlacementRecommendation, UIPlacementRegionID, UIPlacementTarget, UIPlacementVariantID, UIPlacementVisibility } from '../models/UIPlacementsWire';
import type { UIPlacementEditorStatus } from './UIPlacementReads';
import type { UIPlacementRead } from './UIPlacementsLegacyCompat';

export type UIPlacementFormFactor = 'compact' | 'regular';

export function harmonyPlacementScope(formFactor: UIPlacementFormFactor): string {
  return 'harmony:' + formFactor;
}

export interface UIPlacementRegion {
  id: UIPlacementRegionID;
  entries: readonly UIPlacementID[];
  variants: readonly UIPlacementVariantID[];
}

function layers(sheet: readonly UIPlacementBucket[], region: UIPlacementRegionID, scopes: readonly string[]): UIPlacementBucket[] {
  const result: UIPlacementBucket[] = [];
  for (const scope of scopes) {
    const layer = sheet.find((bucket: UIPlacementBucket) => bucket?.scope === scope && bucket.region_id === region);
    if (layer) result.push(layer);
  }
  return result;
}

function combine(region: UIPlacementRegion, scope: string, buckets: UIPlacementBucket[]): UIPlacementBucket {
  const byId = new Map<UIPlacementID, UIPlacementEntry>();
  const result: UIPlacementBucket = { region_id: region.id, scope, entries: [] };
  for (const bucket of buckets) {
    for (const entry of Array.isArray(bucket.entries) ? bucket.entries : []) {
      if (!entry || !region.entries.includes(entry.id)) continue;
      let accepted = byId.get(entry.id);
      if (!accepted) {
        accepted = { id: entry.id };
        byId.set(entry.id, accepted);
      }
      if (Array.isArray(entry.binding?.hosts)) accepted.binding = entry.binding;
      if (entry.visibility !== undefined) {
        const visibility = parseUIPlacementVisibility(entry.visibility);
        if (typeof visibility === 'string') accepted.visibility = visibility;
      }
    }
    if (bucket.limit !== undefined && Number.isInteger(bucket.limit) && bucket.limit >= 0) result.limit = bucket.limit;
    if (bucket.variant !== undefined && region.variants.includes(bucket.variant)) result.variant = bucket.variant;
  }

  let entries = Array.from(byId.values());
  // Apply each partial order once all layers have supplied their entries. Unnamed entries keep their positions.
  for (const bucket of buckets) {
    if (!Array.isArray(bucket.order)) continue;
    const ranked = new Set(bucket.order.filter((id: UIPlacementID) => byId.has(id)));
    const ordered = Array.from(ranked, (id: UIPlacementID) => byId.get(id)!);
    let index = 0;
    entries = entries.map((entry: UIPlacementEntry) => ranked.has(entry.id) ? ordered[index++] : entry);
  }
  result.entries = entries;
  return result;
}

export function resolveUIPlacementBuckets(region: UIPlacementRegion, formFactor: UIPlacementFormFactor,
  baseline: readonly UIPlacementBucket[], overrides: readonly UIPlacementBucket[] = []): UIPlacementBucket {
  const clientScope = harmonyPlacementScope(formFactor);
  const scopes = ['global', formFactor, clientScope];
  return combine(region, clientScope, [
    ...layers(baseline, region.id, scopes),
    ...layers(overrides, region.id, scopes),
  ]);
}

/** The recommendation supplies current availability. Presentation leaves come from the accepted layout. */
export function projectUIPlacements(layout: UIPlacementLayout, recommendation: UIPlacementRecommendation,
  region: UIPlacementRegion, formFactor: UIPlacementFormFactor): UIPlacementBucket {
  const accepted = resolveUIPlacementBuckets(region, formFactor, layout.baseline, layout.overrides);
  const active = resolveUIPlacementBuckets(region, formFactor, recommendation.baseline);
  const entries: UIPlacementEntry[] = [];
  for (const entry of accepted.entries ?? []) {
    const binding = entry.binding;
    if (!entry.visibility || !binding?.hosts.includes('harmony')) continue;
    const available = active.entries?.find((candidate: UIPlacementEntry) => candidate.id === entry.id);
    if (!available?.binding?.hosts.includes('harmony')) continue;
    entries.push({ id: entry.id, visibility: entry.visibility, binding: { group: binding.group, hosts: ['harmony'] } });
  }
  accepted.entries = entries;
  return accepted;
}

export type UIPlacementChoice = UIPlacementVisibility | 'restore';

export interface UIPlacementOption {
  id: UIPlacementID;
  label: string;
  defaultVisibility: UIPlacementVisibility;
}

export interface UIPlacementRow {
  id: UIPlacementID;
  label: string;
  visibility: UIPlacementVisibility;
  canEdit: boolean;
  canRestore: boolean;
}

function hasHarmonyBinding(entry: UIPlacementEntry | undefined): boolean {
  return entry?.binding?.hosts.includes('harmony') === true;
}

function entryIn(bucket: UIPlacementBucket | undefined, id: UIPlacementID): UIPlacementEntry | undefined {
  return Array.isArray(bucket?.entries) ? bucket.entries.find((entry: UIPlacementEntry) => entry?.id === id) : undefined;
}

function scopedOverride(read: UIPlacementRead, region: UIPlacementRegion, formFactor: UIPlacementFormFactor): UIPlacementBucket | undefined {
  return read.layout.overrides.find((bucket: UIPlacementBucket) =>
    bucket?.scope === harmonyPlacementScope(formFactor) && bucket.region_id === region.id);
}

function hasVisibilityOverride(bucket: UIPlacementBucket | undefined, id: UIPlacementID): boolean {
  const visibility = entryIn(bucket, id)?.visibility;
  return visibility !== undefined && typeof parseUIPlacementVisibility(visibility) === 'string';
}

export function harmonyPlacementRows(read: UIPlacementRead | undefined, region: UIPlacementRegion, formFactor: UIPlacementFormFactor,
  status: UIPlacementEditorStatus, options: UIPlacementOption[]): UIPlacementRow[] {
  const projected = read ? projectUIPlacements(read.layout, read.recommendation, region, formFactor) : undefined;
  const recommended = read ? resolveUIPlacementBuckets(region, formFactor, read.recommendation.baseline) : undefined;
  const override = read ? scopedOverride(read, region, formFactor) : undefined;
  const writable = !!read?.recommendation.digest && (status === 'ready' || status === 'conflict' || status === 'failed');
  return options.map((option: UIPlacementOption): UIPlacementRow => {
    const canEdit = writable && hasHarmonyBinding(entryIn(recommended, option.id));
    return {
      id: option.id, label: option.label, visibility: entryIn(projected, option.id)?.visibility ?? option.defaultVisibility,
      canEdit, canRestore: canEdit && hasVisibilityOverride(override, option.id),
    };
  });
}

export function placementVisibilityPatch(read: UIPlacementRead, region: UIPlacementRegion, formFactor: UIPlacementFormFactor,
  id: UIPlacementID, choice: UIPlacementChoice): UIPlacementPatch | undefined {
  const recommended = resolveUIPlacementBuckets(region, formFactor, read.recommendation.baseline);
  if (!read.recommendation.digest || !hasHarmonyBinding(entryIn(recommended, id))) return undefined;
  const target: UIPlacementTarget = { scope: harmonyPlacementScope(formFactor), region_id: region.id, id };
  const revision = read.layout.revision;
  const operations: UIPlacementOp[] = [];
  if (choice === 'restore') {
    if (!hasVisibilityOverride(scopedOverride(read, region, formFactor), id)) return undefined;
    operations.push({ op: 'clear_override', target, leaf: 'visibility' });
  } else {
    const accepted = resolveUIPlacementBuckets(region, formFactor, read.layout.baseline, read.layout.overrides);
    if (!hasHarmonyBinding(entryIn(accepted, id))) {
      // Choosing a position also confirms the new Harmony binding in this scope.
      operations.push({ op: 'adopt_recommendation', revision, recommendation_digest: read.recommendation.digest,
        confirmed: [{ target, leaf: 'binding' }] });
    }
    operations.push({ op: 'set_visibility', target, visibility: choice });
  }
  return { owner: read.layout.owner, revision, operations };
}
