// @vitest-environment jsdom
// Runtime projection and DOM regressions for `core/message.footer` (#28869 Phase 3-a2).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setPairedToken } from "../../lib/api";
import { UI_PLACEMENTS_FEATURE } from "../../lib/early-contract";
import { resetMessagePinsForTests } from "../../lib/message-pins";
import { setStarredEnabled, setStarredSummary } from "../../lib/starred-summary";
import { setStarredRows } from "../../lib/starred-rows";
import { connect, reset as resetStore } from "../../lib/store";
import { usageKey } from "../../lib/turn-usage";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementOwnerRef,
} from "../../lib/ui-placements-wire";
import { ChatActionsContext, type ChatActions } from "./chat-actions";
import { LatestReplyId } from "./latest-message-time";
import { MessageActions } from "./MessageActions";
import {
  MESSAGE_FOOTER_DEFAULTS,
  MESSAGE_FOOTER_ENTRY_IDS,
  MESSAGE_FOOTER_REGION,
  resolveMessageFooterPlacements,
} from "./message-footer-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  static last: FakeSocket;
  readyState = FakeSocket.OPEN;
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  sent: string[] = [];
  constructor() { FakeSocket.last = this; }
  send(message: string) { this.sent.push(message); }
  close() { this.readyState = 3; }
  push(message: Record<string, unknown>) { this.onmessage?.({ data: JSON.stringify(message) }); }
}

const PUBLIC_OWNER: UIPlacementOwnerRef = {
  kind: "hub_public",
  hub_scope: "hub-footer-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

function footerDefaultEntries(): NonNullable<UIPlacementBucket["entries"]> {
  return MESSAGE_FOOTER_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: MESSAGE_FOOTER_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
}

function makePublicSnapshot(opts?: {
  revision?: string;
  adopted?: boolean;
  overrides?: UIPlacementBucket[];
  limit?: number;
}): PublicPlacements {
  const rev = opts?.revision ?? "rev-1";
  const recBucket: UIPlacementBucket = {
    scope: uIPlacementScope("global"),
    region_id: MESSAGE_FOOTER_REGION,
    ...(opts?.limit !== undefined ? { limit: opts.limit } : {}),
    entries: footerDefaultEntries(),
  };
  const headerOnlyBucket: UIPlacementBucket = {
    scope: uIPlacementScope("global"),
    region_id: uIPlacementRegionID("core/conversation.header"),
    entries: [{ id: uIPlacementID("core/conversation.tasks"), visibility: "pinned", binding: { hosts: ["web"] } }],
  };
  return {
    layout: {
      owner: PUBLIC_OWNER,
      revision: uIPlacementRevision(rev),
      baseline: opts?.adopted === false ? [headerOnlyBucket] : [headerOnlyBucket, recBucket],
      overrides: opts?.overrides ?? [],
    },
    recommendation: {
      digest: `digest-${rev}`,
      baseline: [headerOnlyBucket, recBucket],
    },
  };
}

let host: HTMLDivElement;
let root: Root;
let phoneMode = false;
let touchMode = false;
const mediaListeners = new Set<() => void>();

const setViewport = (opts: { phone?: boolean; touch?: boolean }) => {
  if (opts.phone !== undefined) phoneMode = opts.phone;
  if (opts.touch !== undefined) touchMode = opts.touch;
  mediaListeners.forEach((fn) => fn());
};

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await vi.dynamicImportSettled();
      await new Promise((r) => setTimeout(r, 5));
    });
  }
};

