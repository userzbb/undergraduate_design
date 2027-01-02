// UI preferences stored in localStorage. Only purely visual / navigation
// preferences live here (theme, sidebar width, last page); application
// settings (mode, addresses, language, DSP config) are persisted by the Go
// backend in settings.json (or mirrored to localStorage by the browser
// preview backend). All keys share the "audio-link:" namespace and are
// versioned so a future format change can discard stale values safely.

export const UI_PREFS_VERSION = "1";
const VERSION_KEY = "audio-link:uiVersion";

export const PREF_KEYS = {
  theme: "audio-link:theme",
  sidebarWidth: "audio-link:sidebarWidth",
  lastPage: "audio-link:lastPage",
} as const;

function ensurePrefsVersion(): void {
  try {
    if (localStorage.getItem(VERSION_KEY) !== UI_PREFS_VERSION) {
      for (const key of Object.values(PREF_KEYS)) localStorage.removeItem(key);
      localStorage.setItem(VERSION_KEY, UI_PREFS_VERSION);
    }
  } catch {
    // localStorage unavailable: every read falls back to defaults
  }
}

export function readPref(key: string): string | null {
  ensurePrefsVersion();
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function writePref(key: string, value: string | null): void {
  ensurePrefsVersion();
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    // quota / privacy mode: keep the in-memory value only
  }
}

export function readJsonPref<T>(key: string, parse: (raw: unknown) => T | null, fallback: T): T {
  const raw = readPref(key);
  if (raw === null) return fallback;
  try {
    const parsed: unknown = JSON.parse(raw);
    const value = parse(parsed);
    return value === null ? fallback : value;
  } catch {
    return fallback;
  }
}

export function writeJsonPref(key: string, value: unknown): void {
  try {
    writePref(key, JSON.stringify(value));
  } catch {
    // ignore serialization issues
  }
}
