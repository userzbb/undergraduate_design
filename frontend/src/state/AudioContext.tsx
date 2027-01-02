import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createBackend, errorMessage, type Backend } from "../lib/bridge";
import { cloneConfig, configsEqual, normalizeConfig } from "../lib/config";
import type { ConfigView, PresetView, RunMode, UIState } from "../lib/types";

interface Store {
  state: UIState | null;
  saved: ConfigView | null;
  draft: ConfigView | null;
}

export interface AudioController {
  backend: Backend;
  state: UIState | null;
  presets: PresetView[];
  loadError: string;
  actionError: string;
  dismissActionError: () => void;
  busy: string | null;
  draft: ConfigView | null;
  dirty: boolean;
  updateDraft: (updater: (prev: ConfigView) => ConfigView) => void;
  resetDraft: () => void;
  applyDraft: () => Promise<void>;
  selectFile: () => Promise<void>;
  setBoardAddress: (addr: string) => Promise<void>;
  setMode: (mode: RunMode) => Promise<void>;
  setLocalASRURL: (url: string) => Promise<void>;
  checkLocalASR: () => Promise<void>;
  resetSettings: () => Promise<void>;
  start: () => Promise<void>;
  pause: () => Promise<void>;
  resume: () => Promise<void>;
  stop: () => Promise<void>;
  setNoiseLearn: () => Promise<void>;
  setASRLanguage: (lang: string) => Promise<void>;
}

const AudioContext = createContext<AudioController | null>(null);

export function AudioProvider({ children }: { children: ReactNode }) {
  const [backend] = useState<Backend>(() => createBackend());
  const [store, setStore] = useState<Store>({ state: null, saved: null, draft: null });
  const [presets, setPresets] = useState<PresetView[]>([]);
  const [loadError, setLoadError] = useState("");
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const storeRef = useRef(store);
  storeRef.current = store;

  const receive = useCallback((next: UIState) => {
    setStore((prev) => {
      const incoming = normalizeConfig(next.config);
      if (!prev.saved) {
        return { state: next, saved: incoming, draft: cloneConfig(incoming) };
      }
      if (configsEqual(prev.saved, incoming)) {
        return { ...prev, state: next };
      }
      // The applied configuration changed underneath the draft (for example
      // Start resets denoise). Follow it unless the user has unsaved edits.
      const draftClean = prev.draft ? configsEqual(prev.draft, prev.saved) : true;
      return {
        state: next,
        saved: incoming,
        draft: draftClean ? cloneConfig(incoming) : prev.draft,
      };
    });
  }, []);

  useEffect(() => {
    let alive = true;
    let unsubscribe: (() => void) | null = null;
    (async () => {
      try {
        const initial = await backend.getState();
        if (!alive) return;
        receive(initial);
        unsubscribe = backend.onState((next) => {
          if (alive) receive(next);
        });
        const list = await backend.getPresets();
        if (alive) setPresets(list);
      } catch (err) {
        if (alive) setLoadError(errorMessage(err));
      }
    })();
    return () => {
      alive = false;
      if (unsubscribe) unsubscribe();
    };
  }, [backend, receive]);

  const run = useCallback(
    async (name: string, fn: () => Promise<unknown>) => {
      setBusy(name);
      setActionError("");
      try {
        await fn();
      } catch (err) {
        setActionError(errorMessage(err));
      } finally {
        setBusy((current) => (current === name ? null : current));
      }
    },
    [],
  );

  const updateDraft = useCallback((updater: (prev: ConfigView) => ConfigView) => {
    setStore((prev) => (prev.draft ? { ...prev, draft: updater(cloneConfig(prev.draft)) } : prev));
  }, []);

  const resetDraft = useCallback(() => {
    setStore((prev) => (prev.saved ? { ...prev, draft: cloneConfig(prev.saved) } : prev));
  }, []);

  const applyDraft = useCallback(async () => {
    const current = storeRef.current.draft;
    if (!current) return;
    const view = normalizeConfig(current);
    await run("apply", async () => {
      await backend.setConfig(view);
      setStore((prev) => ({ ...prev, saved: cloneConfig(view) }));
    });
  }, [backend, run]);

  const value = useMemo<AudioController>(() => {
    const saved = store.saved;
    const draft = store.draft;
    return {
      backend,
      state: store.state,
      presets,
      loadError,
      actionError,
      dismissActionError: () => setActionError(""),
      busy,
      draft,
      dirty: !!(saved && draft && !configsEqual(draft, saved)),
      updateDraft,
      resetDraft,
      applyDraft,
      selectFile: () => run("selectFile", () => backend.selectFile()),
      setBoardAddress: (addr) => run("boardAddress", () => backend.setBoardAddress(addr)),
      setMode: (mode) => run("mode", () => backend.setMode(mode)),
      setLocalASRURL: (url) => run("asrUrl", () => backend.setLocalASRURL(url)),
      checkLocalASR: () => run("asrCheck", () => backend.checkLocalASR()),
      resetSettings: () => run("resetSettings", () => backend.resetSettings()),
      start: () => run("start", () => backend.start()),
      pause: () => run("pause", () => backend.pause()),
      resume: () => run("resume", () => backend.resume()),
      stop: () => run("stop", () => backend.stop()),
      setNoiseLearn: () => run("noiseLearn", () => backend.setNoiseLearn()),
      setASRLanguage: (lang) => run("language", () => backend.setASRLanguage(lang)),
    };
  }, [
    applyDraft,
    backend,
    busy,
    loadError,
    presets,
    resetDraft,
    run,
    store,
    updateDraft,
    actionError,
  ]);

  return <AudioContext.Provider value={value}>{children}</AudioContext.Provider>;
}

export function useAudio(): AudioController {
  const ctx = useContext(AudioContext);
  if (!ctx) throw new Error("useAudio must be used inside AudioProvider");
  return ctx;
}
