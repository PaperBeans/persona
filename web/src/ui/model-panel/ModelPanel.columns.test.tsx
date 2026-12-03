// @vitest-environment jsdom
// The model panel's three columns on a wide screen (#12315): launchers on the left with their names, the chosen one's
// models in the middle, the thinking levels of the model picked (else the one that runs) on the right, a launcher that
// can't take a pick said once, a footer with the speed only where that model has one, and a pick that keeps it open.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { LauncherModels } from "../../lib/launcher-models";
import type { PanelModel, PanelProvider, PanelState } from "../../lib/model-panel";
import type { Session } from "../../lib/types";
import { t } from "../../i18n";
import { LauncherRow } from "./LauncherRow";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  // a wide screen with a precise pointer
  g.matchMedia = (q: string) => ({
    matches: q === "(any-pointer: fine)" || q === "(min-width: 768px)",
    media: q,
    addEventListener() {},
    removeEventListener() {},
  });
  Element.prototype.scrollIntoView ??= () => {};
});

const { ModelPanel } = await import("./ModelPanel");
const { modelGroupRulesKey, panelStoreKey } = await import("./store");
const { sessionPanel } = await import("../../lib/session-panel");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const flush = () =>
  act(async () => {
    for (let i = 0; i < 6; i++) await Promise.resolve();
  });

const LEVELS = ["low", "medium", "high", "xhigh"];
const level = (base: string, name: string, effort: string): PanelModel => ({ id: `${base}-${effort}`, name: `${name} (${effort})`, efforts: LEVELS, defaultEffort: effort });
const agy: PanelProvider = { id: "agy", name: "agy", engine: "agy", models: ["high", "xhigh", "medium", "low"].map((e) => level("gemini-4-neon", "Gemini 4 Neon", e)) };
const claude: PanelProvider = {
  id: "claude",
  name: "claude",
  engine: "claude",
  models: [
    { id: "opus", name: "Opus 5.5", efforts: ["low", "medium", "high"], defaultEffort: "high" },
    { id: "haiku", name: "Haiku 5.5", efforts: [] },
  ],
  unavailable: "Switching from Antigravity CLI to Claude Code needs a new conversation",
};
const codex: PanelProvider = { id: "codex", name: "codex", engine: "codex", models: [{ id: "gpt-5.5", name: "GPT 5.5", efforts: ["low", "medium", "high"], defaultEffort: "medium", speeds: [{ id: "standard" }, { id: "fast" }, { id: "ultrafast" }] }] };
const state: PanelState = { current: { provider: "agy", model: "gemini-4-neon-xhigh" }, recommended: ["agy"] };

let host: HTMLDivElement;
let root: Root;
let anchor: HTMLButtonElement;

beforeEach(() => {
  localStorage.clear();
  anchor = document.createElement("button");
  document.body.append(anchor);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  anchor.remove();
});

async function open(o: { state?: PanelState; onPick?: (c: unknown) => Promise<boolean>; onApplyCurrent?: (p: { effort?: string; speed?: string }) => Promise<boolean> } = {}) {
  const onPick = vi.fn(o.onPick ?? (async () => true));
  const onApplyCurrent = o.onApplyCurrent && vi.fn(o.onApplyCurrent);
  const onClose = vi.fn();
  act(() =>
    root.render(<ModelPanel anchor={anchor} onClose={onClose} providers={[agy, claude, codex]} state={o.state ?? state} scope="assistant" onPick={onPick} onApplyCurrent={onApplyCurrent} />),
  );
  await flush();
  return { onPick, onApplyCurrent, onClose };
}

const stored = (kind: "recent" | "overrides") => JSON.parse(localStorage.getItem(panelStoreKey("assistant", kind)) ?? "null");

// four-dimension picker: the launchers of these fixtures are each a runtime's native sign-in, so the engine column's
// option of that runtime stands for the launcher
const sides = () => [...document.body.querySelectorAll<HTMLButtonElement>('[data-panel-axis="runtime"] [data-panel-axis-option]')];
const side = (id: string) => document.body.querySelector<HTMLButtonElement>(`[data-panel-axis="runtime"] [data-panel-axis-option="${id}"]`)!;
const label = (b: Element) => b.querySelector(".truncate")?.textContent;
const rows = () => [...document.body.querySelectorAll<HTMLElement>("[data-panel-row]")];
const levels = () => [...document.body.querySelectorAll<HTMLButtonElement>("[data-panel-level]")];
const pressed = () => levels().find((b) => b.getAttribute("aria-pressed") === "true")?.dataset.panelLevel;
const hover = (el: Element) => act(() => el.dispatchEvent(new PointerEvent("pointermove", { bubbles: true })));

