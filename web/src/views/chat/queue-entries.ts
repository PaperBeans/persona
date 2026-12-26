import { useLayoutEffect, useState, type RefObject } from "react";
import { ownQueuedSlice } from "./queue-handoff";
import { matchesQueuedEntry } from "./queue-match";
import type { Session } from "../../lib/types";

export { matchesQueuedEntry };

export interface QueueEntry {
  id: string;
  raw: string;
  images?: { mime: string; data: string }[];
}

export interface QueueCandidate extends QueueEntry {
  /** Own queue at dispatch. Undefined while waiting behind another POST. */
  before?: string[];
}

function matches(raw: string, local: QueueCandidate): boolean {
  return matchesQueuedEntry(raw, local);
}

interface QueueEdit {
  before: QueueEntry[];
  kept: QueueEntry[];
}

export interface QueueSnapshot {
  source?: string[];
  unconfirmed?: number[];
  pending?: QueueCandidate[];
  own: number;
  rows: QueueEntry[];
  next: number;
  accepted: string[];
  edit?: QueueEdit;
}

function matchesRows(raw: string[], rows: QueueEntry[]): boolean {
  return raw.length === rows.length && raw.every((text, i) => text === rows[i].raw);
}

/** The hub publishes strings, so existing occurrences get first claim on the new snapshot. Only a new occurrence
 *  can accept a local send, and it accepts at most one. Keep the local key and photos until that row leaves. */
function reconcile(previous: QueueSnapshot, source: string[] | undefined, own: number, pending: QueueCandidate[]): QueueSnapshot {
  const rawRows = (source ?? []).slice(0, own);
  const owned = new Set(previous.rows.filter((r) => !r.id.startsWith("server:")).map((r) => r.id));
  // Pending and outbox entries can describe the same send. Keep its first dispatch snapshot.
  const candidates = pending.filter(p => {
    if (!p.before || owned.has(p.id)) return false;
    owned.add(p.id);
    return true;
  });
  const edit = previous.edit;
  // When our edit is reflected in the push, prefer the exact retained occurrences over the wire's identical strings.
  const unchanged = edit && matchesRows(rawRows, edit.before);
  const applied = edit && !unchanged && matchesRows(rawRows, edit.kept);
  // A dequeue consumes the oldest sendable occurrence, skipping inputs held for review.
  // Match counts independently of later appends so equal messages keep their own ids and photos.
  const removed = new Map<string, number>();
  for (const { raw } of previous.rows) removed.set(raw, (removed.get(raw) ?? 0) + 1);
  for (const raw of rawRows) removed.set(raw, (removed.get(raw) ?? 0) - 1);
  const available = applied ? edit.kept.slice() : previous.rows.filter(({ raw }, i) => {
    const count = removed.get(raw)!;
    if (count <= 0 || previous.unconfirmed?.includes(i)) return true;
    removed.set(raw, count - 1);
    return false;
  });
  const accepted: string[] = [];
  let next = previous.next;
  const rows: QueueEntry[] = rawRows.map(raw => {
    const old = available.findIndex(r => r.raw === raw);
    return old !== -1 ? available.splice(old, 1)[0] : { id: `server:${next++}`, raw };
  });
  // Reserve exact occurrences across the whole queue before a clipped preview can claim a send.
  // A push may precede dispatch metadata. Only occurrences added after dispatch are eligible.
  const counts = new Map<string, number>();
  const occurrence = rawRows.map(raw => {
    const n = (counts.get(raw) ?? 0) + 1;
    counts.set(raw, n);
    return n;
  });
  const eligible = (i: number, p: QueueCandidate) =>
    rows[i].id.startsWith("server:") && occurrence[i] > p.before!.filter(text => text === rawRows[i]).length;
  const claim = (i: number, local: QueueCandidate) => {
    candidates.splice(candidates.indexOf(local), 1);
    accepted.push(local.id);
    rows[i] = { id: local.id, raw: rawRows[i], images: local.images };
  };
  rows.forEach(({ raw }, i) => {
    const exact = candidates.find(p => p.raw === raw && (raw || p.images?.length) && eligible(i, p));
    if (exact) claim(i, exact);
  });
  // A preview must identify one send and that send must identify one remaining row.
  const previews = rows.map(({ raw }, i) => candidates.filter(p => eligible(i, p) && matches(raw, p)));
  previews.forEach((options, i) => {
    if (options.length === 1 && !previews.some((other, j) => j !== i && other.includes(options[0]))) {
      claim(i, options[0]);
    }
  });
  return { source, own, rows, next, accepted, edit: unchanged ? edit : undefined };
}

function initial(pending: QueueCandidate[]): QueueSnapshot {
  const before = pending.find((p) => p.before)?.before;
  const rows = (before ?? []).map((raw, i) => ({ raw, id: `server:${i}` }));
  return { source: before, own: rows.length, rows, next: rows.length, accepted: [] };
}

export function useQueueEntries(session: Session, pending: QueueCandidate[], memory?: RefObject<QueueSnapshot | undefined>, onAccepted?: (ids: string[]) => void) {
  const [previous, setPrevious] = useState(() => memory?.current ?? initial(pending));
  const source = session.queued;
  const count = source?.length ?? 0;
  const own = count - Math.min(Math.max(session.queued_relayed ?? 0, 0), count);
  let snapshot = previous;
  if (source !== previous.source || session.queued_unconfirmed !== previous.unconfirmed || own !== previous.own || (pending !== previous.pending && (pending.length > 0 || (previous.pending?.length ?? 0) > 0))) {
    snapshot = { ...reconcile(previous, source, own, pending), pending, unconfirmed: session.queued_unconfirmed };
    setPrevious(snapshot);
  }
  const { rows, accepted } = snapshot;
  useLayoutEffect(() => {
    if (memory) memory.current = snapshot;
  }, [memory, snapshot]);
  useLayoutEffect(() => {
    if (accepted.length) onAccepted?.(accepted);
  }, [accepted, onAccepted]);

  // Preview a complete read without publishing it over a newer push. Use the same occurrence
  // ownership as rendering, including the queue that was present when each send started.
  const preview = (fresh: Session, local: QueueCandidate[]) => {
    const before = rows.map(row => row.raw);
    const extra = local.filter(p => !pending.some(c => c.id === p.id)).map(p => ({ before, ...p }));
    return reconcile(snapshot, fresh.queued, ownQueuedSlice(fresh).length, [...pending, ...extra]).rows;
  };

  // A local edit tells us exactly which occurrence survived, even if equal strings changed places.
  const planEdit = (keep: number[], before = rows) => {
    const edit = { before, kept: keep.map((i) => before[i]) };
    setPrevious((s) => ({ ...s, edit }));
    return (ok: boolean) => setPrevious((s) => {
      if (s.edit !== edit) return s;
      if (!ok) return { ...s, edit: undefined };
      if (matchesRows(s.rows.map((r) => r.raw), edit.kept)) return { ...s, rows: edit.kept, edit: undefined };
      return s; // the successful edit's push is still on the way
    });
  };
  return { rows, accepted, planEdit, preview };
}

/** Keep local sends tied to the server's queue when the queue strip is hidden. */
export function QueueAcceptance({ session, pending, memory, onAccepted }: {
  session: Session;
  pending: QueueCandidate[];
  memory: RefObject<QueueSnapshot | undefined>;
  onAccepted: (ids: string[]) => void;
}) {
  useQueueEntries(session, pending, memory, onAccepted);
  return null;
}
