// @vitest-environment jsdom
// Multi-bucket Task Workspace board & detail context tests (#19908 P4-6).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearTaskCache, taskID, taskManagerID, type TaskDetailsResponse, type TaskSummary } from "../../features/tasks";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { reset } from "../../lib/store";
import { clearWorkspaceCache, fetchWorkspaceBoard } from "./api";
import { TaskWorkspaceBoard } from "./TaskWorkspaceBoard";
import { TaskWorkspaceDetailContext } from "./TaskWorkspaceDetailContext";
import { buildSectionTaskTree } from "./workspace-tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function json(body: unknown, status = 200) {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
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

function setSelectValue(el: HTMLSelectElement, value: string) {
  const desc = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!;
  desc.set!.call(el, value);
  el.dispatchEvent(new Event("change", { bubbles: true }));
}

function setInputValue(el: HTMLInputElement, value: string) {
  const desc = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!;
  desc.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
}

const SAMPLE_TASKS: TaskSummary[] = [
  {
    id: taskID("todo_release"),
    manager: taskManagerID("team-mgr"),
    title: "Prepare release" as never,
    phase: "needs_you",
    wait: { kind: "user", reason: "Approve release notes" as never },
    updated_at: "2026-12-01T10:00:00Z",
  },
  {
    id: taskID("todo_verify"),
    manager: taskManagerID("team-mgr"),
    title: "Verify release" as never,
    phase: "working",
    updated_at: "2026-12-01T11:00:00Z",
  },
  {
    id: taskID("todo_closed"),
    manager: taskManagerID("team-mgr"),
    title: "Shipped change" as never,
    phase: "done",
    updated_at: "2026-11-30T10:00:00Z",
  },
];

const FULL_BOARD = {
  status_groups: [
    {
      key: "needs_you",
      total_count: 1,
      visible_count: 1,
      entries: [
        {
          todo_id: "todo_release",
          child_summary: { total: 2, open: 1, needs_you: 0, working: 1, done: 1 },
        },
      ],
    },
    {
      key: "in_progress",
      total_count: 1,
      visible_count: 1,
      entries: [{ todo_id: "todo_verify", parent_title: "Prepare release", part_of: "todo_release" }],
    },
    {
      key: "done",
      total_count: 1,
      visible_count: 1,
      entries: [{ todo_id: "todo_closed" }],
    },
  ],
  direction_groups: [
    {
      direction_id: "dir_release",
      label: "Release",
      counts: { needs_you: 1, in_progress: 1, pending_review: 0, waiting: 0, done: 1, total: 3 },
      todo_ids: ["todo_release", "todo_verify", "todo_closed"],
    },
  ],
  project_groups: [
    {
      key: "dir_release::repo_web",
      direction_id: "dir_release",
      label: "Web App",
      repositories: [{ repo_id: "repo_web", label: "example/web" }],
      todo_ids: ["todo_release", "todo_closed"],
      counts: { total: 2, open: 1, needs_you: 1 },
    },
    {
      key: "dir_release::repo_api",
      direction_id: "dir_release",
      label: "API",
      repositories: [{ repo_id: "repo_api", label: "example/api" }],
      todo_ids: ["todo_verify"],
      counts: { total: 1, open: 1, needs_you: 0 },
    },
  ],
  pending_decisions: [
    {
      todo_id: "todo_release",
      ask_id: "ask_1",
      asked_at: "2026-12-01T10:00:00Z",
      ask: { verdict: "Ship now?", asked_at: "2026-12-01T10:00:00Z" },
    },
  ],
  sidebar_tree: [],
  counts: {
    needs_you: 1,
    can_wait: 0,
    in_progress: 1,
    pending_review: 0,
    waiting: 0,
    todo: 0,
    someday: 0,
    done: 1,
    cancelled: 0,
    open_total: 2,
  },
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  clearTaskCache();
  clearWorkspaceCache();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  clearTaskCache();
  clearWorkspaceCache();
  vi.unstubAllGlobals();
});