describe("the model panel's columns", () => {
  it("lists engines and channels as their own columns and opens on the route that runs, its models in the middle", async () => {
    await open();
    expect(sides().map(label)).toEqual(["Antigravity", "Claude Code", "Codex"]);
    expect(side("agy").getAttribute("aria-pressed")).toBe("true");
    const channels = [...document.body.querySelectorAll<HTMLButtonElement>('[data-panel-axis="channel"] [data-panel-axis-option]')];
    expect(channels.map(label)).toEqual(["原生登录"]);
    expect(rows().map((r) => r.dataset.panelRow)).toEqual(["model:agy\ngemini-4-neon"]);
    // no launcher summary rows; an engine that can't take a pick is greyed with its reason on its own line
    expect(document.body.querySelector("[data-panel-launcher]")).toBeNull();
    expect(side("claude").getAttribute("aria-description")).toContain("needs a new conversation");
    expect(side("claude").querySelector("[data-panel-axis-reason]")?.textContent).toContain("needs a new conversation");
  });

  it("says what the model picked costs under its levels, in figures, and an unknown price as unknown", async () => {
    const priced: PanelProvider = {
      id: "codex",
      name: "codex",
      engine: "codex",
      models: [
        { id: "gpt-5.5", name: "GPT 5.5", efforts: ["low", "high"], price: { input: 2, output: 10, cache_read: 0.2 } },
        { id: "mystery", name: "Mystery", efforts: [] },
      ],
    };
    act(() =>
      root.render(<ModelPanel anchor={anchor} onClose={vi.fn()} providers={[priced]} state={{ current: { provider: "codex", model: "gpt-5.5" }, recommended: ["codex"] }} scope="agent" onPick={vi.fn(async () => true)} />),
    );
    await flush();
    const column = document.body.querySelector("[data-panel-levels]")!;
    expect(rows()[0].querySelector("[data-row-price] [aria-hidden]")?.textContent).toBe("$2 / $10");
    expect(rows()[1].querySelector("[data-row-price]")).toBeNull();
    const details = column.querySelector("[data-model-price]")!;
    expect([...details.querySelectorAll("dt")].map((d) => d.textContent)).toEqual(["输入", "输出", "缓存读取"]);
    expect([...details.querySelectorAll("dd")].map((d) => d.textContent)).toEqual(["$2", "$10", "$0.2"]);
    // the price is no thinking level: it follows the levels' group rather than sit in it
    const group = column.querySelector('[role="group"]')!;
    expect(group.getAttribute("aria-label")).toBe(t("ui-modelpanel.effort"));
    expect(group.querySelectorAll("[data-panel-level]")).toHaveLength(2);
    expect(details.closest('[role="group"]')).toBeNull();
    expect(group.nextElementSibling).toBe(details);
    act(() => rows()[1].click());
    await flush();
    expect(column.querySelector("[data-model-price]")).toBeNull();
    expect(column.querySelector("[data-price-unknown]")?.textContent).toBe("价格未知");
  });

  it("draws no price in a Persona chat's columns", async () => {
    await open();
    act(() => side("codex").click());
    expect(document.body.querySelector("[data-panel-levels] [data-model-price], [data-panel-levels] [data-price-unknown]")).toBeNull();
  });

  it("shows the running model's levels and picks another level's own model", async () => {
    const { onPick } = await open({ onApplyCurrent: async () => true });
    expect(levels().map((b) => b.textContent)).toEqual(["Low", "Medium", "High", "XHigh"]);
    expect(pressed()).toBe("xhigh");
    act(() => levels().find((b) => b.dataset.panelLevel === "low")!.click());
    await flush();
    expect(onPick).toHaveBeenCalledWith({ provider: "agy", model: "gemini-4-neon-low" });
  });

  it("says why a launcher can't take a pick once, above its models, when it is chosen", async () => {
    await open();
    act(() => side("claude").click());
    expect(document.body.querySelectorAll("[data-panel-side-note]")).toHaveLength(1);
    expect(document.body.querySelector("[data-panel-side-note]")!.textContent).toContain("needs a new conversation");
    expect(rows().every((r) => r.getAttribute("aria-disabled") === "true")).toBe(true);
    expect(levels().every((b) => b.disabled)).toBe(true);
  });

  it("a model picked stays open: its levels, its default marked, its speed in the footer, and a level picks it again", async () => {
    const { onPick, onClose } = await open();
    act(() => side("codex").click());
    act(() => rows()[0].click());
    await flush();
    expect(onPick).toHaveBeenLastCalledWith({ provider: "codex", model: "gpt-5.5" });
    expect(onClose).not.toHaveBeenCalled();
    expect(levels().map((b) => b.dataset.panelLevel)).toEqual(["low", "medium", "high"]);
    expect(levels().find((b) => b.dataset.panelLevel === "medium")!.textContent).toContain("推荐");
    // Codex's speed is in the footer while its model is the one picked, wherever the pointer goes
    expect(document.body.querySelector('[data-panel-speed="fast"]')).not.toBeNull();
    hover(document.body.querySelector('[data-panel-axis="runtime"]')!);
    expect(document.body.querySelector('[data-panel-speed="fast"]')).not.toBeNull();
    act(() => levels().find((b) => b.dataset.panelLevel === "high")!.click());
    await flush();
    expect(onPick).toHaveBeenLastCalledWith({ provider: "codex", model: "gpt-5.5", effort: "high" });
    expect(onClose).not.toHaveBeenCalled();
  });

  it("rows say no effort of their own; the model that runs has a check", async () => {
    await open();
    expect(document.body.querySelector("[data-row-setup]")).toBeNull();
    expect(rows()[0].querySelector("svg")).not.toBeNull();
  });

  it("has no speed switch for a model without one", async () => {
    await open();
    expect(document.body.querySelector("[data-panel-speed]")).toBeNull();
  });

  it("persists a folded running model's chosen level and lets clicking the running level cancel a pending switch", async () => {
    const { onPick } = await open({
      state: { ...state, pending: { provider: "agy", model: "gemini-4-neon-low" } },
      onApplyCurrent: async () => true,
    });
    // clicking the running level while a switch is pending sends the running model ID to drop the switch
    act(() => levels().find((b) => b.dataset.panelLevel === "xhigh")!.click());
    await flush();
    expect(onPick).toHaveBeenCalledWith({ provider: "agy", model: "gemini-4-neon-xhigh" });
    expect(stored("overrides")).toEqual({ "agy\ngemini-4-neon": { effort: "xhigh" } });
  });

  it("does not store an override or Recent entry when picking a non-current level fails", async () => {
    await open({ onPick: async () => false });
    act(() => side("codex").click());
    act(() => rows()[0].click());
    await flush();
    act(() => levels().find((b) => b.dataset.panelLevel === "high")!.click());
    await flush();
    act(() => root.unmount());
    expect(stored("overrides")).toBeNull();
    expect(stored("recent")).toBeNull();
  });

  it("records Recent for live effort and Fast edits on the running model only when onApplyCurrent succeeds", async () => {
    const codexState: PanelState = { current: { provider: "codex", model: "gpt-5.5", effort: "medium" }, recommended: ["codex"] };
    // rejected live effort edit writes neither Recent nor overrides
    await open({ state: codexState, onApplyCurrent: async () => false });
    act(() => levels().find((b) => b.dataset.panelLevel === "high")!.click());
    await flush();
    act(() => root.unmount());
    expect(stored("overrides")).toBeNull();
    expect(stored("recent")).toBeNull();

    // successful Fast-only live edit records Recent on close
    root = createRoot(host);
    const { onApplyCurrent } = await open({ state: codexState, onApplyCurrent: async () => true });
    act(() => document.body.querySelector<HTMLButtonElement>('[data-panel-speed="fast"]')!.click());
    await flush();
    expect(onApplyCurrent).toHaveBeenCalledWith({ speed: "fast" });
    act(() => root.unmount());
    expect(stored("recent")).toEqual([{ provider: "codex", model: "gpt-5.5", effort: "medium", speed: "fast" }]);
  });

  it("shows all advertised speeds and keeps the acknowledged selection on refusal", async () => {
    const state: PanelState = { current: { provider: "codex", model: "gpt-5.5", effort: "medium", speed: "ultrafast" }, recommended: ["codex"] };
    let finish!: (accepted: boolean) => void;
    const { onApplyCurrent } = await open({ state, onApplyCurrent: () => new Promise((resolve) => { finish = resolve; }) });
    const choices = [...document.querySelectorAll<HTMLButtonElement>("[data-panel-speed]")];
    expect(choices.map((choice) => choice.dataset.panelSpeed)).toEqual(["standard", "fast", "ultrafast"]);
    expect(choices.map((choice) => choice.getAttribute("aria-pressed"))).toEqual(["false", "false", "true"]);
    expect(choices.map((choice) => choice.querySelectorAll("svg.fill-current path").length)).toEqual([0, 1, 2]);
    const rowSpeed = document.querySelector("[data-row-speed]");
    expect(rowSpeed?.getAttribute("aria-label")).toBe(t("ui-modelpanel.speed_ultrafast"));
    expect(rowSpeed?.querySelector("svg")?.innerHTML).toBe(choices[2].querySelector("svg")?.innerHTML);
    act(() => choices[0].click());
    expect(onApplyCurrent).toHaveBeenCalledWith({ speed: "standard" });
    expect(choices.every((choice) => choice.getAttribute("aria-disabled") === "true")).toBe(true);
    act(() => choices[1].click());
    expect(onApplyCurrent).toHaveBeenCalledTimes(1);
    expect(choices[2].getAttribute("aria-pressed")).toBe("true");
    await act(async () => finish(false));
    expect(choices[2].getAttribute("aria-pressed")).toBe("true");
    expect(choices.every((choice) => !choice.hasAttribute("aria-disabled"))).toBe(true);
    expect(stored("overrides")).toBeNull();
  });

  it("omits redundant provider subtitles on duplicate model names and draws TRAE mark for traex in three-column mode", async () => {
    const traex: PanelProvider = { id: "traex", name: "TRAE CLI", engine: "traex", models: [{ id: "gpt-5.5", name: "GPT-5.5", efforts: [] }] };
    const sharedClaude: PanelProvider = {
      id: "claude",
      name: "Claude Code",
      engine: "claude",
      models: [{ id: "gpt-5.5", name: "GPT-5.5", efforts: ["low", "high"], defaultEffort: "high" }],
    };
    const sharedCodex: PanelProvider = {
      id: "codex",
      name: "Codex",
      engine: "codex",
      models: [{ id: "gpt-5.5", name: "GPT-5.5", efforts: ["low", "high"], defaultEffort: "high" }],
    };
    const onPick = vi.fn(async () => true);
    const onClose = vi.fn();
    act(() =>
      root.render(
        <ModelPanel
          anchor={anchor}
          onClose={onClose}
          providers={[sharedClaude, sharedCodex, traex]}
          state={{ current: { provider: "claude", model: "gpt-5.5" }, recommended: ["claude"] }}
          scope="agent"
          onPick={onPick}
        />,
      ),
    );
    await flush();
    expect(side("traex").querySelector('[data-agent-mark="trae"]')).not.toBeNull();
    expect(side("traex").querySelector('[data-agent-mark="generic"]')).toBeNull();
    expect(rows()[0].textContent).toBe("GPT-5.5");
  });

  it("groups models by series (Orchestrator under Gemini, GPT-OSS under GPT) with Other for unrecognized rows in three-column mode", async () => {
    const agyMixed: PanelProvider = {
      id: "agy",
      name: "agy",
      engine: "agy",
      models: [
        ...["high", "xhigh", "medium", "low"].map((e) => level("gemini-4-neon", "Gemini 4 Neon", e)),
        ...["high", "medium", "low"].map((e) => level("gemini-3.8-flash", "Gemini 3.8 Flash", e)),
        ...["medium", "low"].map((e) => level("gemini-3.5-flash", "Gemini 3.5 Flash", e)),
        { id: "gemini-pro-orchestrator-neon", name: "Orchestrator (Neon)", efforts: [] },
        { id: "gemini-pro-orchestrator", name: "Orchestrator (Carbon)", efforts: [] },
        { id: "gemini-pro-orchestrator-argon", name: "Orchestrator (Argon)", efforts: [] },
        ...["low", "medium", "high"].map((e) => level("claude-opus-5-5", "Claude Opus 5.5", e)),
        ...["low", "medium", "high"].map((e) => level("claude-sonnet-5-5", "Claude Sonnet 5.5", e)),
        { id: "gpt-oss-120b-medium", name: "GPT-OSS 120B (Medium)", efforts: [] },
        { id: "custom-alpha", name: "Custom Alpha", efforts: [] },
      ],
    };
    const onPick = vi.fn(async () => true);
    const onClose = vi.fn();
    act(() =>
      root.render(
        <ModelPanel
          anchor={anchor}
          onClose={onClose}
          providers={[agyMixed, claude, codex]}
          state={{ current: { provider: "agy", model: "gemini-pro-orchestrator-neon" }, recommended: ["agy"] }}
          scope="assistant"
          onPick={onPick}
        />,
      ),
    );
    await flush();

    const groups = [...document.body.querySelectorAll<HTMLElement>("[data-panel-family]")];
    expect(groups.map((g) => [g.dataset.panelFamily, g.getAttribute("aria-label")])).toEqual([
      ["gemini", "Gemini"],
      ["claude", "Claude"],
      ["gpt", "GPT"],
      ["other", "其他"],
    ]);

    const groupRows = (key: string) =>
      [...groups.find((g) => g.dataset.panelFamily === key)!.querySelectorAll<HTMLElement>("[data-panel-row]")].map(
        (r) => r.querySelector(".truncate")?.textContent,
      );
    expect(groupRows("gemini")).toEqual([
      "Gemini 4 Neon",
      "Gemini 3.8 Flash",
      "Orchestrator (Neon)",
      "Orchestrator (Carbon)",
      "Orchestrator (Argon)",
    ]);
    expect(groups.find((g) => g.dataset.panelFamily === "gemini")?.querySelector("[data-panel-fold]")?.textContent).toBe("更早版本 · 1");
    expect(groupRows("claude")).toEqual(["Claude Opus 5.5", "Claude Sonnet 5.5"]);
    expect(groupRows("gpt")).toEqual(["GPT-OSS 120B (Medium)"]);
    expect(groupRows("other")).toEqual(["Custom Alpha"]);
    expect(
      groups.find((g) => g.dataset.panelFamily === "gemini")?.querySelector('[data-current="true"]')?.textContent,
    ).toContain("Orchestrator (Neon)");
    expect(groups.find((g) => g.dataset.panelFamily === "claude")?.querySelector("[data-panel-fold]")).toBeNull();
    expect(groups.find((g) => g.dataset.panelFamily === "gpt")?.querySelector("[data-panel-fold]")).toBeNull();
    expect(groups.find((g) => g.dataset.panelFamily === "other")?.querySelector("[data-panel-fold]")).toBeNull();
  });

  it("groups the middle column by the user's own rules first, and follows a change made in another tab", async () => {
    const agyMixed: PanelProvider = {
      id: "agy",
      name: "agy",
      engine: "agy",
      models: [
        ...["high", "xhigh", "medium", "low"].map((e) => level("gemini-4-neon", "Gemini 4 Neon", e)),
        { id: "gemini-pro-orchestrator-neon", name: "Orchestrator (Neon)", efforts: [] },
        { id: "gemini-pro-orchestrator-argon", name: "Orchestrator (Argon)", efforts: [] },
        ...["low", "medium", "high"].map((e) => level("claude-opus-5-5", "Claude Opus 5.5", e)),
        { id: "custom-alpha", name: "Custom Alpha", efforts: [] },
      ],
    };
    localStorage.setItem(modelGroupRulesKey(), JSON.stringify([
      { match: "gemini-pro-orchestrator*", group: "Orchestrators" },
      { match: "custom alpha", group: "Mine" },
    ]));
    act(() =>
      root.render(
        <ModelPanel
          anchor={anchor}
          onClose={vi.fn()}
          providers={[agyMixed, claude, codex]}
          state={{ current: { provider: "agy", model: "gemini-pro-orchestrator-neon" }, recommended: ["agy"] }}
          scope="assistant"
          onPick={vi.fn(async () => true)}
        />,
      ),
    );
    await flush();
    const families = () => [...document.body.querySelectorAll<HTMLElement>("[data-panel-family]")].map((g) => [g.dataset.panelFamily, g.getAttribute("aria-label")]);
    const familyRows = (key: string) =>
      [...document.body.querySelectorAll<HTMLElement>(`[data-panel-family="${key}"] [data-panel-row]`)].map((r) => r.querySelector(".truncate")?.textContent);
    expect(families()).toEqual([
      ["gemini", "Gemini"],
      ["group:orchestrators", "Orchestrators"],
      ["claude", "Claude"],
      ["group:mine", "Mine"],
    ]);
    expect(familyRows("group:orchestrators")).toEqual(["Orchestrator (Neon)", "Orchestrator (Argon)"]);
    expect(familyRows("group:mine")).toEqual(["Custom Alpha"]);

    // another tab of this hub keeps other rules: the open panel follows at once
    localStorage.setItem(modelGroupRulesKey(), JSON.stringify([{ match: "gemini-4-neon", group: "Neon" }]));
    act(() => void window.dispatchEvent(new StorageEvent("storage", { key: modelGroupRulesKey() })));
    expect(families()).toEqual([
      ["group:neon", "Neon"],
      ["gemini", "Gemini"],
      ["claude", "Claude"],
      ["other", "其他"],
    ]);
    expect(familyRows("group:neon")).toEqual(["Gemini 4 Neon"]);
    expect(familyRows("gemini")).toEqual(["Orchestrator (Neon)", "Orchestrator (Argon)"]);

    // and none at all: the panel groups as it always did
    localStorage.removeItem(modelGroupRulesKey());
    act(() => void window.dispatchEvent(new StorageEvent("storage", { key: modelGroupRulesKey() })));
    expect(families()).toEqual([
      ["gemini", "Gemini"],
      ["claude", "Claude"],
      ["other", "其他"],
    ]);
  });

  it("an Agent's Claude Code default entry keeps the model it runs as its second line, with no ID line; the effort column names that model", async () => {
    const list: LauncherModels = { agent: "claude", models: [
      { id: "default", name: "Default (recommended)", default: true, resolved: "claude-opus-5-5", efforts: ["low", "medium", "high"] },
      { id: "opus", name: "Opus 5.5", resolved: "claude-opus-5-5", efforts: ["low", "medium", "high"] },
    ] };
    // no model reported yet: the default entry is what runs
    const s = { machine_id: "mac", session_id: "s1", title: "t", cwd: "/code", status: "idle", state: "idle", agent: "claude", launcher: "claude", effort: "high" } as Session;
    const { providers, state: running } = sessionPanel(s, [{ name: "claude" }], () => ({ list }));
    act(() => root.render(<ModelPanel anchor={anchor} onClose={vi.fn()} providers={providers} state={running} scope="agent" onPick={vi.fn(async () => true)} />));
    await flush();
    const entry = rows().find((r) => r.dataset.panelRow === "model:claude\ndefault")!;
    expect(label(entry)).toBe(t("lib-new-agent-panel.follow_launcher"));
    expect(entry.querySelector('[title="Opus 5.5"]')?.textContent).toBe("Opus 5.5");
    expect(entry.querySelector("[data-row-id]")).toBeNull();
    expect(document.body.querySelector("[data-panel-levels] span.ml-auto")?.textContent).toBe("Opus 5.5");
  });
});

