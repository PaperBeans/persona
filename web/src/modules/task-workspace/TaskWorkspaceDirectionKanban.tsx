// Multi-column Direction Kanban board + right slide-over Quick-Peek Drawer for Global Workspace Overview
// (#19908 P4-14d).
// Domain rule: task phases (needs_you / working / waiting / pending_review / done) are read-only live
// projections from Agent execution and gates. Columns are ALWAYS grouped by Direction (plus a final
// Uncategorized column), and cross-column drag strictly reassigns direction membership via
// `reorganizeWorkspaceTasks({ ids, direction_id })`. Never shown in single-direction workspace mode.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createTask, getCachedTaskDetail, type TaskSummary } from "../../features/tasks";
import { formatDate, t } from "../../i18n";
import { errorText } from "../../lib/api";
import { ago } from "../../lib/format";
import { composing } from "../../lib/send-history";
import {
  parseTodoBoardSectionKey,
  type TodoBoardProjection,
  type TodoBoardSectionKey,
} from "../../lib/todo-board-wire";
import { Button, cx, IconButton, Menu, Spinner, toast, useMenu } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import type { MenuItem } from "../../ui/menu-model";
import { TaskDetailView } from "../../views/tasks/TaskDetailView";
import { reorganizeWorkspaceTasks, type WorkspaceFilterOption } from "./api";
import type { HydratedTaskMeta } from "./useTaskTitleHydration";
import {
  CLOSED_BUCKETS,
  UNCATEGORIZED_DIRECTION_KEY,
  type WorkspaceSidebarTask,
} from "./workspace-tree";

const DRAG_MIME = "application/x-persona-task-id";

export interface DirectionKanbanCardModel {
  id: string;
  title: string;
  bucket: TodoBoardSectionKey;
  manager?: string;
  updatedAt?: string;
  parentTitle?: string;
  childProgress?: { done: number; total: number; needsYou: number };
  hasPendingDecision: boolean;
  waitReason: string;
  repoLabel?: string;
  /** Real direction ID (`""` for Uncategorized). */
  directionId: string;
}

export interface DirectionKanbanColumnModel {
  /** Stable key: real direction ID, or `UNCATEGORIZED_DIRECTION_KEY` for uncategorized. */
  key: string;
  /** Direction ID passed to `reorganizeWorkspaceTasks` (`""` for uncategorized). */
  directionId: string;
  label: string;
  uncategorized: boolean;
  doneCount: number;
  cards: DirectionKanbanCardModel[];
}

function bucketDotTone(key: string): "attention" | "ai" | "green" | "orange" | "muted" {
  const parsed = parseTodoBoardSectionKey(key);
  switch (parsed) {
    case "needs_you":
      return "attention";
    case "pending_review":
      return "ai";
    case "in_progress":
    case "done":
      return "green";
    case "waiting":
    case "can_wait":
      return "orange";
    default:
      return "muted";
  }
}

function bucketLabel(key: string): string {
  const parsed = parseTodoBoardSectionKey(key);
  switch (parsed) {
    case "needs_you":
      return t("task-workspace.bucket_needs_you");
    case "can_wait":
      return t("task-workspace.bucket_can_wait");
    case "in_progress":
      return t("task-workspace.bucket_in_progress");
    case "pending_review":
      return t("task-workspace.bucket_pending_review");
    case "waiting":
      return t("task-workspace.bucket_waiting");
    case "todo":
      return t("task-workspace.bucket_todo");
    case "someday":
      return t("task-workspace.bucket_someday");
    case "done":
      return t("task-workspace.bucket_done");
    case "cancelled":
      return t("task-workspace.bucket_cancelled");
    default:
      return t("task-workspace.bucket_unknown");
  }
}

function phaseTextToneClass(key: string): string {
  const parsed = parseTodoBoardSectionKey(key);
  if (parsed === "needs_you") return "font-medium text-attention";
  if (parsed === "in_progress") return "text-green";
  if (parsed === "pending_review") return "text-ai";
  if (parsed === "waiting" || parsed === "can_wait") return "text-orange";
  return "text-ink-3";
}

