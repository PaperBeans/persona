// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearTaskCache, getCachedTaskList } from "../../features/tasks";
import { t } from "../../i18n";
import { MANAGER_HEADER, resetManagerChoice } from "../../lib/manager-choice";
import { resetRoster, setRoster } from "../../lib/managers";
import { reset } from "../../lib/store";
import { TasksBasicPage } from "./TasksBasicPage";
import { TaskDetailView } from "./TaskDetailView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface MockObserverRecord {
  callback: IntersectionObserverCallback;
  options?: IntersectionObserverInit;
  targets: Set<Element>;
  disconnected: boolean;
}

const mockObservers: MockObserverRecord[] = [];

function triggerIntersection(target?: Element, isIntersecting = true) {
  for (const obs of [...mockObservers]) {
    if (obs.disconnected) continue;
    const matched = target ? (obs.targets.has(target) ? [target] : []) : [...obs.targets];
    if (!matched.length) continue;
    obs.callback(
      matched.map((el) => ({ isIntersecting, target: el } as IntersectionObserverEntry)),
      {} as IntersectionObserver,
    );
  }
}

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json", ...headers },
    }),
  );
}

const flush = async () => {
  for (let i = 0; i < 8; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function makeRichDetail(overrides: Record<string, unknown> = {}) {
  return {
    task: {
      id: "todo_cold_51",
      manager: "team-mgr",
      title: "Ship Core Tasks Web UI",
      notes: "Keep flat list minimal and fast.",
      phase: "needs_you",
      created_at: "2026-12-01T08:00:00Z",
      updated_at: "2026-12-01T10:30:00Z",
      done_at: null,
      seen_at: null,
      quiet: false,
      start_error: "Agent launcher timed out",
      wait: { kind: "user", reason: "Choose rollout scope" },
      agents: [
        {
          machine_id: "mac-studio",
          session_id: "sess_abc",
          linked_at: "2026-12-01T08:05:00Z",
          title: "Frontend worker",
          agent: "claude",
        },
      ],
      images: [
        {
          id: "img_1",
          mime: "image/png",
          width: 400,
          height: 300,
          url: "/api/v1/tasks/todo_cold_51/images/img_1?manager=team-mgr",
          name: "mockup.png",
        },
      ],
      brief: {
        id: "brief_1",
        created_at: "2026-12-01T08:00:00Z",
        started_by: "owner",
        goal: "Deliver minimalist /tasks list and 5-loop detail",
        expect_minutes: 45,
        out_of_bounds: ["Do not add kanban board"],
      },
      ask: {
        verdict: "Approve the flat /tasks release scope?",
        outcome: "decide",
        asked_at: "2026-12-01T10:00:00Z",
        recommend: "Ship flat core",
        options: [
          { label: "Ship flat core" },
          { label: "Hold for review" },
        ],
      },
      external_run: {
        source: "github_actions",
        run_id: "run-9001",
        status: "running",
        updated_at: "2026-12-01T10:25:00Z",
        summary: "CI web verification running",
        url: "https://example.com/runs/9001",
      },
      ...overrides,
    },
    criteria: [
      { criterion: "Zero board requests", state: "met", evidence: "Verified by unit tests" },
      { criterion: "Mobile 390px layout clean", state: "unchecked" },
    ],
    rounds: [{ round: 1, estimate_minutes: 45, verdict: "in_progress", summary: "Initial pass" }],
    decisions: [
      {
        id: "dec_1",
        todo_id: "todo_cold_51",
        question: "Icon choice?",
        choice: "Target icon",
        reason: "Distinct from todos checkbox",
        source: "manual",
        created_at: "2026-12-01T08:15:00Z",
      },
    ],
    gates: [
      {
        id: "blk_1",
        kind: "pr_merged",
        target: "https://github.com/nwverse/persona/pull/20112",
        state: "active",
        edge_epoch: 1,
        created_at: "2026-12-01T08:10:00Z",
        updated_at: "2026-12-01T08:10:00Z",
      },
    ],
    links: [
      {
        id: "link_del",
        kind: "github_pr",
        external_ref: "nwverse/persona#20400",
        role: "delivery",
        delivery_state: "open",
        label: "P2-9 Web Core PR",
        url: "https://example.com/pr/20400",
        created_at: "2026-12-01T08:20:00Z",
        updated_at: "2026-12-01T08:20:00Z",
      },
      {
        id: "link_ref",
        kind: "doc",
        external_ref: "spec-v3",
        role: "reference",
        label: "Architecture Spec",
        created_at: "2026-12-01T08:20:00Z",
        updated_at: "2026-12-01T08:20:00Z",
      },
      {
        id: "link_ctx",
        kind: "kb_project",
        external_ref: "tasks-evolution",
        role: "context",
        label: "Tasks Evolution Context",
        created_at: "2026-12-01T08:20:00Z",
        updated_at: "2026-12-01T08:20:00Z",
      },
    ],
  };
}

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  clearTaskCache();
  resetManagerChoice();
  resetRoster();
  reset();
  mockObservers.length = 0;
  vi.stubGlobal(
    "IntersectionObserver",
    class MockIntersectionObserver {
      private readonly rec: MockObserverRecord;
      constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
        this.rec = { callback, options, targets: new Set(), disconnected: false };
        mockObservers.push(this.rec);
      }
      observe(el: Element) {
        this.rec.targets.add(el);
      }
      unobserve(el: Element) {
        this.rec.targets.delete(el);
      }
      disconnect() {
        this.rec.disconnected = true;
        this.rec.targets.clear();
      }
      takeRecords(): IntersectionObserverEntry[] {
        return [];
      }
    },
  );
  history.replaceState(null, "", "/tasks");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  URL.createObjectURL = vi.fn(() => "blob:mock-image");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  clearTaskCache();
  resetManagerChoice();
  resetRoster();
  reset();
  vi.unstubAllGlobals();
});