describe("four independent dimensions (engine, channel, model, effort)", () => {
  const gpt = (id: string, efforts: string[]): PanelModel => ({ id, name: id.toUpperCase(), efforts });
  const providers: PanelProvider[] = [
    { id: "claude", name: "Claude Code", engine: "claude", models: [{ id: "opus", name: "Opus 5.5", efforts: ["low", "medium", "high"] }] },
    { id: "codex", name: "Codex", engine: "codex", models: [gpt("gpt-5.5", ["low", "medium", "high", "xhigh"])] },
    { id: "relaygate", name: "relaygate", engine: "claude", models: [{ id: "opus", name: "Opus 5.5", efforts: ["low", "high"] }] },
    { id: "relaygate_api", name: "relaygate_api", engine: "claude", models: [{ id: "sonnet", name: "Sonnet 5", efforts: [] }] },
    { id: "relaygate-codex", name: "RelayGate Codex", engine: "codex", models: [gpt("gpt-5.5", ["low", "high"]), gpt("gpt-5.5-mini", ["low"])] },
    { id: "relaygate-agy", name: "Antigravity (RelayGate)", engine: "agy", models: [{ id: "neon", name: "Gemini 4 Neon", efforts: [] }] },
  ];
  const option = (axis: string, id?: string) => [...document.body.querySelectorAll<HTMLButtonElement>(`[data-panel-axis="${axis}"] [data-panel-axis-option${id ? `="${id}"` : ""}]`)];
  const name = (b: Element) => b.querySelector(".truncate")?.textContent ?? "";
  const show = async (current = { provider: "codex", model: "gpt-5.5" }) => {
    const onPick = vi.fn(async () => true);
    act(() => root.render(<ModelPanel anchor={anchor} onClose={vi.fn()} providers={providers} state={{ current, recommended: [] }} scope="assistant" onPick={onPick} />));
    await flush();
    return onPick;
  };

  it("draws four columns: engines are real runtimes only, gateways are channels", async () => {
    await show();
    expect(document.body.querySelectorAll("[data-panel-axis]")).toHaveLength(2);
    expect(document.body.querySelector("[data-panel-levels]")).not.toBeNull();
    const engines = option("runtime").map(name);
    expect(engines).toEqual(["Claude Code", "Codex", "Antigravity"]);
    for (const gateway of ["relaygate", "relaygate_api", "RelayGate Codex", "Antigravity (RelayGate)"]) expect(engines).not.toContain(gateway);
    // the direct API launcher is its own channel and says so, never a second "relaygate"
    expect(option("channel").map(name)).toEqual(["原生登录", "RelayGate", "RelayGate（直接 API）"]);
  });

  it("filters the others live and greys what doesn't fit with a reason, never hiding it", async () => {
    const onPick = await show();
    // Codex: relaygate_api serves only Claude Code, so it is greyed with why and can't be chosen
    const api = option("channel").find((b) => name(b) === "RelayGate（直接 API）")!;
    expect(api.getAttribute("aria-disabled")).toBe("true");
    expect(api.querySelector("[data-panel-axis-reason]")?.textContent).toContain("当前引擎不支持此渠道");
    act(() => api.click());
    expect(option("runtime", "codex")[0].getAttribute("aria-pressed")).toBe("true");
    // channel RelayGate on Codex: its own models in the middle
    act(() => option("channel").find((b) => name(b) === "RelayGate")!.click());
    expect(rows().map((r) => r.dataset.panelRow)).toEqual(["model:relaygate-codex\ngpt-5.5", "model:relaygate-codex\ngpt-5.5-mini"]);
    // the mini model takes only "low": the channel's other levels are greyed with why
    act(() => rows()[1].click());
    await flush();
    expect(onPick).toHaveBeenLastCalledWith({ provider: "relaygate-codex", model: "gpt-5.5-mini" });
    const high = levels().find((b) => b.dataset.panelLevel === "high")!;
    expect(high.getAttribute("aria-disabled")).toBe("true");
    expect(high.textContent).toContain("此模型不支持该强度");
    // engine Claude Code keeps the RelayGate channel (its route there), and relaygate_api becomes choosable
    act(() => option("runtime", "claude")[0].click());
    expect(rows().map((r) => r.dataset.panelRow)).toEqual(["model:relaygate\nopus"]);
    expect(option("channel").find((b) => name(b) === "RelayGate（直接 API）")!.hasAttribute("aria-disabled")).toBe(false);
  });
});