interface BuildColumnsInput {
  board: TodoBoardProjection | null;
  manager?: string;
  openTaskById?: ReadonlyMap<string, WorkspaceSidebarTask>;
  taskById: ReadonlyMap<string, TaskSummary>;
  hydratedTitles: Readonly<Record<string, HydratedTaskMeta>>;
  directionByTask: ReadonlyMap<string, { id: string; label: string }>;
  directionOptions: readonly WorkspaceFilterOption[];
  directionLabelById?: ReadonlyMap<string, string>;
  resolveTitle: (id: string) => string;
  uncategorizedLabel: string;
  optimisticMoves: Readonly<Record<string, string>>;
  optimisticCreated: readonly DirectionKanbanCardModel[];
}

export function buildDirectionKanbanColumns({
  board,
  manager,
  openTaskById,
  taskById,
  hydratedTitles,
  directionByTask,
  directionOptions,
  directionLabelById,
  resolveTitle,
  uncategorizedLabel,
  optimisticMoves,
  optimisticCreated,
}: BuildColumnsInput): DirectionKanbanColumnModel[] {
  const columnsById = new Map<string, DirectionKanbanColumnModel>();
  const columnOrder: string[] = [];

  const ensureNamedColumn = (dirId: string, label: string, doneCount = 0): DirectionKanbanColumnModel => {
    const existing = columnsById.get(dirId);
    if (existing) {
      if (label && existing.label === dirId) existing.label = label;
      if (doneCount > existing.doneCount) existing.doneCount = doneCount;
      return existing;
    }
    const col: DirectionKanbanColumnModel = {
      key: dirId,
      directionId: dirId,
      label: label || dirId,
      uncategorized: false,
      doneCount,
      cards: [],
    };
    columnsById.set(dirId, col);
    columnOrder.push(dirId);
    return col;
  };

  let uncategorizedDoneCount = 0;

  for (const dg of board?.direction_groups ?? []) {
    const rawId = dg.direction_id?.trim() ?? "";
    if (!rawId) {
      uncategorizedDoneCount += dg.counts.done;
      continue;
    }
    const label = dg.label?.trim() || directionLabelById?.get(rawId) || rawId;
    ensureNamedColumn(rawId, label, dg.counts.done);
  }

  for (const opt of directionOptions) {
    const id = opt.id.trim();
    if (!id) continue;
    ensureNamedColumn(id, opt.label?.trim() || directionLabelById?.get(id) || id);
  }

  const uncategorizedCol: DirectionKanbanColumnModel = {
    key: UNCATEGORIZED_DIRECTION_KEY,
    directionId: "",
    label: uncategorizedLabel,
    uncategorized: true,
    doneCount: uncategorizedDoneCount,
    cards: [],
  };

  const pendingDecisionSet = new Set<string>(
    (board?.pending_decisions ?? []).map((item) => item.todo_id),
  );

  const placedIds = new Set<string>();
  const placeCard = (card: DirectionKanbanCardModel) => {
    if (placedIds.has(card.id)) return;
    placedIds.add(card.id);
    const effectiveDir = Object.prototype.hasOwnProperty.call(optimisticMoves, card.id)
      ? optimisticMoves[card.id]!
      : card.directionId;
    const normalizedCard = effectiveDir === card.directionId ? card : { ...card, directionId: effectiveDir };
    if (effectiveDir) {
      const targetCol = ensureNamedColumn(
        effectiveDir,
        directionLabelById?.get(effectiveDir) || effectiveDir,
      );
      targetCol.cards.push(normalizedCard);
    } else {
      uncategorizedCol.cards.push(normalizedCard);
    }
  };

  // Walk open status groups in server priority order (needs_you -> in_progress -> pending_review -> ...).
  for (const group of board?.status_groups ?? []) {
    if (CLOSED_BUCKETS.has(group.key)) continue;
    for (const entry of group.entries) {
      const id = entry.todo_id;
      const sidebarTask = openTaskById?.get(id);
      const summary = taskById.get(id);
      const cached = getCachedTaskDetail(manager, id)?.detail.task;
      const hydrated = hydratedTitles[id];
      const serverDirId = sidebarTask?.direction?.id ?? directionByTask.get(id)?.id ?? "";
      const childSummary = entry.child_summary;

      placeCard({
        id,
        title: sidebarTask?.title || summary?.title || cached?.title || hydrated?.title || resolveTitle(id),
        bucket: group.key,
        manager: sidebarTask?.manager || summary?.manager || cached?.manager || hydrated?.manager || manager,
        updatedAt: sidebarTask?.updatedAt || summary?.updated_at || cached?.updated_at || hydrated?.updated_at,
        parentTitle: entry.parent_title?.trim() || undefined,
        childProgress:
          childSummary && childSummary.total > 0
            ? {
                done: childSummary.done,
                total: childSummary.total,
                needsYou: childSummary.needs_you,
              }
            : undefined,
        hasPendingDecision: sidebarTask?.hasPendingDecision ?? pendingDecisionSet.has(id),
        waitReason: sidebarTask?.waitReason || summary?.wait?.reason?.trim() || hydrated?.waitReason?.trim() || "",
        repoLabel: sidebarTask?.repos?.[0]?.label,
        directionId: serverDirId,
      });
    }
  }

  // Append newly quick-created optimistic cards until the authoritative board reload includes them.
  for (const created of optimisticCreated) {
    placeCard(created);
  }

  const orderedNamed = columnOrder
    .map((id) => columnsById.get(id))
    .filter((c): c is DirectionKanbanColumnModel => Boolean(c));

  return [...orderedNamed, uncategorizedCol];
}

