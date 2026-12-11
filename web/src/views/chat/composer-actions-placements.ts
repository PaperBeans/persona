// Pure projection for `core/composer.actions` (#28869 Phase 3-a2).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Strictly decoupled from assistant-private `core/composer.saved-prompts` and never gates host-protected
// input, paste, send, or stop paths.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const COMPOSER_ACTIONS_REGION = uIPlacementRegionID("core/composer.actions" satisfies WebUIPlacementRegionID);

export const COMPOSER_ACTIONS_ENTRY_IDS = [
  "core/composer.open-attachments",
  "core/composer.model",
  "module/voice/dictation",
  "core/composer.context-meter",
  "core/composer.attach-local",
  "core/composer.attach-plan",
  "core/composer.reference-file",
  "core/composer.reference-session",
  "core/composer.reference-skill",
] as const satisfies readonly WebUIPlacementEntryID[];

export type ComposerActionEntryID = (typeof COMPOSER_ACTIONS_ENTRY_IDS)[number];

export type ComposerPlusMenuEntryID =
  | "core/composer.attach-local"
  | "core/composer.attach-plan"
  | "core/composer.reference-file"
  | "core/composer.reference-session"
  | "core/composer.reference-skill";

export type ComposerToolbarEntryID = Exclude<ComposerActionEntryID, "core/composer.open-attachments" | "core/composer.context-meter">;

export type ComposerOverflowToolbarEntryID =
  | "core/composer.model"
  | "module/voice/dictation"
  | "core/composer.context-meter";

export interface ContextMeterOverflowHandle {
  label: string;
  tip: string;
  open: () => void;
}

const contextMeterOverflowRegistry = new Map<string, ContextMeterOverflowHandle>();
const contextMeterOverflowListeners = new Set<() => void>();

function notifyContextMeterOverflow() {
  for (const listener of contextMeterOverflowListeners) listener();
}

/** Register a `ContextMeter` moved into the `more` bucket so `+` overflow can open its insights popover. */
export function registerContextMeterOverflow(key: string, handle: ContextMeterOverflowHandle): () => void {
  contextMeterOverflowRegistry.set(key, handle);
  notifyContextMeterOverflow();
  return () => {
    if (contextMeterOverflowRegistry.get(key) === handle) {
      contextMeterOverflowRegistry.delete(key);
      notifyContextMeterOverflow();
    }
  };
}

export function subscribeContextMeterOverflow(listener: () => void): () => void {
  contextMeterOverflowListeners.add(listener);
  return () => {
    contextMeterOverflowListeners.delete(listener);
  };
}

export function getContextMeterOverflow(key: string): ContextMeterOverflowHandle | null {
  return contextMeterOverflowRegistry.get(key) ?? null;
}

export const COMPOSER_ACTIONS_DEFAULTS: Readonly<Record<ComposerActionEntryID, UIPlacementVisibility>> = {
  "core/composer.open-attachments": "pinned",
  "core/composer.model": "pinned",
  "module/voice/dictation": "pinned",
  "core/composer.context-meter": "pinned",
  "core/composer.attach-local": "more",
  "core/composer.attach-plan": "more",
  "core/composer.reference-file": "more",
  "core/composer.reference-session": "more",
  "core/composer.reference-skill": "more",
};

export const composerActionsPlacementBinding = {
  region: "core/composer.actions" satisfies WebUIPlacementRegionID,
  entries: COMPOSER_ACTIONS_DEFAULTS,
} as const;

export interface ResolvedComposerActionsPlacements {
  /** True when `core/composer.actions` has live adopted Web placements. */
  live: boolean;
  visibility: Readonly<Record<ComposerActionEntryID, UIPlacementVisibility>>;
  order: readonly ComposerActionEntryID[];
  /** True when the `+` attachments/menu trigger renders on the composer bar. */
  showOpenAttachments: boolean;
  /** True when ContextMeter under the composer should render. */
  showContextMeter: boolean;
  /** Right-cluster toolbar entries (`model`, `dictation`, and any promoted `+`-menu shortcuts) in projected order. */
  toolbarOrder: readonly ComposerToolbarEntryID[];
  /** Toolbar-default entries (`model`, `dictation`, `context-meter`) placed in `more`, rendered in the `+` overflow. */
  overflowToolbarOrder: readonly ComposerOverflowToolbarEntryID[];
  /** Promoted `+`-menu actions (`pinned`) rendered directly on the composer toolbar. */
  pinnedMenuActions: readonly ComposerPlusMenuEntryID[];
  /** Order of `+`-menu actions & resource groups inside `ComposerPanel` (`from="plus"`). */
  plusMenuOrder: readonly ComposerPlusMenuEntryID[];
}

