import { decodePlacementLayout, decodePlacementRead, placementOwner, publicPlacementAccess,
  samePlacementOwner } from './UIPlacementsLegacyCompat';
import type { UIPlacementAccess, UIPlacementRead } from './UIPlacementsLegacyCompat';
import type { UIPlacementOwnerRef, UIPlacementPatch } from '../models/UIPlacementsWire';

type FetchPlacement = () => Promise<Record<string, Object> | undefined>;
type PatchPlacement = (patch: UIPlacementPatch) => Promise<Record<string, Object> | undefined>;
type PlacementWriteOutcome = 'ready' | 'conflict' | 'failed';
export type UIPlacementEditorStatus = PlacementWriteOutcome | 'legacy' | 'offline' | 'loading' | 'unavailable' | 'saving';

interface PlacementFailure {
  status?: number;
  code?: string;
}

const conflictCodes: readonly string[] = ['revision_conflict', 'recommendation_conflict', 'anchor_unavailable', 'owner_mismatch'];

interface PlacementConnection {
  owner: UIPlacementOwnerRef;
  available: boolean;
  read: FetchPlacement;
  write?: PatchPlacement;
  current?: UIPlacementRead;
  reading: boolean;
  writing: boolean;
  invalidated: boolean;
}

function ownerKey(owner: UIPlacementOwnerRef): string {
  return JSON.stringify([owner.hub_scope, owner.manager_id]);
}

export class UIPlacementReads {
  private active?: PlacementConnection;
  private readonly publicCache = new Map<string, UIPlacementRead>();
  private readonly publish: (value: UIPlacementRead | undefined) => void;
  private readonly publishStatus: (value: UIPlacementEditorStatus) => void;

  constructor(publish: (value: UIPlacementRead | undefined) => void,
    publishStatus: (value: UIPlacementEditorStatus) => void = () => {}) {
    this.publish = publish;
    this.publishStatus = publishStatus;
  }

  async connect(hello: Record<string, Object>, hubScope: string, read: FetchPlacement, write?: PatchPlacement): Promise<void> {
    await this.connectOwner(publicPlacementAccess(hello, hubScope), read, write);
  }

  async connectOwner(access: UIPlacementAccess | undefined, read: FetchPlacement, write?: PatchPlacement): Promise<void> {
    this.active = undefined;
    this.publish(access?.owner.kind === 'hub_public' ? this.publicCache.get(ownerKey(access.owner)) : undefined);
    if (!access) {
      this.publishStatus('legacy');
      return;
    }
    const connection: PlacementConnection = { owner: access.owner, available: access.available, read, write,
      reading: false, writing: false, invalidated: false };
    this.active = connection;
    if (connection.available) await this.refresh(connection);
    else this.publishStatus('offline');
  }

  disconnect(): void {
    if (this.active?.owner.kind === 'assistant_private') this.publish(undefined);
    this.active = undefined;
    this.publishStatus('offline');
  }

  forgetHub(hubScope: string): void {
    if (this.active?.owner.hub_scope === hubScope) this.disconnect();
    for (const [key, read] of this.publicCache) {
      if (read.layout.owner.hub_scope === hubScope) this.publicCache.delete(key);
    }
  }

  get carrier(): string { return this.active?.owner.manager_id ?? ''; }

  // The live roster repeats the capability for this exact carrier as it disconnects or comes back.
  async setCarrierAvailable(manager: string, available: boolean): Promise<void> {
    const connection = this.active;
    if (!connection || connection.owner.manager_id !== manager || connection.available === available) return;
    const replacement: PlacementConnection = { owner: connection.owner, available, read: connection.read, write: connection.write,
      reading: false, writing: false, invalidated: false };
    this.active = replacement;
    if (available) await this.refresh(replacement);
    else this.publishStatus('offline');
  }

  async invalidate(frame: Record<string, Object>): Promise<void> {
    const connection = this.active;
    const owner = placementOwner(frame['owner']);
    if (connection?.available && owner && samePlacementOwner(owner, connection.owner)) await this.refresh(connection);
  }

  async retry(): Promise<void> {
    const connection = this.active;
    if (connection?.available && !connection.writing && !connection.reading) await this.refresh(connection);
  }

  async patch(request: UIPlacementPatch): Promise<void> {
    const connection = this.active;
    const read = connection?.current;
    if (!connection?.available || !connection.write || !read || connection.reading || connection.writing ||
      !samePlacementOwner(read.layout.owner, request.owner) ||
      read.layout.revision !== request.revision) return;

    connection.writing = true;
    this.publishStatus('saving');
    let outcome: PlacementWriteOutcome = 'ready';
    try {
      const receipt = await connection.write(request);
      if (this.active !== connection || !connection.available) return;
      const layout = decodePlacementLayout(receipt, connection.owner);
      if (layout && layout.revision !== request.revision) {
        this.accept(connection, { layout, recommendation: read.recommendation });
      } else {
        outcome = 'failed';
      }
    } catch (error) {
      if (this.active !== connection || !connection.available) return;
      const failure = error as PlacementFailure | undefined;
      if (failure?.status === 503 || failure?.status === 404 || failure?.status === 405 || failure?.status === 501) {
        connection.current = undefined;
        this.publishStatus(failure.status === 503 ? 'unavailable' : 'legacy');
        return;
      }
      outcome = failure?.status === 409 || conflictCodes.includes(failure?.code ?? '') ? 'conflict' : 'failed';
    } finally {
      connection.writing = false;
    }
    // Keep reads and writes ordered. A failed or unconfirmed write is reconciled by GET without replaying it.
    if (outcome !== 'ready' || connection.invalidated) await this.refresh(connection, outcome);
    else this.publishStatus('ready');
  }

  private accept(connection: PlacementConnection, value: UIPlacementRead): void {
    connection.current = value;
    if (connection.owner.kind === 'hub_public') this.publicCache.set(ownerKey(connection.owner), value);
    this.publish(value);
  }

  private async refresh(connection: PlacementConnection, outcome: PlacementWriteOutcome = 'ready'): Promise<void> {
    if (connection.reading || connection.writing) {
      connection.invalidated = true;
      return;
    }
    connection.reading = true;
    this.publishStatus('loading');
    try {
      do {
        connection.invalidated = false;
        let value: UIPlacementRead | undefined;
        let fallback: UIPlacementEditorStatus = 'unavailable';
        try {
          value = decodePlacementRead(await connection.read(), connection.owner);
        } catch (error) {
          const status = (error as PlacementFailure | undefined)?.status;
          if (status === 404 || status === 405 || status === 501) fallback = 'legacy';
        }
        if (this.active !== connection || !connection.available) return;
        if (!connection.invalidated) {
          if (value) this.accept(connection, value);
          else connection.current = undefined;
          this.publishStatus(value ? outcome : fallback);
        }
      } while (connection.invalidated);
    } finally {
      connection.reading = false;
    }
  }
}