describe("the columns after a switch (live defects)", () => {
  it("keeps the effort column filled with the new engine's default model when the one that runs isn't there", async () => {
    await open();
    expect(levels().length).toBeGreaterThan(0);
    act(() => side("codex").click());
    await flush();
    // no hover, no pick: the effort column shows the new route's first model, not a blank column
    expect(document.body.querySelector("[data-panel-levels]")!.textContent).toContain("GPT 5.5");
    expect(levels().map((b) => b.dataset.panelLevel)).toEqual(["low", "medium", "high"]);
    expect(levels().some((b) => b.disabled)).toBe(false);
  });

  it("never lets a greyed option's multi-line reason be squeezed: every column entry keeps its own height", async () => {
    await open();
    const entries = [...document.body.querySelectorAll<HTMLButtonElement>("[data-panel-axis-option], [data-panel-level]")];
    expect(entries.length).toBeGreaterThan(0);
    for (const b of entries) expect(b.classList.contains("shrink-0")).toBe(true);
    for (const r of rows()) expect(r.classList.contains("shrink-0")).toBe(true);
    // the engine column is wide enough for "Claude Code" with its check
    expect(document.body.querySelector('[data-panel-axis="runtime"]')!.classList.contains("w-[160px]")).toBe(true);
  });

  it("lists one channel per gateway with launchers, hub routes, a direct API and Oh My Pi together", async () => {
    const m = (id: string): PanelModel => ({ id, name: id, efforts: ["low", "high"] });
    const providers: PanelProvider[] = [
      { id: "claude", name: "Claude Code", engine: "claude", models: [m("opus")] },
      { id: "codex", name: "Codex", engine: "codex", models: [m("gpt-5.5")] },
      { id: "relaygate", name: "RelayGate", engine: "claude", models: [m("opus")] },
      { id: "relaygate_api", name: "RelayGate", engine: "claude", models: [m("opus")] },
      { id: "relaygate-codex", name: "RelayGate Codex", engine: "codex", models: [m("gpt-5.5")] },
      { id: "execution:relaygate:claude", name: "RelayGate · Claude Code", engine: "claude", runtime: "claude", channel: "relaygate", models: [m("opus")] },
      { id: "execution:relaygate:codex", name: "RelayGate · Codex", engine: "codex", runtime: "codex", channel: "relaygate", models: [m("gpt-5.5")] },
      { id: "execution:relaygate:agy", name: "RelayGate · Antigravity", engine: "agy", runtime: "agy", channel: "relaygate", models: [m("gemini")] },
      { id: "execution:relaygate:omp", name: "RelayGate · Oh My Pi", engine: "omp", runtime: "omp", channel: "relaygate", models: [m("opus")] },
    ];
    act(() => root.render(<ModelPanel anchor={anchor} onClose={() => {}} providers={providers} state={{ current: { provider: "claude", model: "opus" }, recommended: ["claude"] }} scope="assistant" onPick={async () => true} />));
    await flush();
    const channels = [...document.body.querySelectorAll<HTMLButtonElement>('[data-panel-axis="channel"] [data-panel-axis-option]')].map(label);
    expect(channels).toEqual(["原生登录", "RelayGate", "RelayGate（直接 API）"]);
    // choosing the gateway on Claude Code opens the launcher, not the hub's route for it
    const gateway = document.body.querySelector<HTMLButtonElement>('[data-panel-axis="channel"] [data-panel-axis-option="gw:relaygate"]')!;
    act(() => gateway.click());
    await flush();
    expect(rows()[0]?.dataset.panelRow).toBe("model:relaygate\nopus");
  });

  it("says the effort in the default view's auto line, the model's default when the setup keeps none", async () => {
    act(() => root.render(<ModelPanel anchor={anchor} onClose={() => {}} providers={[codex]} state={{ current: { provider: "codex", model: "gpt-5.5" }, recommended: ["codex"] }} scope="assistant" onPick={async () => true} initialView="models" />));
    await flush();
    const auto = document.body.querySelector("[data-panel-auto-route]")!;
    expect(auto.textContent).toContain("Codex · 原生登录 · GPT 5.5 · Medium");
  });

  it("renders compatibility bridge badges for bridged_stable and bridged_experimental models and localizes CLI copy", async () => {
    const bridgedProviders: PanelProvider[] = [
      {
        id: "relaygate",
        name: "RelayGate",
        engine: "claude",
        models: [
          { id: "claude-opus-5-5", name: "Opus 5.5", description: "Custom Opus model (claude-opus-5-5)", efforts: ["low", "high"] },
          { id: "gemini-4-neon", name: "Gemini 4 Neon", efforts: ["low", "high"], edgeTier: "bridged_stable" },
          { id: "gpt-6.2-sol", name: "GPT-6.2 Sol", efforts: ["low", "high"], edgeTier: "bridged_experimental" },
        ],
      },
    ];
    act(() =>
      root.render(
        <ModelPanel
          anchor={anchor}
          onClose={vi.fn()}
          providers={bridgedProviders}
          state={{ current: { provider: "relaygate", model: "claude-opus-5-5", effort: "high" }, recommended: [] }}
          scope="assistant"
          onPick={vi.fn(async () => true)}
        />,
      ),
    );
    await flush();
    const stableBadge = document.body.querySelector('[data-bridge-badge="bridged_stable"]');
    const expBadge = document.body.querySelector('[data-bridge-badge="bridged_experimental"]');
    expect(stableBadge?.textContent).toBe(t("ui-modelpanel.bridged"));
    expect(expBadge?.textContent).toBe(t("ui-modelpanel.bridged_experimental"));
    const opusRow = rows().find((r) => r.dataset.panelRow === "model:relaygate\nclaude-opus-5-5")!;
    expect(opusRow.getAttribute("title")).toBe("自定义 Opus 模型（claude-opus-5-5）");
  });
});