const KNOWN_IDS = new Set<string>(COMPOSER_ACTIONS_ENTRY_IDS);
const PLUS_MENU_IDS = new Set<ComposerActionEntryID>([
  "core/composer.attach-local",
  "core/composer.attach-plan",
  "core/composer.reference-file",
  "core/composer.reference-session",
  "core/composer.reference-skill",
]);

function buildResolved(
  live: boolean,
  order: readonly ComposerActionEntryID[],
  visibility: Readonly<Record<ComposerActionEntryID, UIPlacementVisibility>>,
): ResolvedComposerActionsPlacements {
  const toolbarOrder: ComposerToolbarEntryID[] = [];
  const overflowToolbarOrder: ComposerOverflowToolbarEntryID[] = [];
  const pinnedMenuActions: ComposerPlusMenuEntryID[] = [];
  const plusMenuOrder: ComposerPlusMenuEntryID[] = [];
  let hasMoreMenuEntry = false;

  for (const id of order) {
    const vis = visibility[id];
    if (PLUS_MENU_IDS.has(id)) {
      plusMenuOrder.push(id as ComposerPlusMenuEntryID);
      if (vis === "pinned") {
        pinnedMenuActions.push(id as ComposerPlusMenuEntryID);
        toolbarOrder.push(id as ComposerToolbarEntryID);
      } else if (vis === "more") {
        hasMoreMenuEntry = true;
      }
      continue;
    }
    if (id === "core/composer.model" || id === "module/voice/dictation") {
      if (vis === "pinned") toolbarOrder.push(id);
      else if (vis === "more") overflowToolbarOrder.push(id);
      continue;
    }
    if (id === "core/composer.context-meter" && vis === "more") {
      overflowToolbarOrder.push(id);
    }
  }

  const openVisibility = visibility["core/composer.open-attachments"];
  const hasAnyMore = hasMoreMenuEntry || overflowToolbarOrder.length > 0;
  // Keep `+` reachable as the overflow host when `open-attachments` is `more` (not `hidden`) and
  // any `+`/overflow item is reachable, or when a toolbar control has been moved into `more`.
  const showOpenAttachments =
    openVisibility === "pinned" ||
    (openVisibility === "more" && hasAnyMore) ||
    overflowToolbarOrder.length > 0;

  return {
    live,
    visibility,
    order,
    showOpenAttachments,
    showContextMeter: visibility["core/composer.context-meter"] === "pinned",
    toolbarOrder,
    overflowToolbarOrder,
    pinnedMenuActions,
    plusMenuOrder,
  };
}

const BUNDLED_FALLBACK = buildResolved(false, COMPOSER_ACTIONS_ENTRY_IDS, COMPOSER_ACTIONS_DEFAULTS);

/** Resolve `core/composer.actions` for the active Web form factor (`web:regular` / `web:compact`). */
export function resolveComposerActionsPlacements(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ResolvedComposerActionsPlacements {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === COMPOSER_ACTIONS_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<ComposerActionEntryID, UIPlacementVisibility>();
  const liveOrder: ComposerActionEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as ComposerActionEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: ComposerActionEntryID[] = [];
  const emitted = new Set<ComposerActionEntryID>();
  let cursor = 0;
  for (const id of COMPOSER_ACTIONS_ENTRY_IDS) {
    if (liveById.has(id)) {
      while (cursor < liveOrder.length) {
        const nextId = liveOrder[cursor++]!;
        if (emitted.has(nextId)) continue;
        order.push(nextId);
        emitted.add(nextId);
        break;
      }
    } else if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }
  for (const id of COMPOSER_ACTIONS_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility = { ...COMPOSER_ACTIONS_DEFAULTS };
  for (const [id, vis] of liveById) visibility[id] = vis;

  const limit = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  if (limit !== undefined) {
    let kept = 0;
    for (const id of order) {
      if (visibility[id] !== "pinned") continue;
      if (kept < limit) kept++;
      else visibility[id] = "more";
    }
  }

  return buildResolved(true, order, visibility);
}