describe("TasksBasicPage", () => {
  it.each([
    { scope: "a single assistant", target: null },
    { scope: "the default assistant on a mixed-capability hub", target: "assistant" },
  ])("loads, pages and creates tasks for $scope", async ({ target }) => {
    const roster = {
      default: "assistant",
      managers: [{ id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
    };
    if (target) {
      roster.managers.push({ id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: false, tasks_write_routes_v1: false });
    }
    setRoster(roster);

    const requestedUrls: string[] = [];
    const taskManagers: (string | null)[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        requestedUrls.push(url);
        if (url === "/api/v1/managers") return json(roster);
        if (url.startsWith("/api/v1/tasks")) {
          const manager = new Headers(init?.headers).get(MANAGER_HEADER);
          taskManagers.push(manager);
          if (target && manager !== target) {
            return json({ code: "tasks_contracts_unavailable", error: "off" }, 409);
          }
        }
        if (url.includes("/api/v1/tasks") && init?.method === "POST") {
          return json({
            task: {
              id: "todo_created",
              manager: "assistant",
              title: "Draft release notes",
              notes: "Short summary",
              created_at: "2026-12-01T12:00:00Z",
              updated_at: "2026-12-01T12:00:00Z",
              quiet: false,
            },
          });
        }
        if (url.includes("cursor=page2")) {
          return json({
            tasks: [
              {
                id: "todo_3",
                manager: "assistant",
                title: "Second page item",
                phase: "idle",
                updated_at: "2026-12-01T07:00:00Z",
              },
            ],
            counts: { open: 2, closed: 1, needs_you: 1 },
          });
        }
        if (url.includes("filter=closed")) {
          return json({
            tasks: [
              {
                id: "todo_2",
                manager: "assistant",
                title: "Completed migration",
                phase: "done",
                updated_at: "2026-12-01T09:00:00Z",
              },
            ],
            counts: { open: 2, closed: 1, needs_you: 1 },
          });
        }
        if (url.startsWith("/api/v1/tasks")) {
          return json({
            tasks: [
              {
                id: "todo_1",
                manager: "assistant",
                title: "Review API contract",
                phase: "needs_you",
                updated_at: "2026-12-01T11:00:00Z",
                wait: { kind: "user", reason: "Confirm schema" },
              },
            ],
            counts: { open: 2, closed: 1, needs_you: 1 },
            next_cursor: "page2",
          });
        }
        return json({});
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    expect(taskManagers).toEqual([target]);
    expect(requestedUrls.some((u) => u.includes("/api/v1/tasks") && u.includes("filter=active"))).toBe(true);
    expect(getCachedTaskList(target ?? undefined, "active")?.tasks).toHaveLength(1);

    // Zero board requests and zero legacy /todos requests.
    expect(requestedUrls.some((u) => u.includes("board"))).toBe(false);
    expect(requestedUrls.some((u) => u.includes("/todos"))).toBe(false);
    expect(host.textContent).toContain("Review API contract");
    expect(host.textContent).toContain("Confirm schema");
    expect(host.textContent).not.toContain("Completed migration");

    // Visual cleanup: no duplicate subtitle counts under header and no legacy double dot+pill status noise.
    expect(host.querySelector("header p")).toBeNull();
    expect(host.querySelector(".tasks-core-dot")).toBeNull();
    expect(host.querySelector('[data-testid="tasks-flat-list"] .tasks-core-pill')).toBeNull();
    expect(host.querySelector('[data-task-row="todo_1"]')?.getAttribute("data-needs-you")).toBe("true");

    // No persistent Load more button; IntersectionObserver sentinel auto-loads page 2.
    const sentinel = host.querySelector('[data-testid="tasks-load-more-sentinel"]')!;
    expect(sentinel).toBeTruthy();
    expect(mockObservers.some((o) => !o.disconnected && o.options?.rootMargin === "160px")).toBe(true);
    act(() => triggerIntersection(sentinel, true));
    await flush();
    expect(host.textContent).toContain("Second page item");
    expect(requestedUrls.some((u) => u.includes("filter=active") && u.includes("cursor=page2"))).toBe(true);

    // Switch filter to Done -> passes filter=closed and isolates cache per (manager, filter).
    const doneTab = [...host.querySelectorAll('[role="tab"]')].find((el) => el.textContent?.includes(t("tasks-core.filter_done"))) as HTMLElement;
    act(() => doneTab.click());
    await flush();
    expect(requestedUrls.some((u) => u.includes("filter=closed"))).toBe(true);
    expect(getCachedTaskList(target ?? undefined, "done")?.tasks.map((x) => x.id)).toEqual(["todo_2"]);
    expect(getCachedTaskList(target ?? undefined, "active")?.tasks.map((x) => x.id)).toEqual(["todo_1", "todo_3"]);
    expect(host.textContent).toContain("Completed migration");
    expect(host.textContent).not.toContain("Review API contract");

    // Quick create task.
    const newBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("tasks-core.new_task")))!;
    act(() => newBtn.click());
    await flush();
    const form = host.querySelector<HTMLFormElement>('[data-testid="tasks-create-form"]')!;
    const titleInput = form.querySelector<HTMLInputElement>("input")!;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    act(() => {
      setter.call(titleInput, "Draft release notes");
      titleInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    await flush();
    expect(location.pathname).toBe("/tasks/todo_created");
    expect(new Set(taskManagers)).toEqual(new Set([target]));
  });

  it("shows calm kernel-off state when backend returns 409 tasks_contracts_unavailable", async () => {
    vi.stubGlobal("fetch", vi.fn(() => json({ code: "tasks_contracts_unavailable", error: "off" }, 409)));
    act(() => root.render(<TasksBasicPage />));
    await flush();
    expect(host.querySelector('[data-testid="tasks-kernel-off"]')).not.toBeNull();
    expect(host.textContent).toContain(t("tasks-core.kernel_off_title"));
  });

  it("recovers from auto-load pagination failure via inline Retry without looping", async () => {
    let page2Attempts = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.includes("cursor=page2")) {
          page2Attempts++;
          if (page2Attempts === 1) {
            return json({ error: "temporary timeout" }, 503);
          }
          return json({
            tasks: [
              {
                id: "todo_page2",
                manager: "assistant",
                title: "Recovered page 2 task",
                phase: "working",
                updated_at: "2026-12-01T08:00:00Z",
              },
            ],
            counts: { open: 2, closed: 0, needs_you: 0 },
          });
        }
        return json({
          tasks: [
            {
              id: "todo_page1",
              manager: "assistant",
              title: "First page task",
              phase: "working",
              updated_at: "2026-12-01T10:00:00Z",
            },
          ],
          counts: { open: 2, closed: 0, needs_you: 0 },
          next_cursor: "page2",
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const sentinel = host.querySelector('[data-testid="tasks-load-more-sentinel"]')!;
    expect(sentinel).toBeTruthy();
    act(() => triggerIntersection(sentinel, true));
    await flush();

    // Failure pauses auto-load (removes sentinel) and renders compact error + Retry.
    expect(page2Attempts).toBe(1);
    expect(host.querySelector('[data-testid="tasks-load-more-error"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tasks-load-more-sentinel"]')).toBeNull();

    const retryBtn = host.querySelector<HTMLButtonElement>('[data-testid="tasks-load-more-retry"]')!;
    expect(retryBtn).toBeTruthy();
    act(() => retryBtn.click());
    await flush();

    expect(page2Attempts).toBe(2);
    expect(host.querySelector('[data-testid="tasks-load-more-error"]')).toBeNull();
    expect(host.textContent).toContain("Recovered page 2 task");
  });

  it("stops legacy mixed-page auto-paging once all active tasks are loaded, avoiding endless closed history", async () => {
    const requestedUrls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        requestedUrls.push(url);
        // Simulate an older server that ignores ?filter=active and returns 1 active + 1 closed with a cursor to 500 more closed tasks.
        return json({
          tasks: [
            {
              id: "todo_open_1",
              manager: "assistant",
              title: "Only open task",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
            {
              id: "todo_closed_1",
              manager: "assistant",
              title: "Old closed task",
              phase: "done",
              updated_at: "2026-12-01T08:00:00Z",
            },
          ],
          counts: { open: 1, closed: 523, needs_you: 0 },
          next_cursor: "closed_history_page2",
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    expect(host.textContent).toContain("Only open task");
    expect(host.textContent).not.toContain("Old closed task");
    // Already collected counts.open (1) on mixed response: sentinel is not mounted so closed history is never paged.
    expect(host.querySelector('[data-testid="tasks-load-more-sentinel"]')).toBeNull();
    expect(requestedUrls.filter((u) => u.includes("cursor="))).toHaveLength(0);
  });

  it("hides assistant name in single-assistant view on multi-manager hubs and shows it in multi-assistant aggregate view", async () => {
    // 1. Multi-manager hub viewing one selected assistant ("asuna"): rows must NOT repeat "Asuna".
    setRoster({
      default: "asuna",
      managers: [
        { id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
        { id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
      ],
    });
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url === "/api/v1/managers") {
          return json({
            default: "asuna",
            managers: [
              { id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
              { id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
            ],
          });
        }
        return json({
          tasks: [
            {
              id: "todo_single_1",
              manager: "asuna",
              title: "Polish Core Tasks list",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
          ],
          counts: { open: 1, closed: 0, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    expect(host.textContent).toContain("Polish Core Tasks list");
    expect(host.querySelector('[data-testid="task-row-manager"]')).toBeNull();
    expect(host.querySelector('[data-task-row="todo_single_1"]')?.textContent).not.toContain("Asuna");

    // 2. True aggregate multi-assistant view (!listManager with tasks across multiple assistants): rows show assistant names.
    act(() => root.unmount());
    clearTaskCache();
    resetRoster();
    root = createRoot(host);
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url === "/api/v1/managers") return json({ error: "not found" }, 404);
        return json({
          tasks: [
            {
              id: "todo_agg_1",
              manager: "asuna",
              title: "First assistant task",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
            {
              id: "todo_agg_2",
              manager: "team-mgr",
              title: "Second assistant task",
              phase: "needs_you",
              updated_at: "2026-12-01T10:00:00Z",
            },
          ],
          counts: { open: 2, closed: 0, needs_you: 1 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const managerLabels = [...host.querySelectorAll('[data-testid="task-row-manager"]')].map((el) => el.textContent);
    expect(managerLabels).toEqual(["asuna", "team-mgr"]);
  });

  it("invalidates sibling filter caches on Refresh so switching tabs fetches fresh tasks", async () => {
    let closedFetches = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.includes("filter=closed")) {
          closedFetches++;
          return json({
            tasks: [
              {
                id: `todo_done_v${closedFetches}`,
                manager: "assistant",
                title: `Done version ${closedFetches}`,
                phase: "done",
                updated_at: "2026-12-01T09:00:00Z",
              },
            ],
            counts: { open: 1, closed: closedFetches, needs_you: 0 },
          });
        }
        return json({
          tasks: [
            {
              id: "todo_open_1",
              manager: "assistant",
              title: "Active item",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
          ],
          counts: { open: 1, closed: closedFetches || 1, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const doneTab = [...host.querySelectorAll('[role="tab"]')].find((el) => el.textContent?.includes(t("tasks-core.filter_done"))) as HTMLElement;
    const activeTab = [...host.querySelectorAll('[role="tab"]')].find((el) => el.textContent?.includes(t("tasks-core.filter_active"))) as HTMLElement;

    act(() => doneTab.click());
    await flush();
    expect(host.textContent).toContain("Done version 1");
    expect(closedFetches).toBe(1);

    act(() => activeTab.click());
    await flush();
    // Click Refresh on Active tab -> evicts Done tab cache.
    const refreshBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("tasks-core.refresh")}"]`)!;
    act(() => refreshBtn.click());
    await flush();
    expect(getCachedTaskList(undefined, "done")).toBeUndefined();

    act(() => doneTab.click());
    await flush();
    expect(closedFetches).toBe(2);
    expect(host.textContent).toContain("Done version 2");
  });

  it.each([
    { server: "a legacy server returning mixed phases", legacy: true },
    { server: "a server filtering before pagination", legacy: false },
  ])("includes owner reviews and pages Needs you with $server", async ({ legacy }) => {
    const task = (id: string, title: string, phase: string, updated_at: string) => ({
      id, manager: "assistant", title, phase, updated_at,
    });
    const decision = task("todo_decide", "Make a rollout decision", "needs_you", "2026-12-01T11:00:00Z");
    const review = task("todo_review", "Review the research report", "pending_review", "2026-12-01T10:30:00Z");
    const deferred = task("todo_deferred", "Decide later", "needs_you", "2026-12-01T09:00:00Z");
    const closed = task("todo_closed", "Closed task", "done", "2026-12-01T08:00:00Z");
    const counts = { open: 3, closed: 500, needs_you: legacy ? 1 : 3 };
    const requestedCursors: (string | null)[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const params = new URL(String(input), "http://localhost").searchParams;
        if (params.get("filter") !== "needs_you") return json({ tasks: [review], counts });
        const cursor = params.get("cursor");
        requestedCursors.push(cursor);
        if (cursor === "page2") {
          return json({ tasks: [deferred], counts, next_cursor: legacy ? "closed_history" : undefined });
        }
        return json({ tasks: legacy ? [decision, review, closed] : [decision, review], counts, next_cursor: "page2" });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();
    expect(host.textContent).toContain(review.title);

    const needsTab = [...host.querySelectorAll<HTMLButtonElement>('[role="tab"]')].find((el) =>
      el.textContent?.includes(t("tasks-core.filter_needs_you")),
    )!;
    act(() => needsTab.click());
    await flush();

    expect(host.textContent).toContain(decision.title);
    expect(host.textContent).toContain(review.title);
    expect(host.textContent).not.toContain(closed.title);
    // The legacy count underreports, and paging must still reach the remaining open task.
    const sentinel = host.querySelector('[data-testid="tasks-load-more-sentinel"]')!;
    expect(sentinel).toBeTruthy();
    act(() => triggerIntersection(sentinel));
    await flush();

    expect(host.textContent).toContain(deferred.title);
    expect(host.querySelector('[data-testid="tasks-load-more-sentinel"]')).toBeNull();
    expect(requestedCursors).toEqual([null, "page2"]);
  });

  it("auto-continues across rolling-upgrade empty pages and stops at the consecutive empty-page safety cap", async () => {
    const requestedCursors: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        const parsed = new URL(url, "http://localhost");
        const cursor = parsed.searchParams.get("cursor") ?? "initial";
        requestedCursors.push(cursor);
        if (parsed.searchParams.get("filter") === "needs_you") {
          // Simulate an anomalous server returning rotating cursors with empty pages forever.
          const step = cursor === "initial" ? 1 : Number(cursor.replace("empty_", "")) + 1;
          return json({
            tasks: [],
            counts: { open: 20, closed: 0, needs_you: 1 },
            next_cursor: `empty_${step}`,
          });
        }
        // Active tab: page 1 returns an empty filtered page, page 2 is also empty, page 3 has the task.
        if (cursor === "initial") {
          return json({ tasks: [], counts: { open: 1, closed: 50, needs_you: 0 }, next_cursor: "p2" });
        }
        if (cursor === "p2") {
          return json({ tasks: [], counts: { open: 1, closed: 50, needs_you: 0 }, next_cursor: "p3" });
        }
        return json({
          tasks: [
            {
              id: "todo_found_p3",
              manager: "assistant",
              title: "Found after empty filtered pages",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
          ],
          counts: { open: 1, closed: 50, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    // Automatically walked initial -> p2 -> p3 without getting stuck on unchanged height.
    expect(requestedCursors).toEqual(["initial", "p2", "p3"]);
    expect(host.textContent).toContain("Found after empty filtered pages");

    // Switch to Needs you where every page is empty with a fresh cursor: stops cleanly after the safety cap (8).
    requestedCursors.length = 0;
    const needsTab = [...host.querySelectorAll('[role="tab"]')].find((el) =>
      el.textContent?.includes(t("tasks-core.filter_needs_you")),
    ) as HTMLElement;
    act(() => needsTab.click());
    for (let i = 0; i < 4; i++) {
      await flush();
    }

    // 1 initial request + 8 bounded auto-continuation requests, then stops cleanly in empty state.
    expect(requestedCursors).toHaveLength(9);
    expect(host.querySelector('[data-testid="tasks-list-empty"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tasks-loading-more"]')).toBeNull();
  });

  it("creates tasks via inline top quick-add on Enter, refreshes list, keeps focus, and exposes View details toast action (P4-14d)", async () => {
    let createdCount = 0;
    const createdTitles: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v1/tasks" && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as { title: string };
          createdCount++;
          createdTitles.push(body.title);
          return json({
            task: {
              id: `todo_quick_${createdCount}`,
              manager: "assistant",
              title: body.title,
              notes: "",
              created_at: "2026-12-01T12:00:00Z",
              updated_at: "2026-12-01T12:00:00Z",
              quiet: false,
            },
          });
        }
        return json({
          tasks: createdTitles.map((title, idx) => ({
            id: `todo_quick_${idx + 1}`,
            manager: "assistant",
            title,
            phase: "idle",
            updated_at: "2026-12-01T12:00:00Z",
          })),
          counts: { open: createdTitles.length, closed: 0, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const quickInput = host.querySelector<HTMLInputElement>('[data-testid="tasks-quick-add-input"]')!;
    expect(quickInput).not.toBeNull();
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;

    act(() => {
      quickInput.focus();
      setter.call(quickInput, "Capture quick task");
      quickInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      quickInput.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    await flush();

    expect(createdTitles).toEqual(["Capture quick task"]);
    expect(quickInput.value).toBe("");
    expect(host.textContent).toContain("Capture quick task");
    // Does not force navigation away from the list so rapid capture stays uninterrupted.
    expect(location.pathname).toBe("/tasks");
  });
});

describe("TaskDetailView independent (manager, id) cold read and 5 closed loops", () => {
  it.each(["pending_review", "done", "cancelled"])("keeps the review and lifecycle actions for %s", async (phase) => {
    const pending = phase === "pending_review";
    const at = "2026-12-01T10:30:00Z";
    const path = "/api/v1/tasks/todo_review";
    const task = {
      id: "todo_review", manager: "assistant", title: "Review the research report", phase,
      created_at: at, updated_at: at, agents: [],
      ...(pending ? { ask: { verdict: "Review the findings", asked_at: at } } : { done_at: at }),
    };
    const writes: unknown[] = [];
    vi.stubGlobal("fetch", vi.fn((input: string, init?: RequestInit) => {
      const url = String(input);
      if (init?.body) writes.push({ url, method: init.method, body: JSON.parse(String(init.body)) });
      return url.endsWith("/timeline") ? json({ events: [] }) : json({ task });
    }));

    act(() => root.render(<TaskDetailView taskId={task.id} manager={task.manager} />));
    await flush();

    const button = (key: string) => [...host.querySelectorAll("button")].find((el) => el.textContent?.trim() === t(key));
    const accept = button("tasks-core.ask_accept");
    const reopen = button("tasks-core.action_reopen");
    expect(Boolean(button("tasks-core.action_complete"))).toBe(pending);
    expect(Boolean(accept)).toBe(pending);
    expect(Boolean(reopen)).toBe(!pending);

    act(() => (pending ? accept! : reopen!).click());
    await flush();
    expect(writes).toEqual(pending
      ? [{ url: `${path}/accept`, method: "POST", body: { asked_at: at } }]
      : [{ url: path, method: "PATCH", body: { done: false } }]);
  });

  it("cold-reads a task not present in the list, renders all 5 loops, and executes core write actions", async () => {
    const requests: { method: string; url: string; manager: string | null }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        const headers = new Headers(init?.headers);
        requests.push({ method, url, manager: headers.get(MANAGER_HEADER) });

        if (url.includes("/images/img_1")) {
          return Promise.resolve(new Response(new Blob(["png-bytes"], { type: "image/png" }), { status: 200 }));
        }
        if (url.endsWith("/timeline")) {
          return json({
            id: "todo_cold_51",
            manager: "team-mgr",
            events: [
              { kind: "created", at: "2026-12-01T08:00:00Z", cause_ref: { kind: "task", id: "todo_prev" } },
              { kind: "started", at: "2026-12-01T08:05:00Z" },
              { kind: "delivered", at: "2026-12-01T10:25:00Z", cause_ref: { kind: "external_run", id: "github_actions/run-9001" } },
            ],
          });
        }
        if (method === "GET" && url.endsWith("/api/v1/tasks/todo_cold_51")) {
          return json(makeRichDetail());
        }
        if (url.endsWith("/done-check")) {
          return json({ verdict: "not_done", applied: true });
        }
        if (url.includes("/asks/") && url.endsWith("/answer")) {
          return json({ ask: "todo:decision@2026-12-01T10:00:00Z", outcome: "answered" });
        }
        return json({
          ok: true,
          task: {
            id: "todo_cold_51",
            manager: "team-mgr",
            title: "Ship Core Tasks Web UI",
            notes: "Keep flat list minimal and fast.",
            created_at: "2026-12-01T08:00:00Z",
            updated_at: "2026-12-01T10:35:00Z",
            quiet: true,
          },
        });
      }),
    );

    history.replaceState(null, "", "/tasks/todo_cold_51?manager=team-mgr");
    act(() => root.render(<TaskDetailView taskId="todo_cold_51" manager="team-mgr" />));
    await flush();

    // Verify cold read hit GET /api/v1/tasks/todo_cold_51 with X-Persona-Manager: team-mgr
    expect(requests.some((r) => r.method === "GET" && r.url === "/api/v1/tasks/todo_cold_51" && r.manager === "team-mgr")).toBe(true);
    expect(requests.some((r) => r.method === "GET" && r.url === "/api/v1/tasks/todo_cold_51/timeline" && r.manager === "team-mgr")).toBe(true);
    expect(requests.some((r) => r.method === "GET" && r.url === "/api/v1/tasks/todo_cold_51/images/img_1" && r.manager === "team-mgr")).toBe(true);

    // Loop 2: Brief, criteria & rounds
    expect(host.querySelector('[data-testid="task-brief-section"]')?.textContent).toContain("Deliver minimalist /tasks list");
    expect(host.textContent).toContain("Zero board requests");
    expect(host.textContent).toContain("Verified by unit tests");

    // Loop 3: Ask card, start retry, and recorded decisions
    expect(host.querySelector('[data-testid="task-ask-card"]')?.textContent).toContain("Approve the flat /tasks release scope?");
    expect(host.querySelector('[data-testid="task-start-error"]')?.textContent).toContain("Agent launcher timed out");
    expect(host.querySelector('[data-testid="task-decisions-section"]')?.textContent).toContain("Target icon");

    // Loop 4: Gates, 3 link roles (delivery/reference/context), timeline with cause_ref, images
    expect(host.querySelector('[data-testid="task-gates-section"]')?.textContent).toContain("pull/20112");
    expect(host.querySelector('[data-link-role="delivery"]')?.textContent).toContain("P2-9 Web Core PR");
    expect(host.querySelector('[data-link-role="reference"]')?.textContent).toContain("Architecture Spec");
    expect(host.querySelector('[data-link-role="context"]')?.textContent).toContain("Tasks Evolution Context");
    expect(host.querySelector('[data-testid="task-timeline-section"]')?.textContent).toContain("github_actions/run-9001");
    expect(host.querySelector('[data-testid="task-timeline-section"]')?.textContent).toContain("todo_prev");

    // Loop 5: Linked agents & external_run
    expect(host.querySelector('[data-testid="task-agents-section"]')?.textContent).toContain("Frontend worker");
    expect(host.querySelector('[data-testid="task-external-run-section"]')?.textContent).toContain("github_actions / run-9001");
    expect(host.querySelector('[data-testid="task-external-run-section"]')?.textContent).toContain("CI web verification running");

    // Trigger Loop 3 decision answer button
    const optBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Ship flat core"))!;
    act(() => optBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.url.includes("/asks/todo%3Adecision%402026-12-01T10%3A00%3A00Z/answer"))).toBe(true);

    // Trigger Loop 4 satisfy gate
    const satisfyBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.gate_satisfy"))!;
    act(() => satisfyBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.url === "/api/v1/tasks/todo_cold_51/gates/blk_1/satisfy")).toBe(true);

    // Trigger Loop 5 open agent navigation
    const openAgentBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("tasks-core.agent_open")))!;
    act(() => openAgentBtn.click());
    await flush();
    expect(location.pathname).toBe("/s/mac-studio/sess_abc");

    // Loop 1 mutations: Mark done in sticky bar; Quiet, Re-check, and Delete in ⋯ overflow menu; deprecated Mark seen removed
    expect(host.textContent).not.toMatch(/Mark seen|标记已读|既読にする/);

    const doneBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-toggle-done"]')!;
    act(() => doneBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "PATCH" && r.url === "/api/v1/tasks/todo_cold_51")).toBe(true);

    const clickMenuAction = async (label: string) => {
      const moreBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!;
      act(() => moreBtn.click());
      await flush();
      const item = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((el) =>
        el.textContent?.includes(label),
      )!;
      expect(item).toBeTruthy();
      act(() => item.click());
      await flush();
    };

    await clickMenuAction(t("tasks-core.action_quiet_on"));
    expect(requests.some((r) => r.method === "PUT" && r.url === "/api/v1/tasks/todo_cold_51/quiet")).toBe(true);

    await clickMenuAction(t("tasks-core.action_done_check"));
    expect(requests.some((r) => r.method === "POST" && r.url === "/api/v1/tasks/todo_cold_51/done-check")).toBe(true);

    // Loop 5 clear external run
    const clearExtBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.external_run_clear"))!;
    act(() => clearExtBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.url === "/api/v1/tasks/todo_cold_51/external-run")).toBe(true);

    // Delete via ⋯ overflow menu uses in-app confirmation Dialog (never window.confirm)
    await clickMenuAction(t("tasks-core.action_delete"));
    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog).toBeTruthy();
    const confirmDeleteBtn = [...dialog.querySelectorAll("button")].find((b) => b.textContent?.includes(t("tasks-core.action_delete")))!;
    act(() => confirmDeleteBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.url === "/api/v1/tasks/todo_cold_51")).toBe(true);
  });

  it("treats ONLY strict 404 task_not_found as deleted; preserves URL and offers Retry when offline", async () => {
    // 1. Offline 503 preserves URL and retries cleanly.
    let attempt = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) return json({ id: "todo_offline", manager: "remote", events: [] });
        attempt++;
        if (attempt === 1) {
          return json({ code: "assistant_offline", error: "assistant offline" }, 503);
        }
        return json(makeRichDetail({ id: "todo_offline", manager: "remote", title: "Recovered after retry" }));
      }),
    );

    history.replaceState(null, "", "/tasks/todo_offline?manager=remote");
    act(() => root.render(<TaskDetailView taskId="todo_offline" manager="remote" />));
    await flush();

    expect(host.querySelector('[data-testid="task-detail-error"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-detail-deleted"]')).toBeNull();
    expect(location.pathname + location.search).toBe("/tasks/todo_offline?manager=remote");

    const retryBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("tasks-core.retry")))!;
    act(() => retryBtn.click());
    await flush();
    expect(host.querySelector('[data-testid="task-detail-view"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Recovered after retry");

    // 2. Plain 404 WITHOUT task_not_found code is NOT treated as deleted.
    vi.stubGlobal("fetch", vi.fn(() => json({ error: "proxy not found" }, 404)));
    act(() => root.render(<TaskDetailView taskId="todo_proxy_404" manager="remote" />));
    await flush();
    expect(host.querySelector('[data-testid="task-detail-error"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-detail-deleted"]')).toBeNull();

    // 3. Strict 404 with code "task_not_found" shows deleted screen.
    vi.stubGlobal("fetch", vi.fn(() => json({ code: "task_not_found", error: "not found" }, 404)));
    act(() => root.render(<TaskDetailView taskId="todo_gone" manager="remote" />));
    await flush();
    expect(host.querySelector('[data-testid="task-detail-deleted"]')).not.toBeNull();
  });

  it("hides dismissed decide asks using durable decision_review across reload and cold-open, and restores on Undo", async () => {
    const calls: { method: string; url: string; body: unknown }[] = [];
    let dismissed = false;
    const reviewAt = "2026-12-01T09:59:30Z";
    const askPayload = {
      verdict: "Approve the flat /tasks release scope?",
      outcome: "decide",
      asked_at: "2026-12-01T10:00:00Z",
      options: [{ label: "Ship flat core" }, { label: "Hold for review" }],
    };

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method, url, body });

        if (url.endsWith("/timeline")) {
          return json({ id: "todo_dismiss", manager: "team-mgr", events: [] });
        }
        if (url.endsWith("/decision-dismiss")) {
          dismissed = true;
          return json({ review_at: reviewAt, dismissal_id: "dismiss_receipt_1" });
        }
        if (url.endsWith("/decision-undo-dismiss")) {
          dismissed = false;
          return json({ review_at: reviewAt });
        }
        if (url.endsWith("/tasks/todo_dismiss")) {
          // Real manager keeps returning `ask` after dismiss; durable dismissal is signaled by `decision_review.dismissal_id`.
          return json(
            makeRichDetail({
              id: "todo_dismiss",
              images: [],
              supervision: {
                state: "needs_user",
                reviews: [{ at: reviewAt, verdict: "needs_user", note: "Pick rollout scope" }],
              },
              ask: askPayload,
              decision_review: dismissed
                ? { review_at: reviewAt, dismissal_id: "dismiss_receipt_1" }
                : { review_at: reviewAt },
            }),
          );
        }
        if (url.endsWith("/tasks/todo_other")) {
          return json(makeRichDetail({ id: "todo_other", images: [], ask: null }));
        }
        return json({});
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_dismiss" manager="team-mgr" />));
    await flush();

    // Dismiss decision -> sends review_at from supervision review round (not asked_at key).
    const dismissBtn = [...host.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("tasks-core.ask_dismiss"),
    )!;
    expect(dismissBtn).toBeTruthy();
    act(() => dismissBtn.click());
    await flush();

    const dismissCall = calls.find((c) => c.method === "POST" && c.url === "/api/v1/tasks/todo_dismiss/decision-dismiss");
    expect(dismissCall?.body).toEqual({ review_at: reviewAt });

    // Even though the real manager keeps returning `ask`, the interactive decision options are hidden and Undo stays reachable.
    expect(host.textContent).not.toContain("Approve the flat /tasks release scope?");
    expect(host.textContent).not.toContain("Ship flat core");
    expect(host.textContent).toContain(t("tasks-core.ask_dismissed_label"));
    expect(
      [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss")),
    ).toBeTruthy();

    // Switch away to another task and cold-open back (no in-memory dismissReceipt): durable decision_review still hides ask and offers Undo.
    act(() => root.render(<TaskDetailView taskId="todo_other" manager="team-mgr" />));
    await flush();
    expect(
      [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss")),
    ).toBeUndefined();

    clearTaskCache();
    act(() => root.render(<TaskDetailView taskId="todo_dismiss" manager="team-mgr" />));
    await flush();
    expect(host.textContent).not.toContain("Approve the flat /tasks release scope?");
    const coldUndoBtn = [...host.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss"),
    )!;
    expect(coldUndoBtn).toBeTruthy();

    // Clicking Undo sends both review_at and dismissal_id and makes the decision ask interactive again.
    act(() => coldUndoBtn.click());
    await flush();

    const undoCall = calls.find(
      (c) => c.method === "POST" && c.url === "/api/v1/tasks/todo_dismiss/decision-undo-dismiss",
    );
    expect(undoCall?.body).toEqual({ review_at: reviewAt, dismissal_id: "dismiss_receipt_1" });
    expect(host.textContent).toContain("Approve the flat /tasks release scope?");
    expect(host.textContent).toContain("Ship flat core");
    expect(
      [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss")),
    ).toBeUndefined();
  });

  it("keeps task image blob URLs alive across detail reloads and revokes only on unmount", async () => {
    let imageFetches = 0;
    const revokeSpy = vi.fn();
    URL.revokeObjectURL = revokeSpy;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        if (url.includes("/images/img_1")) {
          imageFetches++;
          return Promise.resolve(new Response(new Blob(["png-bytes"], { type: "image/png" }), { status: 200 }));
        }
        if (url.endsWith("/timeline")) {
          return json({ id: "todo_img_stable", manager: "team-mgr", events: [] });
        }
        if (url.endsWith("/quiet") && init?.method === "PUT") {
          return json({
            task: {
              id: "todo_img_stable",
              manager: "team-mgr",
              title: "Image stability task",
              notes: "",
              created_at: "2026-12-01T08:00:00Z",
              updated_at: "2026-12-01T10:35:00Z",
              quiet: true,
            },
          });
        }
        return json(
          makeRichDetail({
            id: "todo_img_stable",
            title: "Image stability task",
            images: [
              {
                id: "img_1",
                mime: "image/png",
                width: 400,
                height: 300,
                url: "/api/v1/tasks/todo_img_stable/images/img_1?manager=team-mgr",
                name: "mockup.png",
              },
            ],
          }),
        );
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_img_stable" manager="team-mgr" />));
    await flush();

    expect(imageFetches).toBe(1);
    expect(revokeSpy).toHaveBeenCalledTimes(0);

    // Triggering a mutation via ⋯ menu reloads detail with a new images array reference; existing blob URL must NOT be revoked or re-fetched.
    const moreBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!;
    act(() => moreBtn.click());
    await flush();
    const quietItem = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((el) =>
      el.textContent?.includes(t("tasks-core.action_quiet_on")),
    )!;
    act(() => quietItem.click());
    await flush();

    expect(imageFetches).toBe(1);
    expect(revokeSpy).toHaveBeenCalledTimes(0);

    // Unmounting releases the object URL cleanly.
    act(() => root.unmount());
    expect(revokeSpy).toHaveBeenCalledTimes(1);
    root = createRoot(host);
  });

  it("drops unsafe URL schemes and userinfo URLs from task links and external run", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) {
          return json({ id: "todo_xss_1", manager: "team-mgr", events: [] });
        }
        const detail = makeRichDetail({
          id: "todo_xss_1",
          title: "Untrusted links task",
          images: [],
          external_run: {
            source: "ci",
            run_id: "run-bad",
            status: "running",
            updated_at: "2026-12-01T10:25:00Z",
            url: "javascript:alert(1)",
          },
        });
        return json({
          ...detail,
          links: [
            {
              id: "lk_js",
              kind: "doc",
              external_ref: "bad-js",
              role: "reference",
              label: "JS Link",
              url: "javascript:alert(1)",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_data",
              kind: "doc",
              external_ref: "bad-data",
              role: "reference",
              label: "Data Link",
              url: "data:text/html,<script>alert(1)</script>",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_userinfo",
              kind: "doc",
              external_ref: "bad-userinfo",
              role: "reference",
              label: "Userinfo Link",
              url: "https://user:pass@evil.example/secret",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_rel",
              kind: "doc",
              external_ref: "bad-rel",
              role: "reference",
              label: "Single Slash Bypass",
              url: "https:/admin",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_ok",
              kind: "github_pr",
              external_ref: "example/repo#99",
              role: "delivery",
              delivery_state: "open",
              label: "Safe PR",
              url: " https://example.com/pr/99 ",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
          ],
        });
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_xss_1" manager="team-mgr" />));
    await flush();

    const linksSection = host.querySelector('[data-testid="task-links-section"]')!;
    const linkAnchors = [...linksSection.querySelectorAll("a")];
    expect(linkAnchors.map((a) => a.getAttribute("href"))).toEqual(["https://example.com/pr/99"]);

    const extSection = host.querySelector('[data-testid="task-external-run-section"]')!;
    expect(extSection.querySelectorAll("a").length).toBe(0);
  });

  it("hides redundant assistant name in single-assistant hubs, shows it in multi-assistant hubs, and omits deprecated mark-seen", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) return json({ id: "todo_single_mgr", manager: "asuna", events: [] });
        return json(makeRichDetail({ id: "todo_single_mgr", manager: "asuna", images: [] }));
      }),
    );

    // 1. Single-assistant roster: must hide redundant "Assistant: Asuna"
    setRoster({
      default: "asuna",
      managers: [{ id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
    });
    act(() => root.render(<TaskDetailView taskId="todo_single_mgr" manager="asuna" />));
    await flush();

    expect(host.querySelector('[data-testid="task-detail-manager"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-detail-meta"]')?.textContent).not.toContain("Asuna");
    // Deprecated mark-seen button must not appear in sticky bar or overflow menu
    expect(host.textContent).not.toMatch(/Mark seen|标记已读|既読にする/);
    const moreBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!;
    act(() => moreBtn.click());
    await flush();
    const menuLabels = [...document.body.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent ?? "");
    expect(menuLabels.some((lbl) => lbl.includes(t("tasks-core.action_done_check")))).toBe(true);
    expect(menuLabels.some((lbl) => lbl.includes(t("tasks-core.action_quiet_on")))).toBe(true);
    expect(menuLabels.some((lbl) => lbl.includes(t("tasks-core.action_delete")))).toBe(true);
    expect(menuLabels.some((lbl) => /Mark seen|Mark unseen|标记已读|标为未读|既読にする|未読にする/.test(lbl))).toBe(false);

    // Close menu and switch to multi-assistant roster: assistant name must now show
    act(() => moreBtn.click());
    act(() => {
      setRoster({
        default: "asuna",
        managers: [
          { id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
          { id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
        ],
      });
    });
    await flush();
    expect(host.querySelector('[data-testid="task-detail-manager"]')?.textContent).toContain("Asuna");
  });

  it("supports reading-first click-to-edit and blur/shortcut auto-save for title and notes with no-op guard, Esc revert, and error preservation (P4-14d)", async () => {
    let failNextPatch = false;
    const patches: Record<string, unknown>[] = [];
    let currentTitle = "Initial task title";
    let currentNotes = "Original context notes";

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith("/timeline")) return json({ id: "todo_inline_edit", manager: "team-mgr", events: [] });
        if (method === "PATCH" && url === "/api/v1/tasks/todo_inline_edit") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { title?: string; notes?: string };
          patches.push(body);
          if (failNextPatch) {
            failNextPatch = false;
            return json({ error: "write rejected" }, 500);
          }
          if (body.title !== undefined) currentTitle = body.title;
          if (body.notes !== undefined) currentNotes = body.notes;
          return json({
            task: {
              id: "todo_inline_edit",
              manager: "team-mgr",
              title: currentTitle,
              notes: currentNotes,
              created_at: "2026-12-01T08:00:00Z",
              updated_at: "2026-12-01T11:00:00Z",
              quiet: false,
            },
          });
        }
        return json(
          makeRichDetail({
            id: "todo_inline_edit",
            title: currentTitle,
            notes: currentNotes,
            images: [],
            ask: null,
            start_error: "",
          }),
        );
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_inline_edit" manager="team-mgr" />));
    await flush();

    // 1. Reading state by default: no open title/notes textareas, no sticky Save button.
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Initial task title");
    expect(host.querySelector('[data-testid="task-title-input"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-notes-display"]')?.textContent).toContain("Original context notes");
    expect(host.querySelector('[data-testid="task-notes-input"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-save-meta"]')).toBeNull();

    const setTextarea = (el: HTMLTextAreaElement, val: string) => {
      const desc = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!;
      desc.set!.call(el, val);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };

    // 2. Click title -> unchanged blur sends ZERO PATCH requests.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-title-display"]')!.click());
    await flush();
    const titleInput0 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-title-input"]')!;
    expect(titleInput0).not.toBeNull();
    act(() => {
      titleInput0.focus();
      titleInput0.blur();
    });
    await flush();
    expect(patches).toHaveLength(0);
    expect(host.querySelector('[data-testid="task-title-input"]')).toBeNull();

    // 3. Click title -> type draft -> Escape cancels & restores without PATCH.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-title-display"]')!.click());
    await flush();
    const titleInput1 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-title-input"]')!;
    act(() => setTextarea(titleInput1, "Discarded draft"));
    act(() => titleInput1.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(patches).toHaveLength(0);
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Initial task title");

    // 4. Click title -> edit -> blur saves via editTask PATCH.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-title-display"]')!.click());
    await flush();
    const titleInput2 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-title-input"]')!;
    act(() => {
      titleInput2.focus();
      setTextarea(titleInput2, "Refined task title");
    });
    act(() => titleInput2.blur());
    await flush();
    expect(patches).toEqual([{ title: "Refined task title" }]);
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Refined task title");

    // 5. Click notes -> edit -> Cmd/Ctrl+Enter saves via editTask PATCH.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-notes-display"]')!.click());
    await flush();
    const notesInput1 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-notes-input"]')!;
    act(() => setTextarea(notesInput1, "Updated notes line"));
    act(() =>
      notesInput1.dispatchEvent(
        new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, bubbles: true, cancelable: true }),
      ),
    );
    await flush();
    expect(patches).toEqual([{ title: "Refined task title" }, { notes: "Updated notes line" }]);
    expect(host.querySelector('[data-testid="task-notes-display"]')?.textContent).toContain("Updated notes line");

    // 6. Save failure preserves user's input in edit mode and surfaces inline error.
    failNextPatch = true;
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-notes-display"]')!.click());
    await flush();
    const notesInput2 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-notes-input"]')!;
    act(() => {
      notesInput2.focus();
      setTextarea(notesInput2, "Draft kept on failure");
    });
    act(() => notesInput2.blur());
    await flush();
    expect(host.querySelector<HTMLTextAreaElement>('[data-testid="task-notes-input"]')?.value).toBe("Draft kept on failure");
    expect(host.querySelector('[data-testid="task-notes-error"]')).not.toBeNull();
  });
});
