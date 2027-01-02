// Minimal typings for the objects Wails v2 injects into the webview.
// Only the bound methods this UI actually calls are declared.

import type { ASRServiceState, ConfigView, PresetView, SourceInfo, UIState } from "./lib/types";

export interface WailsAppBindings {
  SelectFile(): Promise<SourceInfo>;
  SetBoardAddress(addr: string): Promise<void>;
  SetMode(mode: string): Promise<void>;
    SetLocalASRURL(url: string): Promise<void>;
    SetASRModel(model: string): Promise<void>;
  CheckLocalASR(): Promise<void>;
  ResetSettings(): Promise<void>;
  GetASRManagerState(): Promise<ASRServiceState>;
  StartLocalASR(): Promise<void>;
  StopLocalASR(): Promise<void>;
  PickASRFolder(): Promise<string>;
  SaveASRSettings(asrDir: string): Promise<void>;
  Start(): Promise<void>;
  Pause(): Promise<void>;
  Resume(): Promise<void>;
  Stop(): Promise<void>;
  SetConfig(view: ConfigView): Promise<void>;
  SetNoiseLearn(): Promise<void>;
  SetASRLanguage(lang: string): Promise<void>;
  GetPresets(): Promise<PresetView[]>;
  GetState(): Promise<UIState>;
}

export interface WailsRuntime {
  EventsOn(eventName: string, callback: (...data: unknown[]) => void): () => void;
  EventsOff(eventName: string, ...additionalEventNames: string[]): void;
}

declare global {
  interface Window {
    go?: { main?: { App?: WailsAppBindings } };
    runtime?: WailsRuntime;
  }
}

export {};
