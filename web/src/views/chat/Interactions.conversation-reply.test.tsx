// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const navigateMock = vi.hoisted(() => vi.fn());
vi.mock("../../lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/router")>();
  return { ...actual, navigate: navigateMock };
});

import { PendingCards } from "./Interactions";
import { DecisionPager } from "../assistant/DecisionPager";
import { useDecisionPager } from "../assistant/decision-dock";
import { getState, reset, upsertSession, useStore } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const fallbackCard = {
  id: "work_conv_reply",
  machine_id: "box",
  session_id: "lead",
  session_title: "Persona Direction",
  folded_under: "main",
  folded_under_machine_id: "server",
  kind: "question",
  tool_name: "persona_triage",
  can_cancel: true,
  summary: "Waiting for your reply in the conversation",
  questions: [{
    header: "From “Persona Direction”",
    question: "Waiting for your reply in the conversation:\n1. Should we ship the new iOS build now?\n- Option A: Ship now\n- Option B: Wait until tomorrow",
    multi_select: false,
    options: [],
  }],
} as Interaction;

function Dock() {
  const interactions = useStore((s) => s.interactions);
  return <PendingCards interactions={interactions} answered={[]} narrow={false} keyboard={false} onDismissKeyboard={() => {}} />;
}

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  navigateMock.mockReset();
  upsertSession({
    machine_id: "box",
    session_id: "lead",
    title: "Persona Direction",
    assistant: true,
    status: "idle",
    state: "needs_you",
    capabilities: { read: true, send: true, approve: true },
  } as Session);
  Object.assign(getState(), {
    interactions: [fallbackCard],
    answered: {},
    assistant: { main: "main", machine_id: "server", conversations: [] },
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
});

describe("conversation-reply fallback card presentation", () => {
  it("shows the originating conversation header, full paragraph, and an open-conversation entry instead of a subagent label", () => {
    act(() => root.render(<Dock />));
    const text = host.textContent ?? "";
    expect(text).toContain("From “Persona Direction”");
    expect(text).toContain("Option A: Ship now");
    expect(text).toContain("Option B: Wait until tomorrow");
    expect(text).not.toContain(t("lib-elicitation.from_subagent", { agent: "Persona Direction" }));

    const openLink = [...host.querySelectorAll<HTMLAnchorElement | HTMLButtonElement>("a, button")]
      .find((el) => el.textContent?.includes(t("chat-interactions.decision_view_source")));
    expect(openLink).toBeTruthy();
    expect(openLink?.getAttribute("href")).toContain("/persona/lead");
  });

  it("offers View in Chat in DecisionPager for a cross-conversation fallback card", () => {
    const openSource = vi.fn();
    function PagerHarness() {
      const pager = useDecisionPager([{ interaction: fallbackCard }]);
      return <DecisionPager pager={pager} id="test-pager" conversation="main" openSource={openSource} />;
    }
    act(() => root.render(<PagerHarness />));
    const viewBtn = [...host.querySelectorAll<HTMLButtonElement>("button")]
      .find((el) => el.textContent?.includes(t("chat-interactions.decision_view_source")));
    expect(viewBtn).toBeTruthy();
    act(() => viewBtn!.click());
    expect(openSource).toHaveBeenCalledTimes(1);
    expect(openSource.mock.calls[0][0].interaction.id).toBe("work_conv_reply");
  });
});