it("shows the exhausted reset on a disabled narrow launcher row", () => {
  const onToggle = vi.fn();
  const reset = new Date(Date.now() + 48 * 3600_000).toISOString();
  act(() => root.render(<LauncherRow provider={{ ...agy, models: null, unavailable: "Quota exhausted", unavailableUntil: reset }} state={state} expanded={false} frozen={false} onToggle={onToggle} />));
  const blocked = host.querySelector<HTMLButtonElement>("[data-panel-launcher=agy]")!;
  expect(blocked.disabled).toBe(true);
  expect(blocked.textContent).toContain(t("ui-modelpanel.quota_exhausted"));
  expect(blocked.textContent).toContain("重置");
  act(() => blocked.click());
  expect(onToggle).not.toHaveBeenCalled();
});


it("keeps AGY available when only one model is quota exhausted", async () => {
  const onPick = vi.fn(async () => true);
  const reason = "额度已用尽 · 12/3 14:58 重置"; // i18n-ignore
  const provider: PanelProvider = { ...agy, models: [
    { id: "gemini-4-carbon", name: "Gemini 4 Carbon", efforts: [], unavailable: reason },
    { id: "gemini-4-neon-high", name: "Gemini 4 Neon", efforts: [] },
  ] };
  act(() => root.render(<ModelPanel anchor={anchor} onClose={() => {}} providers={[provider]} state={{ ...state, current: null }} scope="assistant" onPick={onPick} />));
  await flush();
  expect(side("agy").disabled).toBe(false);
  const rows = [...document.body.querySelectorAll<HTMLElement>("[data-panel-row]")];
  const blocked = rows.find((r) => r.textContent?.includes("Gemini 4 Carbon"))!;
  const healthy = rows.find((r) => r.textContent?.includes("Gemini 4 Neon"))!;
  expect(blocked.getAttribute("aria-disabled")).toBe("true");
  expect(blocked.textContent).toContain(reason);
  act(() => { blocked.click(); blocked.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })); });
  expect(onPick).not.toHaveBeenCalled();
  act(() => healthy.click());
  await flush();
  expect(onPick).toHaveBeenCalled();
});

