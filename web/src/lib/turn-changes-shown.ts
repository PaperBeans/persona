// Settings › Agents › "Changed files after each reply" (the owner, 2026-12-03): whether a finished Agent exchange ends with
// the card of the files it changed (views/chat/TurnChanges.tsx). Off by default, kept in this browser; off, the card is
// neither drawn nor counted.
import { useSyncExternalStore } from "react";

const KEY = "persona.turnChanges";
const listeners = new Set<() => void>();
let watching = false;

export function turnChangesShown(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

export function setTurnChangesShown(on: boolean): void {
  try {
    if (on) localStorage.setItem(KEY, "1");
    else localStorage.removeItem(KEY);
  } catch {
    // storage unavailable: nothing is kept, the default (off) stays
  }
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  // one listener for every exchange on the page: another tab changed it
  if (!watching && typeof window !== "undefined") {
    watching = true;
    window.addEventListener("storage", (e) => e.key === KEY && listeners.forEach((f) => f()));
  }
  return () => { listeners.delete(l); };
}

export function useTurnChangesShown(): boolean {
  return useSyncExternalStore(subscribe, turnChangesShown, () => false);
}