describe("TaskWorkspaceBoard", () => {
  it("requests include_open_children=true by default, renders v2 direction tree with indented parent/child expansion, bottom folded history, and filter popover", async () => {
    const boardRequests: { search: string; manager: string | null }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = new URL(input, "http://hub.example.com");
        const headers = new Headers(init?.headers);
        if (url.pathname === "/api/v1/modules/task-workspace/board") {
          boardRequests.push({ search: url.search, manager: headers.get(MANAGER_HEADER) });
          if (url.searchParams.get("stale") === "true") {
            return json({
              ...FULL_BOARD,
              status_groups: [FULL_BOARD.status_groups[0]],
              counts: { ...FULL_BOARD.counts, in_progress: 0, done: 0, open_total: 1 },
            });
          }
          if (url.searchParams.get("repository") === "repo_api") {
            return json({
              ...FULL_BOARD,
              status_groups: [FULL_BOARD.status_groups[1]],
              counts: { ...FULL_BOARD.counts, needs_you: 0, done: 0, open_total: 1 },
            });
          }
          return json(FULL_BOARD);
        }
        if (url.pathname === "/api/v1/modules/task-workspace/directions") {
          return json({ manager: "team-mgr", directions: [{ id: "dir_release", name: "Release" }] });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") {
          return json({
            manager: "team-mgr",
            repositories: [
              { id: "repo_web", name: "example/web", provider_name: "GitHub" },
              { id: "repo_api", name: "example/api", provider_name: "GitHub" },
            ],
            catalog_revision: 1,
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/write-conflicts") {
          return json({ conflicts: [] });
        }
        return json({});
      }),
    );

    const onSelectTask = vi.fn();
    const onSwitchToBasic = vi.fn();
    act(() =>
      root.render(
        <TaskWorkspaceBoard
          manager="team-mgr"
          detailManager="team-mgr"
          tasks={SAMPLE_TASKS}
          canWrite
          narrow={false}
          refreshTick={0}
          onSelectTask={onSelectTask}
          onSwitchToBasic={onSwitchToBasic}
          onRefresh={vi.fn()}
          detailPane={<div data-testid="detail-slot" />}
        />,
      ),
    );
    await flush();

    // 1. Default unfiltered board request carries include_open_children=true & X-Persona-Manager
    expect(boardRequests[0]).toEqual({ search: "?include_open_children=true", manager: "team-mgr" });

    // 2. Default grouping is "direction": renders Release direction with indented active child under parent
    const dirSection = host.querySelector('[data-testid="tw-direction-section"][data-direction-id="dir_release"]')!;
    expect(dirSection).not.toBeNull();
    expect(dirSection.querySelector('[data-testid="tw-direction-open-count"]')?.textContent).toBe("2");
    expect(dirSection.querySelector('[data-testid="tw-direction-done-count"]')?.textContent).toContain("1");
    expect(dirSection.querySelector('[data-testid="tw-tree-children"][data-parent-id="todo_release"]')).not.toBeNull();
    expect(
      dirSection.querySelector('[data-testid="tw-tree-children"][data-parent-id="todo_release"] [data-tw-task="todo_verify"]'),
    ).not.toBeNull();
    // Parent progress badge shows compact done/total (no dead "+N folded" pill)
    expect(dirSection.querySelector('[data-tw-task="todo_release"] [data-testid="tw-child-progress"]')?.textContent).toBe("1/2");

    // Collapsing & re-expanding parent subtasks in place without selecting the parent
    const parentToggle = dirSection.querySelector<HTMLButtonElement>('[data-testid="tw-parent-toggle"][data-parent-id="todo_release"]')!;
    expect(parentToggle.getAttribute("aria-expanded")).toBe("true");
    act(() => parentToggle.click());
    await flush();
    expect(parentToggle.getAttribute("aria-expanded")).toBe("false");
    expect(dirSection.querySelector('[data-tw-task="todo_verify"]')).toBeNull();
    expect(onSelectTask).not.toHaveBeenCalled();

    act(() => parentToggle.click());
    await flush();
    expect(dirSection.querySelector('[data-tw-task="todo_verify"]')).not.toBeNull();

    // Clicking an indented active subtask opens it in TaskDetailView
    act(() => host.querySelector<HTMLButtonElement>('[data-tw-task="todo_verify"] .tw-task-row-hit')!.click());
    expect(onSelectTask).toHaveBeenCalledWith("todo_verify", "team-mgr");

    // 3. Closed tasks are folded at the bottom by default; clicking ✓ Done N expands Completed fold
    expect(host.querySelector('[data-tw-task="todo_closed"]')).toBeNull();
    expect(host.querySelector('[data-testid="tw-done-fold"]')?.getAttribute("aria-expanded")).toBe("false");
    act(() => dirSection.querySelector<HTMLButtonElement>('[data-testid="tw-direction-done-count"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="tw-done-fold"]')?.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('[data-tw-task="todo_closed"]')).not.toBeNull();

    // 4. Compact filter popover handles repository, stale, stale_hours, and reset
    expect(host.querySelector('[data-testid="tw-filter-popover"]')).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-filter-trigger"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="tw-filter-popover"]')).not.toBeNull();

    act(() => setSelectValue(host.querySelector<HTMLSelectElement>('[data-testid="tw-filter-repository"]')!, "repo_api"));
    await flush();
    expect(boardRequests.at(-1)?.search).toBe("?repository=repo_api&include_open_children=true");
    expect(host.querySelector('[data-tw-task="todo_verify"]')).not.toBeNull();
    expect(host.querySelector('[data-tw-task="todo_release"]')).toBeNull();
    expect(host.querySelector('[data-testid="tw-active-repo-chip"]')).not.toBeNull();

    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-filter-stale"]')!.click());
    await flush();
    expect(boardRequests.at(-1)?.search).toBe("?repository=repo_api&include_open_children=true&stale=true&stale_hours=72");

    act(() => setInputValue(host.querySelector<HTMLInputElement>('[data-testid="tw-stale-hours"]')!, "24"));
    await flush();
    expect(boardRequests.at(-1)?.search).toBe("?repository=repo_api&include_open_children=true&stale=true&stale_hours=24");

    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-filter-reset"]')!.click());
    await flush();
    expect(boardRequests.at(-1)?.search).toBe("?include_open_children=true");
    expect(host.querySelector('[data-testid="tw-active-filters"]')).toBeNull();
  });

  it("supports grouping switch (Direction / Status / Project), Uncategorized at bottom, search with ancestor context, zero-noise All workspace entry, and cancelled fold (P4-14c)", async () => {
    const RICH_TASKS: TaskSummary[] = [
      { id: taskID("t_parent"), manager: taskManagerID("team-mgr"), title: "Design System Audit" as never, phase: "working", updated_at: "2026-12-01T10:00:00Z" },
      { id: taskID("t_child"), manager: taskManagerID("team-mgr"), title: "Fix dark contrast tokens" as never, phase: "working", updated_at: "2026-12-01T11:00:00Z" },
      { id: taskID("t_uncat"), manager: taskManagerID("team-mgr"), title: "Triage miscellaneous note" as never, phase: "idle", updated_at: "2026-12-01T09:00:00Z" },
      { id: taskID("t_done"), manager: taskManagerID("team-mgr"), title: "Ship icon audit" as never, phase: "done", updated_at: "2026-11-29T10:00:00Z" },
      { id: taskID("t_cancel"), manager: taskManagerID("team-mgr"), title: "Legacy prototype" as never, phase: "cancelled", updated_at: "2026-11-28T10:00:00Z" },
    ];

    const ZERO_NOISE_BOARD = {
      status_groups: [
        {
          key: "in_progress",
          total_count: 2,
          visible_count: 2,
          entries: [
            { todo_id: "t_parent", child_summary: { total: 3, open: 1, needs_you: 0, working: 1, done: 2 } },
            { todo_id: "t_child", part_of: "t_parent", parent_title: "Design System Audit" },
          ],
        },
        { key: "todo", total_count: 1, visible_count: 1, entries: [{ todo_id: "t_uncat" }] },
        { key: "done", total_count: 2, visible_count: 1, entries: [{ todo_id: "t_done" }] },
        { key: "cancelled", total_count: 1, visible_count: 1, entries: [{ todo_id: "t_cancel" }] },
      ],
      direction_groups: [
        {
          direction_id: "",
          label: "",
          counts: { needs_you: 0, in_progress: 0, pending_review: 0, waiting: 0, done: 0, total: 1 },
          todo_ids: ["t_uncat"],
        },
        {
          direction_id: "dir_ui",
          label: "Design System",
          counts: { needs_you: 0, in_progress: 2, pending_review: 0, waiting: 0, done: 2, total: 5 },
          todo_ids: ["t_parent", "t_child", "t_done", "t_cancel"],
        },
      ],
      project_groups: [
        {
          key: "dir_ui::repo_web",
          direction_id: "dir_ui",
          label: "Web Client",
          repositories: [{ repo_id: "repo_web", label: "example/web" }],
          todo_ids: ["t_parent", "t_child"],
          counts: { total: 2, open: 2, needs_you: 0 },
        },
      ],
      pending_decisions: [],
      sidebar_tree: [],
      counts: {
        needs_you: 0,
        can_wait: 0,
        in_progress: 2,
        pending_review: 0,
        waiting: 0,
        todo: 1,
        someday: 0,
        done: 2,
        cancelled: 1,
        open_total: 3,
      },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = new URL(input, "http://hub.example.com");
        if (url.pathname === "/api/v1/modules/task-workspace/board") return json(ZERO_NOISE_BOARD);
        if (url.pathname === "/api/v1/modules/task-workspace/directions") {
          return json({ directions: [{ id: "dir_ui", name: "Design System" }] });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") return json({ repositories: [] });
        if (url.pathname === "/api/v1/modules/task-workspace/write-conflicts") return json({ conflicts: [] });
        return json({});
      }),
    );

    act(() =>
      root.render(
        <TaskWorkspaceBoard
          manager="team-mgr"
          detailManager="team-mgr"
          tasks={RICH_TASKS}
          canWrite
          narrow={false}
          refreshTick={0}
          onSelectTask={vi.fn()}
          onSwitchToBasic={vi.fn()}
          onRefresh={vi.fn()}
          detailPane={<div data-testid="detail-slot" />}
        />,
      ),
    );
    await flush();

    // 1. Zero visual noise when decisions === 0 and conflicts === 0
    expect(host.querySelector('[data-testid="tw-all-decisions-badge"]')).toBeNull();
    expect(host.querySelector('[data-testid="tw-all-conflicts-badge"]')).toBeNull();

    // 2. Uncategorized direction is ALWAYS placed at the bottom (after named directions)
    const dirSections = [...host.querySelectorAll('[data-testid="tw-direction-section"]')];
    expect(dirSections.map((el) => el.getAttribute("data-uncategorized"))).toEqual(["false", "true"]);

    // 3. Cancelled fold sits at the bottom and starts collapsed; expanding reveals cancelled task
    expect(host.querySelector('[data-tw-task="t_cancel"]')).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-cancelled-fold"]')!.click());
    await flush();
    expect(host.querySelector('[data-tw-task="t_cancel"]')).not.toBeNull();

    // 4. Search preserves parent ancestor when child matches
    const searchInput = host.querySelector<HTMLInputElement>('[data-testid="tw-toolbar"] input')!;
    act(() => setInputValue(searchInput, "contrast"));
    await flush();
    expect(host.querySelector('[data-tw-task="t_parent"]')).not.toBeNull();
    expect(host.querySelector('[data-tw-task="t_child"]')).not.toBeNull();
    expect(host.querySelector('[data-tw-task="t_uncat"]')).toBeNull();
    act(() => setInputValue(searchInput, ""));
    await flush();

    // 5. Switch grouping to Status -> open status buckets appear; closed stay in bottom history fold
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-grouping-trigger"]')!.click());
    await flush();
    const statusMenuItem = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')].find((el) =>
      el.textContent?.includes("Status") || el.textContent?.includes("状态"),
    )!;
    expect(statusMenuItem).not.toBeNull();
    act(() => statusMenuItem.click());
    await flush();
    expect(host.querySelector('[data-tw-bucket="in_progress"]')).not.toBeNull();
    expect(host.querySelector('[data-tw-bucket="todo"]')).not.toBeNull();
    expect(host.querySelector('[data-tw-bucket="done"]')).toBeNull();

    // 6. Switch grouping to Project -> project sections render with in-place parent/child tree
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-grouping-trigger"]')!.click());
    await flush();
    const projectMenuItem = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')].find((el) =>
      el.textContent?.includes("Project") || el.textContent?.includes("项目"),
    )!;
    act(() => projectMenuItem.click());
    await flush();
    expect(host.querySelector('[data-testid="tw-project-section"][data-project-key="dir_ui::repo_web"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tw-tree-children"][data-parent-id="t_parent"]')).not.toBeNull();
  });

  it("allows fetchWorkspaceBoard to opt out of include_open_children and guards buildSectionTaskTree against cycles", async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        urls.push(new URL(input, "http://hub.example.com").search);
        return json(FULL_BOARD);
      }),
    );

    await fetchWorkspaceBoard({ manager: "team-mgr" });
    await fetchWorkspaceBoard({ manager: "team-mgr", includeOpenChildren: false });
    expect(urls).toEqual(["?include_open_children=true", ""]);

    // Cycle safety in buildSectionTaskTree: neither task disappears
    const tree = buildSectionTaskTree([
      {
        id: "a",
        bucket: "in_progress",
        isClosed: false,
        entry: { todo_id: "a" as never, part_of: "b" as never },
        title: "A",
        waitReason: "",
        hasPendingDecision: false,
        repos: [],
      },
      {
        id: "b",
        bucket: "in_progress",
        isClosed: false,
        entry: { todo_id: "b" as never, part_of: "a" as never },
        title: "B",
        waitReason: "",
        hasPendingDecision: false,
        repos: [],
      },
    ]);
    const collectedIds: string[] = [];
    const walk = (nodes: typeof tree) => {
      for (const n of nodes) {
        collectedIds.push(n.task.id);
        walk(n.children);
      }
    };
    walk(tree);
    expect(collectedIds.sort()).toEqual(["a", "b"]);
  });

  it("degrades gracefully on 404 (module unavailable) and 503 (manager offline) with flat-list fallback", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = new URL(input, "http://hub.example.com");
        if (url.pathname === "/api/v1/modules/task-workspace/board") {
          return json({ error: "not found" }, 404);
        }
        return json({ error: "not found" }, 404);
      }),
    );

    const onSwitchToBasic = vi.fn();
    act(() =>
      root.render(
        <TaskWorkspaceBoard
          manager="team-mgr"
          detailManager="team-mgr"
          tasks={SAMPLE_TASKS}
          canWrite
          narrow={false}
          refreshTick={0}
          onSelectTask={vi.fn()}
          onSwitchToBasic={onSwitchToBasic}
          onRefresh={vi.fn()}
          detailPane={<div />}
        />,
      ),
    );
    await flush();
    expect(host.querySelector('[data-testid="tw-unavailable"]')).not.toBeNull();
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-unavailable"] button')!.click());
    expect(onSwitchToBasic).toHaveBeenCalledTimes(1);

    // 503 offline
    vi.stubGlobal(
      "fetch",
      vi.fn(() => json({ error: "offline", code: "assistant_offline" }, 503)),
    );
    act(() =>
      root.render(
        <TaskWorkspaceBoard
          manager="team-mgr"
          detailManager="team-mgr"
          tasks={SAMPLE_TASKS}
          canWrite
          narrow={false}
          refreshTick={1}
          onSelectTask={vi.fn()}
          onSwitchToBasic={onSwitchToBasic}
          onRefresh={vi.fn()}
          detailPane={<div />}
        />,
      ),
    );
    await flush();
    expect(host.querySelector('[data-testid="tw-error"]')).not.toBeNull();
  });
});

