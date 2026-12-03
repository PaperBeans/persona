// @vitest-environment jsdom
// "Send to main chat" on a reply in a Persona conversation's side chat (lib/side-chat.ts): the reply goes into the
// parent conversation's composer as a context card, never sent; only a side chat offers it.
import { beforeAll, describe, expect, it } from "vitest";
import { initI18n, t } from "../../i18n";
import { getContexts } from "../../lib/links";
import type { ChatActions } from "./chat-actions";
import { sendToParentActions } from "./ReplyBar";

const chat: ChatActions = { draftKey: "m/aside", canCompose: true, speaker: "Persona", title: "Side question", images: () => [] };

beforeAll(async () => {
  await initI18n("en");
});

describe("sendToParentActions", () => {
  it("is offered only in a side chat, for a reply with words", () => {
    expect(sendToParentActions("Answer", chat)).toEqual([]);
    expect(sendToParentActions("   ", { ...chat, parent: { draftKey: "m/main", main: true, title: "" } })).toEqual([]);
    expect(sendToParentActions("Answer", null)).toEqual([]);
  });

  it("names the main chat, else the parent's title, else a plain parent", () => {
    const label = (parent: NonNullable<ChatActions["parent"]>) => sendToParentActions("Answer", { ...chat, parent })[0].label;
    expect(label({ draftKey: "m/main", main: true, title: "Persona" })).toBe(t("chat-teampanel.send_to_main"));
    expect(label({ draftKey: "m/c", main: false, title: "Trip plan" })).toBe(t("chat-teampanel.send_to_chat", { title: "Trip plan" }));
    expect(label({ draftKey: "m/c", main: false, title: "" })).toBe(t("chat-teampanel.send_to_parent"));
  });

  it("puts the reply's full text in the parent's composer as context", async () => {
    const [action] = sendToParentActions("Short", { ...chat, parent: { draftKey: "m/main", main: true, title: "" } }, () => Promise.resolve("Full answer"));
    action.onSelect();
    await new Promise((r) => setTimeout(r, 0));
    const ctx = getContexts("m/main");
    expect(ctx).toHaveLength(1);
    expect(ctx[0]).toMatchObject({ kind: "context", text: "Full answer" });
    expect(getContexts("m/aside")).toEqual([]);
  });
});