export interface TaskWorkspaceDirectionKanbanProps {
  manager?: string;
  owner: string;
  canWrite: boolean;
  board: TodoBoardProjection | null;
  openTaskById?: ReadonlyMap<string, WorkspaceSidebarTask>;
  taskById: ReadonlyMap<string, TaskSummary>;
  hydratedTitles: Readonly<Record<string, HydratedTaskMeta>>;
  directionByTask: ReadonlyMap<string, { id: string; label: string }>;
  directionOptions: readonly WorkspaceFilterOption[];
  directionLabelById?: ReadonlyMap<string, string>;
  resolveTitle: (id: string) => string;
  onSelectDirection: (directionId: string) => void;
  onSelectTask: (id: string, manager?: string) => void;
  onRefresh: () => void;
}

export function TaskWorkspaceDirectionKanban({
  manager,
  owner,
  canWrite,
  board,
  openTaskById,
  taskById,
  hydratedTitles,
  directionByTask,
  directionOptions,
  directionLabelById,
  resolveTitle,
  onSelectDirection,
  onSelectTask,
  onRefresh,
}: TaskWorkspaceDirectionKanbanProps) {
  const uncategorizedLabel = t("task-workspace.uncategorized_direction");

  const [optimisticMoves, setOptimisticMoves] = useState<Record<string, string>>({});
  const [optimisticCreated, setOptimisticCreated] = useState<DirectionKanbanCardModel[]>([]);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dragOverKey, setDragOverKey] = useState<string | null>(null);
  const [drawerTask, setDrawerTask] = useState<{ id: string; manager?: string } | null>(null);

  // Per-column inline quick-create state
  const [addingColKey, setAddingColKey] = useState<string | null>(null);
  const [addDraft, setAddDraft] = useState("");
  const [addSubmitting, setAddSubmitting] = useState(false);

  // Accessible "Move to direction" card menu state
  const moveMenu = useMenu();
  const [moveMenuCard, setMoveMenuCard] = useState<DirectionKanbanCardModel | null>(null);

  const inFlightMovesRef = useRef<Set<string>>(new Set());
  const draggingIdRef = useRef<string | null>(null);
  const addInputRef = useRef<HTMLInputElement>(null);
  const drawerPanelRef = useRef<HTMLElement>(null);
  const drawerCloseBtnRef = useRef<HTMLButtonElement>(null);

  // Reconcile optimistic entries once a fresh authoritative board projection arrives.
  useEffect(() => {
    setOptimisticMoves((prev) => {
      const keys = Object.keys(prev);
      if (keys.length === 0) return prev;
      const next: Record<string, string> = {};
      let kept = false;
      for (const id of keys) {
        if (inFlightMovesRef.current.has(id)) {
          next[id] = prev[id]!;
          kept = true;
        }
      }
      return kept ? next : {};
    });
    if (board) {
      const serverOpenIds = new Set<string>();
      for (const group of board.status_groups) {
        for (const entry of group.entries) serverOpenIds.add(entry.todo_id);
      }
      setOptimisticCreated((prev) => {
        if (prev.length === 0) return prev;
        const filtered = prev.filter((item) => !serverOpenIds.has(item.id));
        return filtered.length === prev.length ? prev : filtered;
      });
    }
  }, [board]);

  // Reset transient UI when owner or manager changes.
  useEffect(() => {
    setOptimisticMoves({});
    setOptimisticCreated([]);
    setDrawerTask(null);
    setAddingColKey(null);
    setAddDraft("");
    inFlightMovesRef.current.clear();
  }, [owner, manager]);

  // Move focus into the Quick-Peek Drawer when it opens and close on Escape unless an inner control handles it.
  useEffect(() => {
    if (!drawerTask) return;
    drawerPanelRef.current?.focus({ preventScroll: true });
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      // Leave Escape to open popover menus or modal confirmation dialogs mounted in portals.
      if (document.querySelector('[data-menu], [role="dialog"][aria-modal="true"]')) return;
      const active = document.activeElement as HTMLElement | null;
      if (
        active &&
        drawerPanelRef.current?.contains(active) &&
        (active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.isContentEditable)
      ) {
        return;
      }
      e.preventDefault();
      setDrawerTask(null);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [drawerTask]);

  const columns = useMemo(
    () =>
      buildDirectionKanbanColumns({
        board,
        manager,
        openTaskById,
        taskById,
        hydratedTitles,
        directionByTask,
        directionOptions,
        directionLabelById,
        resolveTitle,
        uncategorizedLabel,
        optimisticMoves,
        optimisticCreated,
      }),
    [
      board,
      manager,
      openTaskById,
      taskById,
      hydratedTitles,
      directionByTask,
      directionOptions,
      directionLabelById,
      resolveTitle,
      uncategorizedLabel,
      optimisticMoves,
      optimisticCreated,
    ],
  );

  const cardById = useMemo(() => {
    const map = new Map<string, DirectionKanbanCardModel>();
    for (const col of columns) {
      for (const card of col.cards) {
        map.set(card.id, card);
      }
    }
    return map;
  }, [columns]);

  const directionNameFor = useCallback(
    (dirId: string): string => {
      if (!dirId) return uncategorizedLabel;
      const col = columns.find((c) => c.directionId === dirId);
      return col?.label || directionLabelById?.get(dirId) || dirId;
    },
    [columns, directionLabelById, uncategorizedLabel],
  );

  const moveTaskToDirection = useCallback(
    async (taskId: string, targetDirectionId: string) => {
      if (!canWrite) return;
      const currentCard = cardById.get(taskId);
      const currentDirId = currentCard?.directionId ?? directionByTask.get(taskId)?.id ?? "";
      if (currentDirId === targetDirectionId) return;

      const prevOptimistic = optimisticMoves[taskId];
      inFlightMovesRef.current.add(taskId);
      setOptimisticMoves((prev) => ({ ...prev, [taskId]: targetDirectionId }));

      try {
        await reorganizeWorkspaceTasks(
          { ids: [taskId], direction_id: targetDirectionId },
          { manager, owner },
        );
        inFlightMovesRef.current.delete(taskId);
        toast(
          t("task-workspace.kanban_moved", { direction: directionNameFor(targetDirectionId) }),
          "ok",
        );
        onRefresh();
      } catch (err) {
        inFlightMovesRef.current.delete(taskId);
        setOptimisticMoves((prev) => {
          const next = { ...prev };
          if (prevOptimistic !== undefined) next[taskId] = prevOptimistic;
          else delete next[taskId];
          return next;
        });
        toast(t("task-workspace.kanban_move_failed", { error: errorText(err) }), "error");
      }
    },
    [canWrite, cardById, directionByTask, optimisticMoves, manager, owner, directionNameFor, onRefresh],
  );

  const openInlineAdd = (colKey: string) => {
    setAddingColKey(colKey);
    setAddDraft("");
    requestAnimationFrame(() => addInputRef.current?.focus());
  };

  const closeInlineAdd = () => {
    setAddingColKey(null);
    setAddDraft("");
  };

  const submitInlineCreate = async (col: DirectionKanbanColumnModel) => {
    const title = addDraft.trim();
    if (!title || addSubmitting || !canWrite) return;
    setAddSubmitting(true);
    try {
      const reply = await createTask({ title }, manager);
      const createdId = reply.task.id;
      const createdMgr = reply.task.manager || manager;

      let assignFailed = false;
      if (col.directionId) {
        try {
          await reorganizeWorkspaceTasks(
            { ids: [createdId], direction_id: col.directionId },
            { manager: createdMgr, owner },
          );
        } catch (err) {
          assignFailed = true;
          toast(t("task-workspace.kanban_assign_failed", { error: errorText(err) }), "error");
        }
      }

      const assignedDirId = assignFailed ? "" : col.directionId;
      setOptimisticCreated((prev) => [
        ...prev,
        {
          id: createdId,
          title: reply.task.title || title,
          bucket: "todo",
          manager: createdMgr,
          updatedAt: reply.task.updated_at || new Date().toISOString(),
          hasPendingDecision: false,
          waitReason: "",
          directionId: assignedDirId,
        },
      ]);

      setAddDraft("");
      onRefresh();

      if (!assignFailed) {
        toast(t("task-workspace.kanban_quick_created", { title: reply.task.title || title }), "ok", {
          label: t("task-workspace.kanban_view_details"),
          run: () => setDrawerTask({ id: createdId, manager: createdMgr }),
        });
      }
      requestAnimationFrame(() => addInputRef.current?.focus());
    } catch (err) {
      toast(t("task-workspace.kanban_create_failed", { error: errorText(err) }), "error");
    } finally {
      setAddSubmitting(false);
    }
  };

  const moveMenuItems: MenuItem[] = useMemo(() => {
    if (!moveMenuCard) return [];
    return [
      {
        key: "tw-move-heading",
        label: t("task-workspace.kanban_move_to"),
        heading: true,
        onSelect: () => {},
      },
      ...columns.map(
        (col): MenuItem => ({
          key: `tw-move-to-${col.key}`,
          label: col.label,
          icon: col.uncategorized ? "inbox" : "target",
          checked: moveMenuCard.directionId === col.directionId,
          radio: true,
          disabled: moveMenuCard.directionId === col.directionId,
          onSelect: () => {
            void moveTaskToDirection(moveMenuCard.id, col.directionId);
          },
        }),
      ),
    ];
  }, [moveMenuCard, columns, moveTaskToDirection]);

  const handleCardDragStart = (e: React.DragEvent, taskId: string) => {
    if (!canWrite) return;
    draggingIdRef.current = taskId;
    setDraggingId(taskId);
    e.dataTransfer?.setData(DRAG_MIME, taskId);
    e.dataTransfer?.setData("text/plain", taskId);
    if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
  };

  const handleCardDragEnd = () => {
    draggingIdRef.current = null;
    setDraggingId(null);
    setDragOverKey(null);
  };

  const handleColumnDragOver = (e: React.DragEvent, colKey: string) => {
    if (!canWrite) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
    if (dragOverKey !== colKey) setDragOverKey(colKey);
  };

  const handleColumnDragLeave = (e: React.DragEvent, colKey: string) => {
    if (dragOverKey !== colKey) return;
    const related = e.relatedTarget as Node | null;
    if (related && e.currentTarget.contains(related)) return;
    setDragOverKey(null);
  };

  const handleColumnDrop = (e: React.DragEvent, col: DirectionKanbanColumnModel) => {
    if (!canWrite) return;
    e.preventDefault();
    setDragOverKey(null);
    const taskId =
      e.dataTransfer?.getData(DRAG_MIME) ||
      e.dataTransfer?.getData("text/plain") ||
      draggingIdRef.current ||
      "";
    draggingIdRef.current = null;
    setDraggingId(null);
    if (!taskId.trim()) return;
    void moveTaskToDirection(taskId.trim(), col.directionId);
  };

  return (
    <div className="tw-kanban-shell" data-testid="tw-direction-kanban">
      <div
        className="tw-kanban-lanes"
        role="region"
        aria-label={t("task-workspace.kanban_label")}
      >
        {columns.map((col) => {
          const isDropTarget = dragOverKey === col.key;
          const isAdding = addingColKey === col.key;

          return (
            <section
              key={col.key}
              className="tw-kanban-col"
              data-testid="tw-kanban-column"
              data-direction-id={col.directionId}
              data-uncategorized={col.uncategorized ? "true" : "false"}
              data-drop-target={isDropTarget ? "true" : "false"}
              aria-label={col.label}
              onDragOver={(e) => handleColumnDragOver(e, col.key)}
              onDragLeave={(e) => handleColumnDragLeave(e, col.key)}
              onDrop={(e) => handleColumnDrop(e, col)}
            >
              <header className="tw-kanban-col-header">
                <div className="flex min-w-0 flex-1 items-center gap-1.5">
                  <Icon
                    name={col.uncategorized ? "inbox" : "target"}
                    size={13}
                    stroke={2}
                    className="shrink-0 text-ink-3"
                  />
                  {col.uncategorized ? (
                    <h3 className="truncate text-label font-semibold text-ink">{col.label}</h3>
                  ) : (
                    <button
                      type="button"
                      className="tw-kanban-col-title"
                      title={t("task-workspace.open_direction_workspace", { direction: col.label })}
                      onClick={() => onSelectDirection(col.directionId)}
                    >
                      <span className="truncate">{col.label}</span>
                    </button>
                  )}
                  <span
                    className="tw-kanban-col-count"
                    data-testid="tw-kanban-col-active-count"
                  >
                    {col.cards.length}
                  </span>
                </div>

                {col.doneCount > 0 && (
                  <span
                    className="inline-flex shrink-0 items-center gap-1 text-submeta text-ink-3 tabular-nums whitespace-nowrap"
                    data-testid="tw-kanban-col-done-count"
                  >
                    <Icon name="check" size={10} stroke={2.3} className="shrink-0 text-green" />
                    <span>{t("task-workspace.direction_done_count", { count: col.doneCount })}</span>
                  </span>
                )}
              </header>

              <div className="tw-kanban-col-body" role="list">
                {col.cards.length === 0 ? (
                  <div className="tw-kanban-empty" data-testid="tw-kanban-col-empty">
                    {t("task-workspace.kanban_column_empty")}
                  </div>
                ) : (
                  col.cards.map((card) => {
                    const tone = bucketDotTone(card.bucket);
                    const phaseName = bucketLabel(card.bucket);
                    const isSelectedInDrawer = drawerTask?.id === card.id;
                    const isDragging = draggingId === card.id;

                    return (
                      <div
                        key={card.id}
                        role="listitem"
                        draggable={canWrite}
                        onDragStart={(e) => handleCardDragStart(e, card.id)}
                        onDragEnd={handleCardDragEnd}
                        data-testid="tw-kanban-card"
                        data-task-id={card.id}
                        data-direction-id={card.directionId}
                        data-selected={isSelectedInDrawer ? "true" : "false"}
                        data-dragging={isDragging ? "true" : "false"}
                        className="tw-kanban-card"
                        onClick={(e) => {
                          if ((e.target as HTMLElement).closest("button[data-tw-card-action]")) return;
                          setDrawerTask({ id: card.id, manager: card.manager });
                        }}
                      >
                        <button
                          type="button"
                          className="tw-kanban-card-hit"
                          aria-label={card.title}
                          onClick={() => setDrawerTask({ id: card.id, manager: card.manager })}
                        />

                        <div className="tw-kanban-card-content">
                          <div className="flex min-w-0 items-start gap-2">
                            <span
                              className="tw-bucket-dot mt-1.5"
                              data-tone={tone}
                              title={phaseName}
                              aria-hidden="true"
                            />
                            <span
                              className="tw-kanban-card-title min-w-0 flex-1 text-meta font-medium text-ink"
                              title={card.title}
                            >
                              {card.title}
                            </span>
                            {canWrite && (
                              <button
                                type="button"
                                data-tw-card-action="true"
                                data-testid={`tw-kanban-move-btn-${card.id}`}
                                aria-label={t("task-workspace.kanban_move_to_label", { title: card.title })}
                                title={t("task-workspace.kanban_move_to")}
                                aria-haspopup="menu"
                                aria-expanded={Boolean(moveMenu.anchor && moveMenuCard?.id === card.id)}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setMoveMenuCard(card);
                                  moveMenu.open(e);
                                }}
                                className="tw-kanban-move-btn touch-hit"
                              >
                                <Icon name="more" size={13} />
                              </button>
                            )}
                          </div>

                          <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 pl-4 text-submeta text-ink-3">
                            <span className={cx("whitespace-nowrap", phaseTextToneClass(card.bucket))}>
                              {phaseName}
                            </span>

                            {card.childProgress && (
                              <span className="tw-kanban-subtask-pill tabular-nums">
                                {t("task-workspace.child_progress", {
                                  done: card.childProgress.done,
                                  total: card.childProgress.total,
                                })}
                              </span>
                            )}

                            {card.hasPendingDecision && (
                              <span className="font-medium text-attention whitespace-nowrap">
                                {t("task-workspace.pending_decision")}
                              </span>
                            )}

                            {!card.hasPendingDecision && card.parentTitle && (
                              <span className="inline-flex min-w-0 max-w-36 items-center gap-1 truncate text-ink-3">
                                <Icon name="layers" size={10} className="shrink-0" />
                                <span className="truncate">{card.parentTitle}</span>
                              </span>
                            )}

                            {card.repoLabel && (
                              <span className="inline-flex min-w-0 max-w-32 items-center gap-1 truncate text-ink-3">
                                <Icon name="git" size={10} className="shrink-0" />
                                <span className="truncate">{card.repoLabel}</span>
                              </span>
                            )}

                            {card.updatedAt && (
                              <span className="ml-auto shrink-0 tabular-nums whitespace-nowrap">
                                {ago(card.updatedAt) || formatDate(card.updatedAt)}
                              </span>
                            )}
                          </div>
                        </div>
                      </div>
                    );
                  })
                )}
              </div>

              {canWrite && (
                <div className="tw-kanban-col-footer">
                  {isAdding ? (
                    <div
                      className="tw-kanban-quick-add"
                      data-testid={`tw-kanban-quick-add-${col.key}`}
                    >
                      <input
                        ref={addInputRef}
                        type="text"
                        value={addDraft}
                        disabled={addSubmitting}
                        data-testid={`tw-kanban-quick-input-${col.key}`}
                        aria-label={t("task-workspace.kanban_add_task")}
                        placeholder={t("task-workspace.kanban_add_placeholder")}
                        onChange={(e) => setAddDraft(e.target.value)}
                        onKeyDown={(e) => {
                          if (composing(e.nativeEvent)) return;
                          if (e.key === "Enter") {
                            e.preventDefault();
                            void submitInlineCreate(col);
                          } else if (e.key === "Escape") {
                            e.preventDefault();
                            e.stopPropagation();
                            closeInlineAdd();
                          }
                        }}
                        className="tw-kanban-quick-input"
                      />
                      <div className="flex shrink-0 items-center gap-1">
                        {addSubmitting ? (
                          <Spinner size={12} />
                        ) : (
                          <>
                            <IconButton
                              icon="enter"
                              size={24}
                              iconSize={12}
                              label={t("task-workspace.kanban_add_task")}
                              disabled={!addDraft.trim()}
                              onClick={() => void submitInlineCreate(col)}
                            />
                            <IconButton
                              icon="x"
                              size={24}
                              iconSize={12}
                              label={t("task-workspace.cancel")}
                              onClick={closeInlineAdd}
                            />
                          </>
                        )}
                      </div>
                    </div>
                  ) : (
                    <button
                      type="button"
                      data-testid={`tw-kanban-add-btn-${col.key}`}
                      onClick={() => openInlineAdd(col.key)}
                      className="tw-kanban-add-trigger"
                    >
                      <Icon name="plus" size={13} stroke={2.1} className="shrink-0" />
                      <span>{t("task-workspace.kanban_add_task")}</span>
                    </button>
                  )}
                </div>
              )}
            </section>
          );
        })}
      </div>

      {moveMenu.anchor && moveMenuCard && (
        <Menu
          anchor={moveMenu.anchor}
          onClose={() => {
            moveMenu.close();
            setMoveMenuCard(null);
          }}
          align="right"
          width={216}
          items={moveMenuItems}
        />
      )}

      {/* Smooth right-side Quick-Peek Drawer preserving behind-board scroll position */}
      {drawerTask && (
        <div
          className="tw-drawer-overlay"
          data-testid="tw-kanban-drawer-overlay"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setDrawerTask(null);
          }}
        >
          <aside
            ref={drawerPanelRef}
            tabIndex={-1}
            className="tw-drawer-panel outline-none"
            role="dialog"
            aria-label={t("task-workspace.drawer_label")}
            data-testid="tw-kanban-drawer"
            data-task-id={drawerTask.id}
          >
            <div className="tw-drawer-bar">
              <span className="truncate text-submeta font-medium text-ink-3">
                {t("task-workspace.drawer_label")}
              </span>
              <div className="flex shrink-0 items-center gap-1.5">
                <Button
                  tone="quiet"
                  size="sm"
                  icon="expand"
                  testId="tw-kanban-drawer-expand"
                  onClick={() => {
                    const target = drawerTask;
                    setDrawerTask(null);
                    onSelectTask(target.id, target.manager);
                  }}
                >
                  {t("task-workspace.drawer_expand")}
                </Button>
                <Button
                  ref={drawerCloseBtnRef}
                  tone="quiet"
                  size="sm"
                  icon="x"
                  testId="tw-kanban-drawer-close"
                  title={`${t("task-workspace.drawer_close")} (Esc)`}
                  onClick={() => setDrawerTask(null)}
                >
                  {t("task-workspace.drawer_close")}
                </Button>
              </div>
            </div>
            <div className="tw-drawer-body">
              <TaskDetailView
                taskId={drawerTask.id}
                manager={drawerTask.manager}
                canWrite={canWrite}
                onMutated={onRefresh}
                onOpenTask={(nextId, nextMgr) => setDrawerTask({ id: nextId, manager: nextMgr || manager })}
                onDeleted={() => {
                  setDrawerTask(null);
                  onRefresh();
                }}
              />
            </div>
          </aside>
        </div>
      )}
    </div>
  );
}
