// Typed wrapper around the Wails v2 bindings injected into the webview.
// In a plain browser (vite dev / ?preview=1) the preview backend stands in.

import type { ASRServiceState, ConfigView, PresetView, RunMode, SourceInfo, UIState } from "./types";
import type { WailsAppBindings } from "../wails";
import { createPreviewBackend } from "./previewBackend";

export interface Backend {
  readonly preview: boolean;
  getState(): Promise<UIState>;
  getPresets(): Promise<PresetView[]>;
  selectFile(): Promise<SourceInfo>;
  setBoardAddress(addr: string): Promise<void>;
  setMode(mode: RunMode): Promise<void>;
  setLocalASRURL(url: string): Promise<void>;
  setASRModel(model: string): Promise<void>;
  checkLocalASR(): Promise<void>;
  resetSettings(): Promise<void>;
  getASRManagerState(): Promise<ASRServiceState>;
  startLocalASR(): Promise<void>;
  stopLocalASR(): Promise<void>;
  pickASRFolder(): Promise<string>;
  saveASRSettings(asrDir: string): Promise<void>;
  onASRService(cb: (state: ASRServiceState) => void): () => void;
  start(): Promise<void>;
  pause(): Promise<void>;
  resume(): Promise<void>;
  stop(): Promise<void>;
  setConfig(view: ConfigView): Promise<void>;
  setNoiseLearn(): Promise<void>;
  setASRLanguage(lang: string): Promise<void>;
  onState(cb: (s: UIState) => void): () => void;
}

export function errorMessage(err: unknown): string {
  if (typeof err === "string") return err;
  if (err instanceof Error) return err.message;
  if (err && typeof err === "object" && "message" in err && typeof err.message === "string") {
    return err.message;
  }
  return String(err);
}

function wailsBackend(app: WailsAppBindings): Backend {
  return {
    preview: false,
    getState: () => app.GetState(),
    getPresets: () => app.GetPresets(),
    selectFile: () => app.SelectFile(),
    setBoardAddress: (addr) => app.SetBoardAddress(addr),
    setMode: (mode) => app.SetMode(mode),
    setLocalASRURL: (url) => app.SetLocalASRURL(url),
    setASRModel: (model) => app.SetASRModel(model),
    checkLocalASR: () => app.CheckLocalASR(),
    resetSettings: () => app.ResetSettings(),
    getASRManagerState: () => app.GetASRManagerState(),
    startLocalASR: () => app.StartLocalASR(),
    stopLocalASR: () => app.StopLocalASR(),
    pickASRFolder: () => app.PickASRFolder(),
    saveASRSettings: (asrDir) => app.SaveASRSettings(asrDir),
    onASRService(cb) {
      const runtime = window.runtime;
      if (!runtime) return () => {};
      return runtime.EventsOn("asr-service", (...data: unknown[]) => {
        const payload = data[0];
        if (payload && typeof payload === "object") cb(payload as ASRServiceState);
      });
    },
    start: () => app.Start(),
    pause: () => app.Pause(),
    resume: () => app.Resume(),
    stop: () => app.Stop(),
    setConfig: (view) => app.SetConfig(view),
    setNoiseLearn: () => app.SetNoiseLearn(),
    setASRLanguage: (lang) => app.SetASRLanguage(lang),
    onState(cb) {
      const runtime = window.runtime;
      if (!runtime) return () => {};
      return runtime.EventsOn("audio-state", (...data: unknown[]) => {
        const payload = data[0];
        if (payload && typeof payload === "object") cb(payload as UIState);
      });
    },
  };
}

function unavailableBackend(): Backend {
  const fail = (): Promise<never> => Promise.reject(new Error("未检测到 Wails 后端，请在 audio-link 桌面应用中打开"));
  return {
    preview: false,
    getState: fail,
    getPresets: () => Promise.resolve([]),
    selectFile: fail,
    setBoardAddress: fail,
    setMode: fail,
    setLocalASRURL: fail,
    setASRModel: fail,
    checkLocalASR: fail,
    resetSettings: fail,
    getASRManagerState: fail,
    startLocalASR: fail,
    stopLocalASR: fail,
    pickASRFolder: fail,
    saveASRSettings: fail,
    onASRService: () => () => {},
    start: fail,
    pause: fail,
    resume: fail,
    stop: fail,
    setConfig: fail,
    setNoiseLearn: fail,
    setASRLanguage: fail,
    onState: () => () => {},
  };
}

export function createBackend(): Backend {
  const app = window.go?.main?.App;
  if (app) return wailsBackend(app);
  const previewRequested =
    new URLSearchParams(window.location.search).has("preview") || import.meta.env.DEV;
  if (previewRequested) return createPreviewBackend();
  return unavailableBackend();
}
