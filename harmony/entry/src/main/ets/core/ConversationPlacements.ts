import { harmonyPlacementRows, placementVisibilityPatch, projectUIPlacements } from './UIPlacementProjection';
import type { UIPlacementChoice, UIPlacementFormFactor, UIPlacementRegion, UIPlacementRow } from './UIPlacementProjection';
import type { UIPlacementRead } from './UIPlacementsLegacyCompat';
import type { UIPlacementEditorStatus } from './UIPlacementReads';
import type { UIPlacementPatch, UIPlacementVisibility } from '../models/UIPlacementsWire';

export type ConversationHeaderAction = 'core/conversation.new-chat' | 'core/conversation.share' |
  'core/conversation.ask-on-side' | 'core/conversation.export' | 'core/conversation.topics' |
  'core/conversation.files' | 'core/conversation.terminal';

export interface ConversationHeaderBinding {
  id: ConversationHeaderAction;
  menuID: string;
  label: string;
  compactOnly: boolean;
  defaultVisibility: UIPlacementVisibility;
}

export const NEW_CHAT_PLACEMENT: ConversationHeaderAction = 'core/conversation.new-chat';
export const TOPICS_PLACEMENT: ConversationHeaderAction = 'core/conversation.topics';

const headerID = 'core/conversation.header';
const HEADER_ACTIONS: readonly ConversationHeaderBinding[] = [
  { id: NEW_CHAT_PLACEMENT, menuID: 'chat.actions.new_chat', label: 'new_chat', compactOnly: false, defaultVisibility: 'pinned' },
  { id: 'core/conversation.share', menuID: 'chat.actions.share', label: 'assistant_share_title', compactOnly: false, defaultVisibility: 'more' },
  { id: 'core/conversation.ask-on-side', menuID: 'chat.actions.ask_side', label: 'ask_on_side', compactOnly: false, defaultVisibility: 'more' },
  { id: 'core/conversation.export', menuID: 'chat.actions.export', label: 'export_chat', compactOnly: false, defaultVisibility: 'more' },
  { id: TOPICS_PLACEMENT, menuID: 'chat.actions.topics', label: 'topics_title', compactOnly: false, defaultVisibility: 'more' },
  { id: 'core/conversation.files', menuID: 'session.mode.files', label: 'files', compactOnly: true, defaultVisibility: 'more' },
  { id: 'core/conversation.terminal', menuID: 'session.mode.terminal', label: 'terminal', compactOnly: true, defaultVisibility: 'more' },
];

export function conversationHeaderBinding(menuID: string): ConversationHeaderBinding | undefined {
  return HEADER_ACTIONS.find((action: ConversationHeaderBinding) => action.menuID === menuID);
}

function headerActions(formFactor: UIPlacementFormFactor): ConversationHeaderBinding[] {
  return HEADER_ACTIONS.filter((action: ConversationHeaderBinding) => formFactor === 'compact' || !action.compactOnly);
}

function headerRegion(actions: ConversationHeaderBinding[]): UIPlacementRegion {
  return { id: headerID, entries: actions.map((action: ConversationHeaderBinding) => action.id), variants: [] };
}

export interface ConversationHeaderLayout {
  // Defaults cover entries that were already shown natively before the Hub accepted a binding.
  visibility: Map<ConversationHeaderAction, UIPlacementVisibility>;
  pinned: ConversationHeaderAction[];
  limit: number;
}

export function conversationHeaderLayout(read: UIPlacementRead | undefined, formFactor: UIPlacementFormFactor): ConversationHeaderLayout {
  const actions = headerActions(formFactor);
  const projection = read ? projectUIPlacements(read.layout, read.recommendation, headerRegion(actions), formFactor) : undefined;
  const visibility = new Map<ConversationHeaderAction, UIPlacementVisibility>();
  for (const action of actions) visibility.set(action.id, action.defaultVisibility);
  const pinned: ConversationHeaderAction[] = [];
  for (const entry of projection?.entries ?? []) {
    const action = actions.find((candidate: ConversationHeaderBinding) => candidate.id === entry.id);
    if (action && entry.visibility) {
      visibility.set(action.id, entry.visibility);
      if (entry.visibility === 'pinned') pinned.push(action.id);
    }
  }
  if (visibility.get(NEW_CHAT_PLACEMENT) === 'pinned' && !pinned.includes(NEW_CHAT_PLACEMENT)) {
    pinned.unshift(NEW_CHAT_PLACEMENT);
  }
  // These are the additional native title slots available alongside navigation and More.
  const capacity = formFactor === 'compact' ? 1 : 2;
  return { visibility, pinned, limit: Math.min(projection?.limit ?? capacity, capacity) };
}

export function conversationHeaderRows(read: UIPlacementRead | undefined, formFactor: UIPlacementFormFactor,
  status: UIPlacementEditorStatus): UIPlacementRow[] {
  const actions = headerActions(formFactor);
  return harmonyPlacementRows(read, headerRegion(actions), formFactor, status,
    actions.map((entry: ConversationHeaderBinding) => ({
      id: entry.id, label: entry.label, defaultVisibility: entry.defaultVisibility,
    })));
}

export function conversationHeaderPatch(read: UIPlacementRead, formFactor: UIPlacementFormFactor,
  id: ConversationHeaderAction, choice: UIPlacementChoice): UIPlacementPatch | undefined {
  return placementVisibilityPatch(read, headerRegion(headerActions(formFactor)), formFactor, id, choice);
}
