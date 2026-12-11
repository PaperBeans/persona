import { existsSync, readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { composerActionsPlacementBinding } from "../views/chat/composer-actions-placements";
import { conversationHeaderPlacementBinding } from "../views/chat/conversation-header-placements";
import { messageFooterPlacementBinding } from "../views/chat/message-footer-placements";
import { selectionToolbarPlacementBinding } from "../views/chat/selection-toolbar-placements";
import { inboxListToolbarPlacementBinding } from "../views/inbox/inbox-list-toolbar-placements";
import { mobileTabBarPlacementBinding } from "../views/phone-tab-bar-placements";
import { filePreviewToolbarPlacementBinding } from "../views/session/files/file-preview-toolbar-placements";
import { sidebarConversationsPlacementBinding, sidebarHeaderPlacementBinding } from "../views/sidebar-placements";
import { WEB_UI_PLACEMENT_REGISTRY, type WebUIPlacementRegion } from "./ui-placements-registry";

const repoFile = (name: string) => new URL(`../../../${name}`, import.meta.url);
const readJSON = (name: string) => JSON.parse(readFileSync(repoFile(name), "utf8"));
const inventory: Record<string, { status: "pending" | "migrated"; hosts: { web?: string[] } }> =
  readJSON("scripts/ci/ui_placement_regions.json");
const webAreas = Object.entries(inventory).filter(([, area]) => area.hosts.web?.length);
const regions: WebUIPlacementRegion[] = Object.values(WEB_UI_PLACEMENT_REGISTRY).flat();
const schema = readJSON("schema/wire/ui-placements.schema.json").$defs;
const regionIDPattern = new RegExp(schema.UIPlacementRegionID.pattern);
const entryIDPattern = new RegExp(schema.UIPlacementID.pattern);
const entryID = (entry: string | { id: string }) => typeof entry === "string" ? entry : entry.id;
const allRegistryEntryIDs = new Set(
  regions.flatMap((region) => ("entries" in region ? region.entries.map(entryID) : [])),
);

// Keep the composition root tied to the declarations the hosts actually consume.
const boundHosts: Readonly<Record<string, { region: string; entries: Readonly<Record<string, unknown>> }>> = {
  "core/composer.actions:web/src/views/chat/Composer.tsx": composerActionsPlacementBinding,
  "core/composer.actions:web/src/views/chat/ComposerPanel.tsx": composerActionsPlacementBinding,
  "core/composer.actions:web/src/views/chat/ContextMeter.tsx": composerActionsPlacementBinding,
  "core/conversation.header:web/src/views/chat/ChatHeaderActions.tsx": conversationHeaderPlacementBinding,
  "core/files.preview-toolbar:web/src/views/session/files/FileView.tsx": filePreviewToolbarPlacementBinding,
  "core/inbox.list-toolbar:web/src/views/inbox/Inbox.tsx": inboxListToolbarPlacementBinding,
  "core/inbox.list-toolbar:web/src/views/inbox/InboxList.tsx": inboxListToolbarPlacementBinding,
  "core/message.footer:web/src/views/chat/MessageActions.tsx": messageFooterPlacementBinding,
  "core/message.footer:web/src/views/chat/ReplyBar.tsx": messageFooterPlacementBinding,
  "core/message.selection-toolbar:web/src/views/chat/CommentBar.tsx": selectionToolbarPlacementBinding,
  "core/navigation.mobile-tab-bar:web/src/views/PhoneTabBar.tsx": mobileTabBarPlacementBinding,
  "core/navigation.sidebar-conversations:web/src/views/Sidebar.tsx": sidebarConversationsPlacementBinding,
  "core/navigation.sidebar-header:web/src/views/AssistantSwitcherMenu.tsx": sidebarHeaderPlacementBinding,
  "core/navigation.sidebar-header:web/src/views/Sidebar.tsx": sidebarHeaderPlacementBinding,
};

describe("Web placement composition root", () => {
  it("accounts for each and only each audited Web area and resolves all of its source hosts", () => {
    expect(Object.keys(WEB_UI_PLACEMENT_REGISTRY).sort()).toEqual(webAreas.map(([key]) => key).sort());
    const sourceHosts = new Set(webAreas.flatMap(([, area]) => area.hosts.web!));
    for (const path of sourceHosts) expect(existsSync(repoFile(path)), path).toBe(true);
  });

  it("issues unique region and entry IDs in the wire namespaces", () => {
    const ids = new Set<string>();
    const verify = (id: string, pattern: RegExp) => {
      expect(id).toMatch(pattern);
      expect(id).toMatch(/^(core\/[^/]+|module\/[^/]+\/[^/]+)$/);
      expect(ids.has(id), `Duplicate placement ID ${id}`).toBe(false);
      ids.add(id);
    };
    for (const region of regions) {
      verify(region.id, regionIDPattern);
      if ("entries" in region) region.entries.forEach((entry) => verify(entryID(entry), entryIDPattern));
    }
  });

  it("reconciles ratcheted hosts and each bound entry in both directions", () => {
    const migrated = new Map<string, { region: string; entries?: string[]; status: "pending" | "migrated" }>();
    for (const [area, containers] of Object.entries(WEB_UI_PLACEMENT_REGISTRY)) {
      const audit = inventory[area];
      const auditedHosts = new Set(audit.hosts.web ?? []);
      const declaredHosts: string[] = [];
      for (const region of containers) {
        if (!("migratedHosts" in region) || !region.migratedHosts) continue;
        for (const path of region.migratedHosts) {
          const key = `${region.id}:${path}`;
          expect(migrated.has(key), `Duplicate consumer ${key}`).toBe(false);
          expect(auditedHosts.has(path), `${path} must belong to audited area ${area}`).toBe(true);
          expect(existsSync(repoFile(path)), path).toBe(true);
          migrated.set(key, {
            region: region.id,
            entries: "entries" in region ? region.entries.map(entryID) : undefined,
            status: audit.status,
          });
          declaredHosts.push(path);
        }
      }
      if (audit.status === "migrated") {
        expect(declaredHosts.sort(), area).toEqual([...audit.hosts.web!].sort());
      }
    }
    expect([...migrated.keys()].sort()).toEqual(Object.keys(boundHosts).sort());
    for (const [key, binding] of Object.entries(boundHosts)) {
      const declaration = migrated.get(key);
      expect(declaration?.region, key).toBe(binding.region);
      const boundEntries = Object.keys(binding.entries).sort();
      if (declaration?.status === "migrated" && declaration.entries) {
        expect(declaration.entries.sort(), key).toEqual(boundEntries);
      } else {
        for (const id of boundEntries) {
          expect(allRegistryEntryIDs.has(id), `${key} unregistered entry ${id}`).toBe(true);
        }
      }
    }
  });

  it("keeps existing navigation attributes under the navigation owner", () => {
    const legacy = regions.flatMap((region) => "owner" in region && region.owner === "navigation"
      ? [[region.kind, region.field]]
      : []);
    expect(legacy.sort()).toEqual([
      ["grouped_nav", "pages"], ["ordered_items", "overview"],
    ]);
  });
});