function installPlacementsFetch(getSnapshot: () => PublicPlacements) {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const path = new URL(url, "http://localhost").pathname;
    if (path === "/api/v1/navigation/placements") {
      return new Response(JSON.stringify(getSnapshot()), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    if (path === "/api/v1/launchers/catalog") {
      return new Response(JSON.stringify({ models: [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    return new Response("{}", { status: 404 });
  }));
}

async function connectHub(withPlacements = true) {
  setPairedToken("footer-test-token");
  connect();
  FakeSocket.last.onopen?.();
  FakeSocket.last.push({
    type: "hello",
    features: withPlacements ? [UI_PLACEMENTS_FEATURE] : [],
    ...(withPlacements ? { ui_placements_owner: PUBLIC_OWNER } : {}),
  });
  await flush();
}

const chat: ChatActions = {
  draftKey: "m/s",
  canCompose: true,
  speaker: "Persona",
  title: "Chat",
  fork: vi.fn(),
  forward: vi.fn(),
  shareImage: vi.fn(),
  images: () => [],
};

const SAMPLE_USAGE = usageKey({
  entries: [{ model: "claude-haiku-5-5", in: 100, out: 1200, cache_read: 0, cache_write: 0, cache_write_1h: 0 }],
});

beforeEach(async () => {
  await initI18n("en");
  phoneMode = false;
  touchMode = false;
  mediaListeners.clear();
  localStorage.clear();
  resetStore();
  resetMessagePinsForTests();
  setStarredRows(new Map());
  setStarredSummary(0, true);
  setStarredEnabled(true);
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("matchMedia", (q: string) => ({
    get matches() {
      if (q === "(hover: none)") return touchMode;
      if (q.includes("max-width: 639px")) return phoneMode;
      return q.includes("fine") && !touchMode;
    },
    media: q,
    addEventListener(_ev: string, fn: () => void) { mediaListeners.add(fn); },
    removeEventListener(_ev: string, fn: () => void) { mediaListeners.delete(fn); },
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetMessagePinsForTests();
  setStarredRows(new Map());
  setStarredSummary(undefined, false);
  setStarredEnabled(false);
  resetStore();
  localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("resolveMessageFooterPlacements (pure projection)", () => {
  it("falls back to legacy bundled defaults when snapshot is absent or unadopted", () => {
    const none = resolveMessageFooterPlacements(undefined, "regular");
    expect(none.live).toBe(false);
    expect(none.pinned).toEqual([
      "core/message.copy",
      "core/message.fork",
      "core/message.quote",
      "core/message.translate",
      "core/message.turn-usage",
    ]);

    const unadopted = resolveMessageFooterPlacements(makePublicSnapshot({ adopted: false }), "regular");
    expect(unadopted.live).toBe(false);
  });

  it("isolates Option A per-client scopes (web:regular vs web:compact) and honors order + limit", () => {
    const snapshot = makePublicSnapshot({
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: MESSAGE_FOOTER_REGION,
          limit: 2,
          order: [uIPlacementID("core/message.star"), uIPlacementID("core/message.copy"), uIPlacementID("core/message.quote")],
          entries: [
            { id: uIPlacementID("core/message.star"), visibility: "pinned" },
            { id: uIPlacementID("core/message.fork"), visibility: "hidden" },
          ],
        },
        {
          scope: uIPlacementScope("web:compact"),
          region_id: MESSAGE_FOOTER_REGION,
          entries: [
            { id: uIPlacementID("core/message.pin"), visibility: "pinned" },
            { id: uIPlacementID("core/message.copy"), visibility: "more" },
          ],
        },
      ],
    });

    const regular = resolveMessageFooterPlacements(snapshot, "regular");
    expect(regular.live).toBe(true);
    expect(regular.pinned).toEqual(["core/message.star", "core/message.copy"]);
    expect(regular.visibility["core/message.fork"]).toBe("hidden");
    expect(regular.more).toContain("core/message.quote");
    expect(regular.more).not.toContain("core/message.fork");

    const compact = resolveMessageFooterPlacements(snapshot, "compact");
    expect(compact.live).toBe(true);
    expect(compact.visibility["core/message.fork"]).toBe("pinned");
    expect(compact.visibility["core/message.pin"]).toBe("pinned");
    expect(compact.visibility["core/message.copy"]).toBe("more");
    expect(compact.visibility["core/message.star"]).toBe("more");
  });
});

describe("MessageActions + ReplyBar live `core/message.footer` integration", () => {
  const renderReply = async () => {
    await act(async () => {
      root.render(
        <ChatActionsContext.Provider value={chat}>
          <LatestReplyId.Provider value="a1#0">
            <MessageActions
              text="Architecture summary ready."
              ts="2026-11-12T09:59:00Z"
              itemId="a1#0"
              bar
              usage={SAMPLE_USAGE}
              starSource={{ mid: "m", sid: "s", item: "a1#0" }}
              pinSource={{ mid: "m", sid: "s", id: "a1#0", lineId: "seg:u1#0", role: "assistant" }}
            >
              <p>Architecture summary ready.</p>
            </MessageActions>
          </LatestReplyId.Provider>
        </ChatActionsContext.Provider>,
      );
    });
    await flush();
  };

  it("preserves legacy ReplyBar layout identically on older Hubs without ui_placements_v1", async () => {
    installPlacementsFetch(() => makePublicSnapshot());
    await connectHub(false);
    await renderReply();

    const bar = host.querySelector<HTMLElement>("[data-reply-bar]")!;
    const labels = [...bar.querySelectorAll("button")].map((b) => b.getAttribute("aria-label"));
    expect(labels).toEqual([
      t("chat-messageactions.copy_message"),
      t("chat-messageactions.fork"),
      t("chat-messageactions.translate"),
      t("chat-messagepins.pin"),
      t("chat-replybar.more_actions"),
      null, // TurnUsage readout button has data-turn-usage
    ]);
    expect(bar.querySelector("[data-turn-usage]")).not.toBeNull();
  });

  it("applies live pin, collapse-to-More, hide (including turn-usage), and reorder in ReplyBar", async () => {
    let current = makePublicSnapshot({
      revision: "rev-10",
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: MESSAGE_FOOTER_REGION,
          order: [
            uIPlacementID("core/message.star"),
            uIPlacementID("core/message.pin"),
            uIPlacementID("core/message.copy"),
          ],
          entries: [
            { id: uIPlacementID("core/message.star"), visibility: "pinned" },
            { id: uIPlacementID("core/message.pin"), visibility: "pinned" },
            { id: uIPlacementID("core/message.copy"), visibility: "more" },
            { id: uIPlacementID("core/message.fork"), visibility: "hidden" },
            { id: uIPlacementID("core/message.quote"), visibility: "hidden" },
            { id: uIPlacementID("core/message.translate"), visibility: "more" },
            { id: uIPlacementID("core/message.turn-usage"), visibility: "hidden" },
            { id: uIPlacementID("core/message.forward"), visibility: "hidden" },
          ],
        },
      ],
    });
    installPlacementsFetch(() => current);
    await connectHub(true);
    await renderReply();

    const bar = host.querySelector<HTMLElement>("[data-reply-bar]")!;
    const inlineIds = [...bar.querySelectorAll<HTMLElement>("[data-ui-placement]")].map((el) => el.dataset.uiPlacement);
    expect(inlineIds).toEqual(["core/message.star", "core/message.pin"]);
    expect(bar.querySelector("[data-turn-usage]")).toBeNull();
    expect(bar.querySelector('[data-testid="reply-translate"]')).toBeNull();

    // Open More menu: contains collapsed `copy`, `translate`, `share-image`, and excludes hidden `fork`, `quote`, `forward`.
    const moreBtn = bar.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-replybar.more_actions")}"]`)!;
    act(() => moreBtn.click());
    await flush(3);
    const menuLabels = [...document.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent?.trim());
    expect(menuLabels).toContain(t("chat-messageactions.copy"));
    expect(menuLabels).toContain(t("chat-messageactions.translate"));
    expect(menuLabels).toContain(t("chat-messageactions.share_image"));
    expect(menuLabels).not.toContain(t("chat-messageactions.fork"));
    expect(menuLabels).not.toContain(t("chat-messageactions.quote"));
    expect(menuLabels).not.toContain(t("chat-forward.forward"));

    // Switch to phone/touch (`web:compact`): web:regular overrides do not leak into web:compact.
    act(() => setViewport({ phone: true, touch: true }));
    await flush();
    const touchBar = host.querySelector<HTMLElement>("[data-reply-touch-bar]")!;
    const touchIds = [...touchBar.querySelectorAll<HTMLElement>("[data-ui-placement]")].map((el) => el.dataset.uiPlacement);
    expect(touchIds).toEqual(["core/message.copy", "core/message.fork", "core/message.quote"]);
    expect(touchBar.querySelector("[data-turn-usage]")).not.toBeNull();

    // Live invalidation updates without reload.
    current = makePublicSnapshot({
      revision: "rev-11",
      overrides: [
        {
          scope: uIPlacementScope("web:compact"),
          region_id: MESSAGE_FOOTER_REGION,
          entries: [{ id: uIPlacementID("core/message.turn-usage"), visibility: "hidden" }],
        },
      ],
    });
    FakeSocket.last.push({ type: "ui_placements_changed", owner: PUBLIC_OWNER });
    await flush();
    expect(host.querySelector("[data-reply-touch-bar] [data-turn-usage]")).toBeNull();
  });

  it("applies live placements on user bubble side bar and its More menu", async () => {
    installPlacementsFetch(() => makePublicSnapshot({
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: MESSAGE_FOOTER_REGION,
          order: [uIPlacementID("core/message.save-as-prompt"), uIPlacementID("core/message.copy")],
          entries: [
            { id: uIPlacementID("core/message.save-as-prompt"), visibility: "pinned" },
            { id: uIPlacementID("core/message.quote"), visibility: "hidden" },
            { id: uIPlacementID("core/message.forward"), visibility: "more" },
          ],
        },
      ],
    }));
    await connectHub(true);

    await act(async () => {
      root.render(
        <ChatActionsContext.Provider value={chat}>
          <MessageActions text="Review this patch carefully." isUser side messageId="u1#0">
            <p>Review this patch carefully.</p>
          </MessageActions>
        </ChatActionsContext.Provider>,
      );
    });
    await flush();

    const sideBar = host.querySelector<HTMLElement>("[data-side-bar]")!;
    const sideIds = [...sideBar.querySelectorAll<HTMLElement>("[data-ui-placement]")].map((el) => el.dataset.uiPlacement);
    expect(sideIds).toEqual(["core/message.save-as-prompt", "core/message.copy"]);
    expect(sideBar.querySelector(`button[aria-label="${t("chat-messageactions.quote")}"]`)).toBeNull();
  });
});
