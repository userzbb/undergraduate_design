// Theme preference: light, dark or follow the system. Switching the theme
// only flips documentElement[data-theme]; all colours come from tokens.css.

import { PREF_KEYS, readPref, writePref } from "./prefs";

export type ThemePref = "system" | "light" | "dark";
const listeners = new Set<() => void>();

export function readTheme(): ThemePref {
  const saved = readPref(PREF_KEYS.theme);
  if (saved === "light" || saved === "dark") return saved;
  return "system";
}

export function applyTheme(pref: ThemePref): void {
  const root = document.documentElement;
  if (pref === "system") {
    delete root.dataset.theme;
  } else {
    root.dataset.theme = pref;
  }
  writePref(PREF_KEYS.theme, pref === "system" ? null : pref);
  listeners.forEach((fn) => fn());
}

export function subscribeTheme(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export function resolveIsDark(pref: ThemePref): boolean {
  if (pref === "dark") return true;
  if (pref === "light") return false;
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}