it("does not disable healthy effort variants when one AGY tier is exhausted", async () => {
  const onPick = vi.fn(async () => true);
  const provider: PanelProvider = { ...agy, models: agy.models!.map((m) => m.defaultEffort === "high" ? { ...m, unavailable: "Quota exhausted" } : m) };
  act(() => root.render(<ModelPanel anchor={anchor} onClose={() => {}} providers={[provider]} state={{ ...state, current: { provider: "agy", model: "gemini-4-neon-low" } }} scope="assistant" onPick={onPick} />));
  await flush();
  const exhausted = rows().find((r) => r.dataset.panelRow === "model:agy\ngemini-4-neon-high")!;
  expect(exhausted.getAttribute("aria-disabled")).toBe("true");
  expect(levels().map((b) => b.dataset.panelLevel)).toEqual(["low", "medium", "xhigh"]);
  act(() => levels().find((b) => b.dataset.panelLevel === "xhigh")!.click());
  await flush();
  expect(onPick).toHaveBeenCalledWith({ provider: "agy", model: "gemini-4-neon-xhigh" });
});

it("offers an immediate quota check beside the AGY launcher while a model is exhausted", async () => {
  const onCheckQuota = vi.fn(async () => {});
  const provider = { ...agy, models: [{ id: "carbon", name: "Carbon", efforts: [], unavailable: "Quota exhausted" }] };
  act(() => root.render(<ModelPanel anchor={anchor} onClose={() => {}} providers={[provider]} state={state} scope="assistant" onPick={async () => true} onCheckQuota={onCheckQuota} />));
  await flush();
  const check = document.body.querySelector<HTMLButtonElement>("[data-quota-recheck] button")!;
  expect(check).not.toBeNull();
  await act(async () => check.click());
  expect(onCheckQuota).toHaveBeenCalledWith("agy");
  expect(side("agy").disabled).toBe(false);
});