describe("TaskWorkspaceDetailContext", () => {
  it("renders direction, repositories, delivery links, clickable hierarchy links, and P4-7 anchor", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = new URL(input, "http://hub.example.com");
        if (url.pathname === "/api/v1/modules/task-workspace/board") return json(FULL_BOARD);
        if (url.pathname === "/api/v1/modules/task-workspace/directions") {
          return json({ manager: "team-mgr", directions: [{ id: "dir_release", name: "Release" }] });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") {
          return json({
            manager: "team-mgr",
            repositories: [
              { id: "repo_api", name: "example/api", provider_name: "GitHub", url: "https://github.com/example/api" },
            ],
            catalog_revision: 1,
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/hierarchy/todo_verify") {
          return json({ task_id: "todo_verify", part_of: "todo_release", children: ["todo_sub_1"] });
        }
        return json({});
      }),
    );

    const detail: TaskDetailsResponse = {
      task: {
        id: taskID("todo_verify"),
        manager: taskManagerID("team-mgr"),
        title: "Verify release" as never,
        notes: "",
        phase: "working",
        created_at: "2026-12-01T08:00:00Z",
        updated_at: "2026-12-01T11:00:00Z",
        done_at: null,
        quiet: false,
        agents: [],
      },
      criteria: [],
      rounds: [],
      decisions: [],
      links: [
        {
          id: "lk_1",
          kind: "github_pr",
          external_ref: "example/api#42",
          role: "delivery",
          delivery_state: "open",
          label: "PR #42",
          url: "https://github.com/example/api/pull/42",
          created_at: "2026-12-01T09:00:00Z",
          updated_at: "2026-12-01T09:00:00Z",
        },
      ],
    };

    const onOpenTask = vi.fn();
    act(() =>
      root.render(
        <TaskWorkspaceDetailContext
          taskId="todo_verify"
          manager="team-mgr"
          detail={detail}
          canWrite
          onOpenTask={onOpenTask}
          onMutated={vi.fn()}
        />,
      ),
    );
    await flush();

    const card = host.querySelector('[data-testid="task-workspace-detail-context"]')!;
    expect(card).not.toBeNull();
    expect(card.getAttribute("data-workspace-detail-anchor")).toBe("p4-7");
    expect(host.querySelector('[data-testid="tw-detail-direction"]')?.textContent).toContain("Release");
    expect(host.querySelector('[data-testid="tw-detail-repos"]')?.textContent).toContain("example/api");
    expect(host.querySelector('[data-testid="tw-detail-delivery"]')?.textContent).toContain("PR #42");

    // Clicking parent and child navigates via Core onOpenTask
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-detail-parent"] button')!.click());
    expect(onOpenTask).toHaveBeenCalledWith("todo_release", "team-mgr");

    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-detail-children"] button')!.click());
    expect(onOpenTask).toHaveBeenCalledWith("todo_sub_1", "team-mgr");
  });

  it("renders non-link chips instead of anchors for unsafe repository and delivery URLs", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = new URL(input, "http://hub.example.com");
        if (url.pathname === "/api/v1/modules/task-workspace/board") {
          return json({
            ...FULL_BOARD,
            project_groups: [
              {
                key: "dir_release::mixed",
                direction_id: "dir_release",
                label: "Mixed Repos",
                repositories: [
                  { repo_id: "repo_bad_js", label: "bad/js" },
                  { repo_id: "repo_bad_userinfo", label: "bad/userinfo" },
                  { repo_id: "repo_ok", label: "example/safe" },
                ],
                todo_ids: ["todo_verify"],
                counts: { total: 1, open: 1, needs_you: 0 },
              },
            ],
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/directions") {
          return json({ manager: "team-mgr", directions: [{ id: "dir_release", name: "Release" }] });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") {
          return json({
            manager: "team-mgr",
            repositories: [
              { id: "repo_bad_js", name: "bad/js", url: "javascript:alert(1)" },
              { id: "repo_bad_userinfo", name: "bad/userinfo", url: "https://user:pass@evil.example/repo" },
              { id: "repo_ok", name: "example/safe", url: " https://github.com/example/safe " },
            ],
            catalog_revision: 1,
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/hierarchy/todo_verify") {
          return json({ task_id: "todo_verify", part_of: "", children: [] });
        }
        return json({});
      }),
    );

    const detail: TaskDetailsResponse = {
      task: {
        id: taskID("todo_verify"),
        manager: taskManagerID("team-mgr"),
        title: "Verify release" as never,
        notes: "",
        phase: "working",
        created_at: "2026-12-01T08:00:00Z",
        updated_at: "2026-12-01T11:00:00Z",
        done_at: null,
        quiet: false,
        agents: [],
      },
      criteria: [],
      rounds: [],
      decisions: [],
      links: [
        {
          id: "lk_bad_js",
          kind: "github_pr",
          external_ref: "bad#1",
          role: "delivery",
          label: "Bad JS PR",
          url: "javascript:alert(1)",
          created_at: "2026-12-01T09:00:00Z",
          updated_at: "2026-12-01T09:00:00Z",
        },
        {
          id: "lk_bad_rel",
          kind: "github_pr",
          external_ref: "bad#2",
          role: "delivery",
          label: "Single Slash PR",
          url: "https:/admin",
          created_at: "2026-12-01T09:00:00Z",
          updated_at: "2026-12-01T09:00:00Z",
        },
        {
          id: "lk_safe",
          kind: "github_pr",
          external_ref: "example/safe#42",
          role: "delivery",
          label: "Safe PR #42",
          url: " https://github.com/example/safe/pull/42 ",
          created_at: "2026-12-01T09:00:00Z",
          updated_at: "2026-12-01T09:00:00Z",
        },
      ],
    };

    act(() =>
      root.render(
        <TaskWorkspaceDetailContext
          taskId="todo_verify"
          manager="team-mgr"
          detail={detail}
          canWrite
          onOpenTask={vi.fn()}
          onMutated={vi.fn()}
        />,
      ),
    );
    await flush();

    const reposEl = host.querySelector('[data-testid="tw-detail-repos"]')!;
    expect(reposEl.textContent).toContain("bad/js");
    expect(reposEl.textContent).toContain("bad/userinfo");
    expect([...reposEl.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual([
      "https://github.com/example/safe",
    ]);

    const deliveryEl = host.querySelector('[data-testid="tw-detail-delivery"]')!;
    expect(deliveryEl.textContent).toContain("Bad JS PR");
    expect(deliveryEl.textContent).toContain("Single Slash PR");
    expect([...deliveryEl.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual([
      "https://github.com/example/safe/pull/42",
    ]);
  });

  it("renders dual-mode right workspace canvas, moves 5 governance tabs out of left rail, and filters all tabs by direction scope (P4-14b)", async () => {
    const TWO_DIR_BOARD = {
      status_groups: [
        { key: "needs_you", total_count: 2, visible_count: 2, entries: [{ todo_id: "todo_rel_1" }, { todo_id: "todo_ui_1" }] },
        { key: "in_progress", total_count: 2, visible_count: 2, entries: [{ todo_id: "todo_rel_2" }, { todo_id: "todo_ui_2" }] },
      ],
      direction_groups: [
        {
          direction_id: "dir_release",
          label: "Release",
          counts: { needs_you: 1, in_progress: 1, pending_review: 0, waiting: 0, done: 0, total: 2 },
          todo_ids: ["todo_rel_1", "todo_rel_2"],
        },
        {
          direction_id: "dir_ui",
          label: "Design System",
          counts: { needs_you: 1, in_progress: 1, pending_review: 0, waiting: 0, done: 0, total: 2 },
          todo_ids: ["todo_ui_1", "todo_ui_2"],
        },
      ],
      project_groups: [],
      pending_decisions: [
        { todo_id: "todo_rel_1", ask_id: "a1", asked_at: "2026-12-01T10:00:00Z", ask: { verdict: "Ship release?", asked_at: "2026-12-01T10:00:00Z" } },
        { todo_id: "todo_ui_1", ask_id: "a2", asked_at: "2026-12-01T10:05:00Z", ask: { verdict: "Approve token?", asked_at: "2026-12-01T10:05:00Z" } },
      ],
      sidebar_tree: [],
      counts: { needs_you: 2, can_wait: 0, in_progress: 2, pending_review: 0, waiting: 0, todo: 0, someday: 0, done: 0, cancelled: 0, open_total: 4 },
    };

    const TWO_DIR_TASKS: TaskSummary[] = [
      { id: taskID("todo_rel_1"), manager: taskManagerID("team-mgr"), title: "Ship v1.4" as never, phase: "needs_you", updated_at: "2026-12-01T10:00:00Z" },
      { id: taskID("todo_rel_2"), manager: taskManagerID("team-mgr"), title: "Verify changelog" as never, phase: "working", updated_at: "2026-12-01T10:01:00Z" },
      { id: taskID("todo_ui_1"), manager: taskManagerID("team-mgr"), title: "Polish detail header" as never, phase: "needs_you", updated_at: "2026-12-01T10:02:00Z" },
      { id: taskID("todo_ui_2"), manager: taskManagerID("team-mgr"), title: "Audit dark contrast" as never, phase: "working", updated_at: "2026-12-01T10:03:00Z" },
    ];

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = new URL(input, "http://hub.example.com");
        if (url.pathname === "/api/v1/modules/task-workspace/board") {
          const dir = url.searchParams.get("direction");
          if (dir === "dir_release") {
            return json({
              ...TWO_DIR_BOARD,
              status_groups: [
                { key: "needs_you", total_count: 1, visible_count: 1, entries: [{ todo_id: "todo_rel_1" }] },
                { key: "in_progress", total_count: 1, visible_count: 1, entries: [{ todo_id: "todo_rel_2" }] },
              ],
              pending_decisions: [TWO_DIR_BOARD.pending_decisions[0]],
              counts: { ...TWO_DIR_BOARD.counts, needs_you: 1, in_progress: 1, open_total: 2 },
            });
          }
          return json(TWO_DIR_BOARD);
        }
        if (url.pathname === "/api/v1/modules/task-workspace/directions") {
          return json({
            directions: [
              { id: "dir_release", name: "Release" },
              { id: "dir_ui", name: "Design System" },
            ],
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") return json({ repositories: [] });
        if (url.pathname === "/api/v1/modules/task-workspace/write-conflicts") {
          return json({
            conflicts: [
              { task_a: "todo_rel_1", task_b: "todo_rel_2", repo_key: "example/release", layer: "static", action: "serialize" },
              { task_a: "todo_ui_1", task_b: "todo_ui_2", repo_key: "example/ui", layer: "runtime", action: "serialize" },
            ],
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/decisions/groups") {
          return json({
            total_pending: 2,
            groups: [
              {
                key: "g1",
                cause_kind: "singleton",
                label: "Release",
                count: 1,
                items: [{ task_id: "todo_rel_1", ask_id: "a1", asked_at: "2026-12-01T10:00:00Z", ask: { verdict: "Ship release?", asked_at: "2026-12-01T10:00:00Z" } }],
              },
              {
                key: "g2",
                cause_kind: "singleton",
                label: "UI",
                count: 1,
                items: [{ task_id: "todo_ui_1", ask_id: "a2", asked_at: "2026-12-01T10:05:00Z", ask: { verdict: "Approve token?", asked_at: "2026-12-01T10:05:00Z" } }],
              },
            ],
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/mergetrain") {
          return json({
            repos: [
              {
                repo_key: "example/release",
                head: { todo_id: "todo_rel_1", pr_number: 101, state: "active", policy: "auto_merge", approved: true, position: 1, conflicts: false },
                queue: [],
              },
              {
                repo_key: "example/ui",
                head: { todo_id: "todo_ui_1", pr_number: 202, state: "queued", policy: "human_review_required", approved: false, position: 1, conflicts: false },
                queue: [],
              },
            ],
            by_todo: {},
          });
        }
        return json({});
      }),
    );

    act(() =>
      root.render(
        <TaskWorkspaceBoard
          manager="team-mgr"
          detailManager="team-mgr"
          tasks={TWO_DIR_TASKS}
          canWrite
          narrow={false}
          refreshTick={0}
          onSelectTask={vi.fn()}
          onSwitchToBasic={vi.fn()}
          onRefresh={vi.fn()}
          detailPane={<div data-testid="detail-slot">Detail view</div>}
        />,
      ),
    );
    await flush();

    // 1. Default (!selectedId): right pane renders Workspace Canvas (NOT detail placeholder); left pane has NO 5-tab cockpit bar
    const leftPane = host.querySelector(".tw-board-pane")!;
    const rightCanvas = host.querySelector('[data-testid="tw-workspace-canvas"]')!;
    expect(rightCanvas).not.toBeNull();
    expect(leftPane.querySelector('[data-testid="tw-cockpit-bar"]')).toBeNull();
    expect(rightCanvas.querySelector('[data-testid="tw-cockpit-bar"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="detail-slot"]')).toBeNull();
    // Global counts show 2 pending decisions and 2 write conflicts — AND light up restrained badges beside "All workspace"
    expect(host.querySelector('[data-testid="tw-tab-decisions-count"]')?.textContent).toBe("2");
    expect(host.querySelector('[data-testid="tw-tab-conflicts-count"]')?.textContent).toBe("2");
    expect(host.querySelector('[data-testid="tw-all-decisions-badge"]')?.textContent).toContain("2");
    expect(host.querySelector('[data-testid="tw-all-conflicts-badge"]')?.textContent).toContain("2");

    // 2. Click Direction row title "Release" -> canvas switches to direction scope and filters ALL tabs automatically,
    //    while keeping BOTH directions visible in the left direction tree!
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-scope-dir-dir_release"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="tw-canvas-title"]')?.textContent).toBe("Release");
    expect(host.querySelector('[data-testid="tw-tab-decisions-count"]')?.textContent).toBe("1");
    expect(host.querySelector('[data-testid="tw-tab-conflicts-count"]')?.textContent).toBe("1");
    expect(host.querySelectorAll('[data-testid="tw-direction-section"]').length).toBe(2);

    // Direction chevron toggles folding independently without losing right canvas scope
    const dirToggle = host.querySelector<HTMLButtonElement>('[data-testid="tw-direction-toggle"][data-direction-id="dir_release"]')!;
    act(() => dirToggle.click());
    await flush();
    expect(dirToggle.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('[data-testid="tw-canvas-title"]')?.textContent).toBe("Release");
    act(() => dirToggle.click());
    await flush();

    // Decisions tab shows only todo_rel_1
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-tab-decisions"]')!.click());
    await flush();
    expect([...host.querySelectorAll('[data-testid="tw-decision-item"]')].map((el) => el.getAttribute("data-task-id"))).toEqual([
      "todo_rel_1",
    ]);

    // Conflicts tab shows only example/release conflict
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-tab-conflicts"]')!.click());
    await flush();
    const conflictCards = host.querySelectorAll('[data-testid="tw-conflict-card"]');
    expect(conflictCards.length).toBe(1);
    expect(conflictCards[0]?.textContent).toContain("example/release");

    // Merge train tab shows only example/release PR #101
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-tab-mergetrain"]')!.click());
    await flush();
    expect(host.querySelectorAll('[data-testid="tw-mergetrain-repo"]').length).toBe(1);
    expect(host.textContent).toContain("PR #101");
    expect(host.textContent).not.toContain("PR #202");

    // 3. Selecting a specific task switches right pane to Specific Task Mode (detailPane)
    act(() =>
      root.render(
        <TaskWorkspaceBoard
          selectedId="todo_rel_1"
          manager="team-mgr"
          detailManager="team-mgr"
          tasks={TWO_DIR_TASKS}
          canWrite
          narrow={false}
          refreshTick={0}
          onSelectTask={vi.fn()}
          onSwitchToBasic={vi.fn()}
          onRefresh={vi.fn()}
          detailPane={<div data-testid="detail-slot">Detail view</div>}
        />,
      ),
    );
    await flush();
    expect(host.querySelector('[data-testid="detail-slot"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tw-workspace-canvas"]')).toBeNull();
    // Clicking "All workspace" while viewing a task navigates cleanly back to /tasks
    history.replaceState(null, "", "/tasks/todo_rel_1");
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-scope-all"]')!.click());
    expect(location.pathname).toBe("/tasks");
  });

  it("consumes P4-14a hierarchy child_items & parent with zero N+1 hydration and obeys todos_v2 done-children collapse thresholds", async () => {
    const hydratedTaskFetches: string[] = [];
    const buildChildren = (openCount: number, doneCount: number): TaskSummary[] => {
      const items: TaskSummary[] = [];
      for (let i = 1; i <= openCount; i++) {
        items.push({
          id: taskID(`todo_open_${i}`),
          manager: taskManagerID("team-mgr"),
          title: `Active subtask ${i}` as never,
          phase: i === 1 ? "needs_you" : "working",
          updated_at: "2026-12-01T11:00:00Z",
        });
      }
      for (let i = 1; i <= doneCount; i++) {
        items.push({
          id: taskID(`todo_done_${i}`),
          manager: taskManagerID("team-mgr"),
          title: `Finished subtask ${i}` as never,
          phase: i % 5 === 0 ? "cancelled" : "done",
          updated_at: "2026-11-28T09:00:00Z",
        });
      }
      return items;
    };

    const cases: Record<string, { open: number; done: number }> = {
      todo_many: { open: 2, done: 75 },
      todo_done_3: { open: 0, done: 3 },
      todo_done_4: { open: 0, done: 4 },
      todo_mixed_small: { open: 1, done: 2 },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = new URL(input, "http://hub.example.com");
        if (url.pathname.startsWith("/api/v1/tasks/")) {
          hydratedTaskFetches.push(url.pathname);
          return json({});
        }
        if (url.pathname === "/api/v1/modules/task-workspace/board") return json(FULL_BOARD);
        if (url.pathname === "/api/v1/modules/task-workspace/directions") return json({ directions: [] });
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") return json({ repositories: [] });
        const match = /^\/api\/v1\/modules\/task-workspace\/hierarchy\/(.+)$/.exec(url.pathname);
        if (match) {
          const spec = cases[match[1]!];
          if (spec) {
            const items = buildChildren(spec.open, spec.done);
            return json({
              task_id: match[1],
              part_of: "todo_parent_1",
              parent: {
                id: "todo_parent_1",
                manager: "team-mgr",
                title: "Parent Epic",
                phase: "working",
                updated_at: "2026-12-01T08:00:00Z",
              },
              children: items.map((c) => c.id),
              child_items: items,
            });
          }
        }
        return json({});
      }),
    );

    const makeDetail = (id: string): TaskDetailsResponse => ({
      task: {
        id: taskID(id),
        manager: taskManagerID("team-mgr"),
        title: `Task ${id}` as never,
        notes: "",
        phase: "working",
        created_at: "2026-12-01T08:00:00Z",
        updated_at: "2026-12-01T11:00:00Z",
        done_at: null,
        quiet: false,
        agents: [],
      },
      criteria: [],
      rounds: [],
      decisions: [],
      links: [],
    });

    // Case 1: 2 open + 75 done -> renders 2 open rows, folds 75 done behind toggle, ZERO N+1 task fetches!
    act(() =>
      root.render(
        <TaskWorkspaceDetailContext
          taskId="todo_many"
          manager="team-mgr"
          detail={makeDetail("todo_many")}
          canWrite
          onOpenTask={vi.fn()}
          onMutated={vi.fn()}
        />,
      ),
    );
    await flush();

    expect(hydratedTaskFetches).toEqual([]);
    expect(host.querySelector('[data-testid="tw-detail-parent"]')?.textContent).toContain("Parent Epic");
    expect(host.querySelectorAll('[data-testid="tw-detail-subtask-row"][data-terminal="false"]').length).toBe(2);
    expect(host.querySelector('[data-testid="tw-detail-children-done-list"]')).toBeNull();
    const doneToggle = host.querySelector<HTMLButtonElement>('[data-testid="tw-detail-children-done-toggle"]')!;
    expect(doneToggle).not.toBeNull();
    expect(doneToggle.getAttribute("aria-expanded")).toBe("false");
    expect(doneToggle.textContent).toContain("75");

    // Clicking toggle expands all 75 completed rows without any N+1 fetch
    act(() => doneToggle.click());
    await flush();
    expect(host.querySelectorAll('[data-testid="tw-detail-subtask-row"][data-terminal="true"]').length).toBe(75);
    expect(hydratedTaskFetches).toEqual([]);

    // Case 2: 0 open + 3 done -> expanded by default (todos_v2 rule: open === 0 && done <= 3)
    act(() =>
      root.render(
        <TaskWorkspaceDetailContext
          taskId="todo_done_3"
          manager="team-mgr"
          detail={makeDetail("todo_done_3")}
          canWrite
          onOpenTask={vi.fn()}
          onMutated={vi.fn()}
        />,
      ),
    );
    await flush();
    expect(host.querySelector('[data-testid="tw-detail-children-done-toggle"]')?.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelectorAll('[data-testid="tw-detail-subtask-row"][data-terminal="true"]').length).toBe(3);

    // Case 3: 0 open + 4 done -> collapsed by default (done > 3)
    act(() =>
      root.render(
        <TaskWorkspaceDetailContext
          taskId="todo_done_4"
          manager="team-mgr"
          detail={makeDetail("todo_done_4")}
          canWrite
          onOpenTask={vi.fn()}
          onMutated={vi.fn()}
        />,
      ),
    );
    await flush();
    expect(host.querySelector('[data-testid="tw-detail-children-done-toggle"]')?.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('[data-testid="tw-detail-children-done-list"]')).toBeNull();

    // Case 4: 1 open + 2 done -> done collapsed by default (open > 0)
    act(() =>
      root.render(
        <TaskWorkspaceDetailContext
          taskId="todo_mixed_small"
          manager="team-mgr"
          detail={makeDetail("todo_mixed_small")}
          canWrite
          onOpenTask={vi.fn()}
          onMutated={vi.fn()}
        />,
      ),
    );
    await flush();
    expect(host.querySelectorAll('[data-testid="tw-detail-subtask-row"][data-terminal="false"]').length).toBe(1);
    expect(host.querySelector('[data-testid="tw-detail-children-done-toggle"]')?.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('[data-testid="tw-detail-children-done-list"]')).toBeNull();
    expect(hydratedTaskFetches).toEqual([]);
  });

  it("renders Global Workspace Direction Kanban with cross-column direction drag/rollback, inline column quick-create, slide-over quick-peek drawer, and hides board in single-direction scope (P4-14d)", async () => {
    let failNextReorganize = false;
    const reorganizeCalls: { ids: string[]; direction_id?: string }[] = [];
    const createCalls: { title: string }[] = [];
    let nextNewId = 1;

    const KANBAN_TASKS: TaskSummary[] = [
      { id: taskID("todo_a1"), manager: taskManagerID("team-mgr"), title: "Ship release checklist" as never, phase: "needs_you", updated_at: "2026-12-01T10:00:00Z" },
      { id: taskID("todo_b1"), manager: taskManagerID("team-mgr"), title: "Audit focus rings" as never, phase: "working", updated_at: "2026-12-01T10:05:00Z" },
      { id: taskID("todo_u1"), manager: taskManagerID("team-mgr"), title: "Triage loose task" as never, phase: "idle", updated_at: "2026-12-01T09:00:00Z" },
    ];

    const KANBAN_BOARD = {
      status_groups: [
        { key: "needs_you", total_count: 1, visible_count: 1, entries: [{ todo_id: "todo_a1", child_summary: { total: 2, open: 1, needs_you: 0, working: 1, done: 1 } }] },
        { key: "in_progress", total_count: 1, visible_count: 1, entries: [{ todo_id: "todo_b1" }] },
        { key: "todo", total_count: 1, visible_count: 1, entries: [{ todo_id: "todo_u1" }] },
      ],
      direction_groups: [
        {
          direction_id: "dir_release",
          label: "Release",
          counts: { needs_you: 1, in_progress: 0, pending_review: 0, waiting: 0, done: 3, total: 4 },
          todo_ids: ["todo_a1"],
        },
        {
          direction_id: "dir_ui",
          label: "Design System",
          counts: { needs_you: 0, in_progress: 1, pending_review: 0, waiting: 0, done: 1, total: 2 },
          todo_ids: ["todo_b1"],
        },
        {
          direction_id: "",
          label: "",
          counts: { needs_you: 0, in_progress: 0, pending_review: 0, waiting: 0, done: 0, total: 1 },
          todo_ids: ["todo_u1"],
        },
      ],
      project_groups: [],
      pending_decisions: [],
      sidebar_tree: [],
      counts: { needs_you: 1, can_wait: 0, in_progress: 1, pending_review: 0, waiting: 0, todo: 1, someday: 0, done: 4, cancelled: 0, open_total: 3 },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = new URL(input, "http://hub.example.com");
        const method = init?.method ?? "GET";
        if (url.pathname === "/api/v1/modules/task-workspace/board") return json(KANBAN_BOARD);
        if (url.pathname === "/api/v1/modules/task-workspace/directions") {
          return json({
            directions: [
              { id: "dir_release", name: "Release" },
              { id: "dir_ui", name: "Design System" },
            ],
          });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") return json({ repositories: [] });
        if (url.pathname === "/api/v1/modules/task-workspace/write-conflicts") return json({ conflicts: [] });
        if (url.pathname === "/api/v1/modules/task-workspace/reorganize" && method === "POST") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { ids: string[]; direction_id?: string };
          reorganizeCalls.push(body);
          if (failNextReorganize) {
            failNextReorganize = false;
            return json({ error: "reorganize failed" }, 500);
          }
          return json({ updated: body.ids.map((id) => ({ id, title: id, part_of: "", direction_id: body.direction_id ?? "" })) });
        }
        if (url.pathname === "/api/v1/tasks" && method === "POST") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { title: string };
          createCalls.push(body);
          const id = `todo_new_${nextNewId++}`;
          return json({
            task: {
              id,
              manager: "team-mgr",
              title: body.title,
              notes: "",
              created_at: "2026-12-01T12:00:00Z",
              updated_at: "2026-12-01T12:00:00Z",
              quiet: false,
            },
          });
        }
        if (url.pathname === "/api/v1/tasks/todo_a1") {
          return json({
            task: {
              id: "todo_a1",
              manager: "team-mgr",
              title: "Ship release checklist",
              notes: "Check release notes",
              phase: "needs_you",
              created_at: "2026-12-01T08:00:00Z",
              updated_at: "2026-12-01T10:00:00Z",
              done_at: null,
              quiet: false,
              agents: [],
            },
            criteria: [],
            rounds: [],
            decisions: [],
            links: [],
          });
        }
        if (url.pathname === "/api/v1/tasks/todo_a1/timeline") {
          return json({ id: "todo_a1", manager: "team-mgr", events: [] });
        }
        if (url.pathname.startsWith("/api/v1/modules/task-workspace/hierarchy/")) {
          return json({ task_id: "todo_a1", part_of: "", children: [], child_items: [] });
        }
        return json({});
      }),
    );

    const onSelectTask = vi.fn();
    act(() =>
      root.render(
        <TaskWorkspaceBoard
          manager="team-mgr"
          detailManager="team-mgr"
          tasks={KANBAN_TASKS}
          canWrite
          narrow={false}
          refreshTick={0}
          onSelectTask={onSelectTask}
          onSwitchToBasic={vi.fn()}
          onRefresh={vi.fn()}
          detailPane={<div data-testid="detail-slot" />}
        />,
      ),
    );
    await flush();

    // 1. Default global overview is Summary; switch to Direction board with one click
    expect(host.querySelector('[data-testid="tw-overview-mode-switch"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tw-direction-kanban"]')).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-overview-mode-board"]')!.click());
    await flush();

    // 2. Renders columns strictly by Direction + final Uncategorized column
    const cols = [...host.querySelectorAll<HTMLElement>('[data-testid="tw-kanban-column"]')];
    expect(cols.map((c) => c.getAttribute("data-direction-id"))).toEqual(["dir_release", "dir_ui", ""]);
    expect(cols[0]?.querySelector('[data-testid="tw-kanban-col-done-count"]')?.textContent).toContain("3");
    expect(cols[0]?.querySelector('[data-testid="tw-kanban-card"][data-task-id="todo_a1"]')).not.toBeNull();
    expect(cols[2]?.querySelector('[data-testid="tw-kanban-card"][data-task-id="todo_u1"]')).not.toBeNull();

    // 3. Cross-column drag into Uncategorized calls reorganizeWorkspaceTasks with direction_id: ""
    const cardA1 = cols[0]!.querySelector<HTMLElement>('[data-testid="tw-kanban-card"][data-task-id="todo_a1"]')!;
    const uncatCol = cols[2]!;
    const dtData: Record<string, string> = {};
    const dt = {
      setData: (type: string, val: string) => { dtData[type] = val; },
      getData: (type: string) => dtData[type] ?? "",
      effectAllowed: "move",
      dropEffect: "move",
    };
    act(() => {
      const startEvt = new Event("dragstart", { bubbles: true, cancelable: true });
      Object.defineProperty(startEvt, "dataTransfer", { value: dt });
      cardA1.dispatchEvent(startEvt);
    });
    act(() => {
      const overEvt = new Event("dragover", { bubbles: true, cancelable: true });
      Object.defineProperty(overEvt, "dataTransfer", { value: dt });
      uncatCol.dispatchEvent(overEvt);
    });
    act(() => {
      const dropEvt = new Event("drop", { bubbles: true, cancelable: true });
      Object.defineProperty(dropEvt, "dataTransfer", { value: dt });
      uncatCol.dispatchEvent(dropEvt);
    });
    await flush();
    expect(reorganizeCalls[0]).toEqual({ ids: ["todo_a1"], direction_id: "" });

    // 4. Failed drag move automatically rolls back card to original column
    failNextReorganize = true;
    const cardB1 = host.querySelector<HTMLElement>('[data-testid="tw-kanban-card"][data-task-id="todo_b1"]')!;
    const releaseCol = host.querySelector<HTMLElement>('[data-testid="tw-kanban-column"][data-direction-id="dir_release"]')!;
    act(() => {
      const startEvt = new Event("dragstart", { bubbles: true, cancelable: true });
      Object.defineProperty(startEvt, "dataTransfer", { value: dt });
      cardB1.dispatchEvent(startEvt);
    });
    act(() => {
      const dropEvt = new Event("drop", { bubbles: true, cancelable: true });
      Object.defineProperty(dropEvt, "dataTransfer", { value: dt });
      releaseCol.dispatchEvent(dropEvt);
    });
    await flush();
    expect(reorganizeCalls[1]).toEqual({ ids: ["todo_b1"], direction_id: "dir_release" });
    expect(
      host.querySelector('[data-testid="tw-kanban-column"][data-direction-id="dir_ui"] [data-task-id="todo_b1"]'),
    ).not.toBeNull();

    // 5. Column-footer inline quick-create in named direction calls createTask + reorganizeWorkspaceTasks
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-kanban-add-btn-dir_ui"]')!.click());
    await flush();
    const colInput = host.querySelector<HTMLInputElement>('[data-testid="tw-kanban-quick-input-dir_ui"]')!;
    act(() => setInputValue(colInput, "Polish card spacing"));
    act(() => colInput.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    await flush();
    expect(createCalls).toEqual([{ title: "Polish card spacing" }]);
    expect(reorganizeCalls[2]).toEqual({ ids: ["todo_new_1"], direction_id: "dir_ui" });
    expect(colInput.value).toBe("");

    // 6. Clicking a card opens right-side Quick-Peek Drawer; Esc closes it cleanly
    act(() =>
      host.querySelector<HTMLButtonElement>('[data-testid="tw-kanban-card"][data-task-id="todo_a1"] .tw-kanban-card-hit')!.click(),
    );
    await flush();
    const drawer = host.querySelector('[data-testid="tw-kanban-drawer"]');
    expect(drawer).not.toBeNull();
    expect(drawer?.getAttribute("data-task-id")).toBe("todo_a1");
    expect(drawer?.textContent).toContain("Ship release checklist");

    act(() => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(host.querySelector('[data-testid="tw-kanban-drawer"]')).toBeNull();

    // 7. Opening drawer and clicking "Open full view" calls onSelectTask
    act(() =>
      host.querySelector<HTMLButtonElement>('[data-testid="tw-kanban-card"][data-task-id="todo_a1"] .tw-kanban-card-hit')!.click(),
    );
    await flush();
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-kanban-drawer-expand"]')!.click());
    await flush();
    expect(onSelectTask).toHaveBeenCalledWith("todo_a1", "team-mgr");
    expect(host.querySelector('[data-testid="tw-kanban-drawer"]')).toBeNull();

    // 8. Entering single-direction workspace hides mode switch and multi-column board (keeps calm summary)
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tw-scope-dir-dir_release"]')!.click());
    await flush();
    expect(host.querySelector('[data-testid="tw-overview-mode-switch"]')).toBeNull();
    expect(host.querySelector('[data-testid="tw-direction-kanban"]')).toBeNull();
    expect(host.querySelector('[data-testid="tw-overview-panel"]')).not.toBeNull();
  });

  it("supports inline + Add subtask rapid Enter creation calling createTask + setWorkspaceTaskParent (P4-14d)", async () => {
    const createdTitles: string[] = [];
    const parentLinks: { childId: string; partOf: string }[] = [];
    let seq = 1;
    const childItems: TaskSummary[] = [
      {
        id: taskID("todo_existing_sub"),
        manager: taskManagerID("team-mgr"),
        title: "Existing subtask" as never,
        phase: "working",
        updated_at: "2026-12-01T10:00:00Z",
      },
    ];

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = new URL(input, "http://hub.example.com");
        const method = init?.method ?? "GET";
        if (url.pathname === "/api/v1/modules/task-workspace/board") return json(FULL_BOARD);
        if (url.pathname === "/api/v1/modules/task-workspace/directions") return json({ directions: [] });
        if (url.pathname === "/api/v1/modules/task-workspace/repositories") return json({ repositories: [] });
        if (url.pathname === "/api/v1/tasks" && method === "POST") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { title: string };
          createdTitles.push(body.title);
          const id = `todo_sub_new_${seq++}`;
          return json({
            task: {
              id,
              manager: "team-mgr",
              title: body.title,
              notes: "",
              created_at: "2026-12-01T12:00:00Z",
              updated_at: "2026-12-01T12:00:00Z",
              quiet: false,
            },
          });
        }
        const hierPut = /^\/api\/v1\/modules\/task-workspace\/hierarchy\/(.+)$/.exec(url.pathname);
        if (hierPut && method === "PUT") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { part_of: string };
          const cid = hierPut[1]!;
          parentLinks.push({ childId: cid, partOf: body.part_of });
          childItems.push({
            id: taskID(cid),
            manager: taskManagerID("team-mgr"),
            title: (createdTitles.at(-1) ?? cid) as never,
            phase: "idle",
            updated_at: "2026-12-01T12:00:00Z",
          });
          return json({ task_id: cid, part_of: body.part_of });
        }
        if (url.pathname === "/api/v1/modules/task-workspace/hierarchy/todo_parent_epic") {
          return json({
            task_id: "todo_parent_epic",
            part_of: "",
            children: childItems.map((c) => c.id),
            child_items: childItems,
          });
        }
        return json({});
      }),
    );

    const detail: TaskDetailsResponse = {
      task: {
        id: taskID("todo_parent_epic"),
        manager: taskManagerID("team-mgr"),
        title: "Parent Epic" as never,
        notes: "",
        phase: "working",
        created_at: "2026-12-01T08:00:00Z",
        updated_at: "2026-12-01T11:00:00Z",
        done_at: null,
        quiet: false,
        agents: [],
      },
      criteria: [],
      rounds: [],
      decisions: [],
      links: [],
    };

    const onMutated = vi.fn();
    act(() =>
      root.render(
        <TaskWorkspaceDetailContext
          taskId="todo_parent_epic"
          manager="team-mgr"
          detail={detail}
          canWrite
          onOpenTask={vi.fn()}
          onMutated={onMutated}
        />,
      ),
    );
    await flush();

    // Open inline quick-add input
    const trigger = host.querySelector<HTMLButtonElement>('[data-testid="tw-subtask-quick-add-trigger"]')!;
    expect(trigger).not.toBeNull();
    act(() => trigger.click());
    await flush();

    const input = host.querySelector<HTMLInputElement>('[data-testid="tw-subtask-quick-add-input"]')!;
    expect(input).not.toBeNull();

    // Rapidly create 2 subtasks with consecutive Enter presses
    act(() => setInputValue(input, "Write unit tests"));
    act(() => input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    await flush();

    act(() => setInputValue(input, "Capture dark screenshots"));
    act(() => input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    await flush();

    expect(createdTitles).toEqual(["Write unit tests", "Capture dark screenshots"]);
    expect(parentLinks).toEqual([
      { childId: "todo_sub_new_1", partOf: "todo_parent_epic" },
      { childId: "todo_sub_new_2", partOf: "todo_parent_epic" },
    ]);
    expect(host.textContent).toContain("Write unit tests");
    expect(host.textContent).toContain("Capture dark screenshots");
    expect(onMutated).toHaveBeenCalledTimes(2);

    // Escape collapses the inline input back to trigger button
    act(() => input.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(host.querySelector('[data-testid="tw-subtask-quick-add-input"]')).toBeNull();
    expect(host.querySelector('[data-testid="tw-subtask-quick-add-trigger"]')).not.toBeNull();
  });
});