it("keeps the legacy reset visible while inspecting an exhausted route in the engine column", async () => {
  const onPick = vi.fn(async () => true);
  const reset = new Date(Date.now() + 48 * 3600_000).toISOString();
  act(() => root.render(<ModelPanel anchor={anchor} onClose={() => {}} providers={[codex, { ...agy, models: null, unavailable: "Quota exhausted", unavailableUntil: reset }]} state={{ ...state, current: { provider: "codex", model: "gpt-5.5" } }} scope="assistant" onPick={onPick} />));
  await flush();
  const route = side("agy");
  expect(route.textContent).toContain(t("ui-modelpanel.quota_exhausted"));
  expect(route.textContent).toContain("重置");
  act(() => route.click());
  await flush();
  expect(onPick).not.toHaveBeenCalled();
});

it("does not mark an AGY engine unavailable from an estimated reset alone", async () => {
  act(() => root.render(<ModelPanel anchor={anchor} onClose={() => {}} providers={[{ ...agy, unavailableUntil: new Date(Date.now() + 48 * 3600_000).toISOString() }]} state={state} scope="assistant" onPick={async () => true} />));
  await flush();
  expect(side("agy").querySelector("[data-panel-axis-reason]")).toBeNull();
  expect(side("agy").getAttribute("aria-disabled")).not.toBe("true");
});
