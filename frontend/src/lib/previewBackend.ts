// Browser preview backend. Only used outside Wails (vite dev or ?preview=1)
// so the interface can be inspected and screenshotted without a board. It
// mirrors the Go App contract, including validation errors and the 20 Hz
// "audio-state" stream, with synthetic audio/spectrum/subtitles.

import type {
  ASRLanguage,
  ASRModel,
  ASRRecord,
  ASRServiceState,
  ConfigView,
  PresetView,
  RunMode,
  StageView,
  UIState,
} from "./types";
import { ASR_MODEL_OPTIONS } from "./types";
import { SPECTRUM_BINS } from "./format";
import { cloneConfig } from "./config";
import type { Backend } from "./bridge";
import {
  capLiveTail,
  captionKey,
  captionsNearDuplicate,
  mergeTranscript,
  pendingTranscript,
  splitSentences,
} from "./transcript";

const PREVIEW_LOCAL_ASR = "http://127.0.0.1:8765";
const PREVIEW_SETTINGS_KEY = "audio-link:previewSettings";
const PREVIEW_SETTINGS_VERSION = 1;

// Application settings persisted by the browser preview backend, mirroring
// the Go backend's settings.json (mode, board, ASR URL/folder/language, DSP
// config).
interface PreviewSettings {
  version: number;
  mode: RunMode;
  board: string;
  localAsrUrl: string;
  asrDir: string;
  asrModel: ASRModel;
  asrLanguage: ASRLanguage;
  config: ConfigView;
}

function isASRModel(value: unknown): value is ASRModel {
  return typeof value === "string" && ASR_MODEL_OPTIONS.some((o) => o.value === value);
}

// Preview-only folder validation: the browser cannot inspect the filesystem,
// so a path whose final segment is "asr" stands in for the asr/ project.
function isPreviewASRDir(path: string): boolean {
  const trimmed = path.trim();
  return trimmed.length > 0 && /(^|[\\/])asr[\\/]?$/i.test(trimmed);
}

function defaultPreviewConfig(): ConfigView {
  return {
    preset: "bypass",
    vocal: false,
    denoise: false,
    denoiseStrength: 0,
    asr: false,
    asrVocalSource: false,
    hwAccel: false,
    stages: [],
  };
}

function clampNum(value: unknown, min: number, max: number, fallback: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, value));
}

function sanitizePreviewConfig(value: unknown): ConfigView {
  const out = defaultPreviewConfig();
  if (!value || typeof value !== "object" || Array.isArray(value)) return out;
  const obj = value as Record<string, unknown>;
  const preset = typeof obj.preset === "string" ? obj.preset : "";
  out.preset = PRESETS.some((p) => p.id === preset) ? preset : "custom";
  out.vocal = obj.vocal === true;
  out.denoise = obj.denoise === true;
  out.denoiseStrength = Math.round(clampNum(obj.denoiseStrength, 0, 100, 0));
  out.asr = obj.asr === true;
  out.asrVocalSource = obj.asrVocalSource === true;
  out.hwAccel = obj.hwAccel === true;
  if (Array.isArray(obj.stages)) {
    for (const raw of obj.stages.slice(0, 6)) {
      if (!raw || typeof raw !== "object" || Array.isArray(raw)) continue;
      const st = raw as Record<string, unknown>;
      const type = clampNum(st.type, 0, 5, -1);
      if (!Number.isInteger(type) || type < 0) continue;
      const fcHz = clampNum(st.fcHz, 20, 20000, NaN);
      const q = clampNum(st.q, 0.1, 20, NaN);
      const gainDb = clampNum(st.gainDb, -24, 24, NaN);
      if (!Number.isFinite(fcHz) || !Number.isFinite(q) || !Number.isFinite(gainDb)) continue;
      out.stages = out.stages ?? [];
      out.stages.push({
        enabled: st.enabled !== false,
        type,
        typeName: ["LP", "HP", "BP", "PEQ", "LOWSHELF", "HIGHSHELF"][type],
        fcHz,
        q,
        gainDb,
      });
    }
  }
  return out;
}

function loadPreviewSettings(): PreviewSettings | null {
  try {
    const raw = localStorage.getItem(PREVIEW_SETTINGS_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
    const obj = parsed as Record<string, unknown>;
    if (obj.version !== PREVIEW_SETTINGS_VERSION) return null;
    const mode: RunMode = obj.mode === "local" ? "local" : "board";
    const board =
      typeof obj.board === "string" && /^[^\s:]+:\d{1,5}$/.test(obj.board) ? obj.board : DEFAULT_BOARD;
    const localAsrUrl =
      typeof obj.localAsrUrl === "string" && /^https?:\/\/[^\s/]+$/i.test(obj.localAsrUrl)
        ? obj.localAsrUrl
        : PREVIEW_LOCAL_ASR;
    const asrDir = typeof obj.asrDir === "string" && isPreviewASRDir(obj.asrDir) ? obj.asrDir.trim() : "";
    const asrModel: ASRModel = isASRModel(obj.asrModel) ? obj.asrModel : "large-v3";
    const lang: ASRLanguage = obj.asrLanguage === "zh" || obj.asrLanguage === "en" ? obj.asrLanguage : "auto";
    return {
      version: PREVIEW_SETTINGS_VERSION,
      mode,
      board,
      localAsrUrl,
      asrDir,
      asrModel,
      asrLanguage: lang,
      config: sanitizePreviewConfig(obj.config),
    };
  } catch {
    return null;
  }
}

const DEFAULT_BOARD = "192.168.7.2:9100";

function stage(type: number, fcHz: number, q: number, gainDb: number): StageView {
  const names: Record<number, string> = {
    0: "LP",
    1: "HP",
    2: "BP",
    3: "PEQ",
    4: "LOWSHELF",
    5: "HIGHSHELF",
  };
  return { enabled: true, type, typeName: names[type] ?? "LP", fcHz, q, gainDb };
}

const PRESETS: PresetView[] = [
  { id: "bypass", name: "Bypass", stages: [] },
  { id: "lowpass_1k", name: "低通 1 kHz", stages: [stage(0, 1000, 0.70710678, 0)] },
  { id: "highpass_200", name: "高通 200 Hz", stages: [stage(1, 200, 0.70710678, 0)] },
  {
    id: "telephone",
    name: "电话带宽",
    stages: [stage(1, 300, 0.70710678, 0), stage(0, 3400, 0.70710678, 0)],
  },
  { id: "bass_boost", name: "低音增强", stages: [stage(4, 120, 0.70710678, 6)] },
  {
    id: "vocal_presence",
    name: "人声增强",
    stages: [stage(1, 80, 0.70710678, 0), stage(3, 2500, 1.0, 4)],
  },
  { id: "custom", name: "自定义", stages: [] },
];

const SENTENCES: Record<"zh" | "en", string[]> = {
  zh: [
    "今天天气不错，我们先用一段测试音频确认整条链路。",
    "人声提取已经开启，中置声道被保留下来。",
    "板卡连接正常，网络往返延迟大约十二毫秒。",
    "降噪学习完成后，可以继续调整滤波器和增益。",
  ],
  en: [
    "The quick brown fox jumps over the lazy dog.",
    "Vocal extraction is active for the current session.",
    "The board link is stable at twelve milliseconds of latency.",
    "Noise reduction is ready after the profile has been learned.",
  ],
};

export function createPreviewBackend(): Backend {
  const listeners = new Set<(s: UIState) => void>();
  let timer: number | null = null;
  let session = 0;
  let tick = 0;
  let ackTimer: number | null = null;
  let learnTimer: number | null = null;
  let asrEvery = 0;
  let asrSeq = 0;
  // Rolling transcript state mirroring internal/local/engine.go.
  let rollText = "";
  let emittedText = "";
  let liveSeq = 0;
  let recentFinalKeys: string[] = [];
  let asrWindowIndex = 0;
  let noiseProfile: number[] = new Array<number>(SPECTRUM_BINS).fill(0);
  let serviceTimer: number | null = null;
  const asrServiceListeners = new Set<(svc: ASRServiceState) => void>();

  const state: UIState = {
    target: DEFAULT_BOARD,
    bindAddr: "0.0.0.0:9101",
    board: DEFAULT_BOARD,
    mode: "board",
    localAddr: "192.168.1.23:9101",
    localAsrUrl: PREVIEW_LOCAL_ASR,
    localAsr: { url: PREVIEW_LOCAL_ASR, ok: false, checked: false, message: "", latencyMs: 0 },
    asrService: {
      state: "stopped",
      message: "本机 ASR 服务未启动",
      asrDir: "",
      configured: false,
      suggestedDir: "",
      localUrl: PREVIEW_LOCAL_ASR,
      boardUrl: "http://192.168.1.23:8765",
      port: 8765,
      model: "large-v3",
      pid: 0,
      logTail: [],
    },
    asrModel: "large-v3",
    session: 0,
    phase: "idle",
    connected: false,
    paused: false,
    rttMs: 0,
    boardMs: 0,
    status: {
      uptimeMs: 0,
      session: 0,
      rxAudioPackets: 0,
      rxLost: 0,
      rxReordered: 0,
      txAudioPackets: 0,
      txDropped: 0,
      processingUsAvg: 0,
      processingUsMax: 0,
      clippedSamples: 0,
      flags: 0,
      configSeq: 0,
      modelVersion: 0,
    },
    haveStatus: false,
    statusFlags: {
      plReady: false,
      noiseReady: false,
      noiseLearning: false,
      asrReady: true,
      streamActive: false,
      denoiseActive: false,
      vocalActive: false,
      asrActive: false,
      hwReady: false,
      hwActive: false,
    },
    configSeq: 0,
    boardConfigSeq: 0,
    configPending: false,
    configPendingSeq: 0,
    lastAck: { refType: 0, refSeq: 0, status: 0, ok: false, timeout: false, message: "", atMs: 0 },
    haveAck: false,
    spectrumSampleIndex: 0,
    spectrum: null,
    haveSpectrum: false,
    asr: {
      resultSeq: 0,
      windowStartMs: 0,
      windowEndMs: 0,
      textLen: 0,
      status: 2,
      flags: 0,
      final: false,
      language: "",
      text: "",
      atMs: 0,
    },
    haveASR: false,
    asrHistory: [],
    levels: { L: 0, R: 0, M: 0, S: 0 },
    txAudioPackets: 0,
    txDataBlocks: 0,
    txZeroBlocks: 0,
    rxAudioPackets: 0,
    rxBlocks: 0,
    rxMissing: 0,
    underruns: 0,
    late: 0,
    duplicate: 0,
    reordered: 0,
    badPackets: 0,
    sessionMismatch: 0,
    sendErrors: 0,
    jitterBuffered: 0,
    jitterStarted: false,
    inputBlocksTotal: 0,
    inputBlocksSent: 0,
    totalTxAudio: 0,
    estimatedLatencyMs: 0,
    lastError: "",
    asrLanguage: "auto",
    source: {
      selected: false,
      path: "",
      name: "",
      format: "",
      decoder: "",
      sampleRate: 0,
      channels: 0,
      frames: 0,
      durationMs: 0,
      blocks: 0,
      mono: false,
      monoWarning: "",
    },
    config: {
      preset: "bypass",
      vocal: false,
      denoise: false,
      denoiseStrength: 0,
      asr: false,
      asrVocalSource: false,
      hwAccel: false,
      stages: [],
    },
    notice: "",
    playerActive: true,
    playerStats: { written: 0, queued: 0, overruns: 0, underruns: 0, paused: false },
  };

  const restored = loadPreviewSettings();
  if (restored) {
    state.mode = restored.mode;
    state.target = restored.mode === "local" ? "local" : restored.board;
    state.bindAddr = restored.mode === "local" ? "" : "0.0.0.0:9101";
    state.board = restored.board;
    state.localAsrUrl = restored.localAsrUrl;
    state.localAsr = { url: restored.localAsrUrl, ok: false, checked: false, message: "", latencyMs: 0 };
    state.asrService = {
      ...state.asrService,
      asrDir: restored.asrDir,
      configured: isPreviewASRDir(restored.asrDir),
      model: restored.asrModel,
    };
    state.asrModel = restored.asrModel;
    state.asrLanguage = restored.asrLanguage;
    state.config = cloneConfig(restored.config);
  }

  const persistPreviewSettings = () => {
    try {
      const data: PreviewSettings = {
        version: PREVIEW_SETTINGS_VERSION,
        mode: state.mode,
        board: state.board,
        localAsrUrl: state.localAsrUrl,
        asrDir: state.asrService.asrDir,
        asrModel: state.asrModel,
        asrLanguage: state.asrLanguage === "zh" || state.asrLanguage === "en" ? state.asrLanguage : "auto",
        config: cloneConfig(state.config),
      };
      localStorage.setItem(PREVIEW_SETTINGS_KEY, JSON.stringify(data));
    } catch {
      // storage unavailable: keep session-only state
    }
  };

  const snapshot = (): UIState => ({
    ...state,
    status: { ...state.status },
    statusFlags: { ...state.statusFlags },
    lastAck: { ...state.lastAck },
    levels: { ...state.levels },
    asr: { ...state.asr },
    asrHistory: (state.asrHistory ?? []).map((r) => ({ ...r })),
    source: { ...state.source },
    config: cloneConfig(state.config),
    playerStats: { ...state.playerStats },
    asrService: {
      ...state.asrService,
      logTail: state.asrService.logTail ? [...state.asrService.logTail] : [],
    },
    spectrum: state.spectrum ? [...state.spectrum] : null,
  });

  const emit = () => {
    const snap = snapshot();
    listeners.forEach((cb) => cb(snap));
  };

  const emitASRService = () => {
    if (!asrServiceListeners.size) return;
    const svc: ASRServiceState = {
      ...state.asrService,
      logTail: state.asrService.logTail ? [...state.asrService.logTail] : [],
    };
    asrServiceListeners.forEach((cb) => cb(svc));
  };

  const active = () =>
    state.phase === "streaming" || state.phase === "paused" || state.phase === "finishing";

  const synthesizeSpectrum = (sampleIndex: number): number[] => {
    const out = new Array<number>(SPECTRUM_BINS);
    const t = sampleIndex / 48000;
    const tilt = 0.55 + 0.15 * Math.sin(t * 1.7);
    for (let k = 0; k < SPECTRUM_BINS; k++) {
      const f = k * 46.875;
      if (f < 30) {
        out[k] = 0;
        continue;
      }
      // Base shelf plus voice-like formants at ~240 Hz, ~760 Hz, ~2.1 kHz.
      let db = -88 + 26 * Math.exp(-f / 900) + 8 * Math.exp(-f / 5200);
      const bump = (fc: number, bw: number, gain: number) =>
        gain * Math.exp(-Math.pow((f - fc) / bw, 2));
      db += bump(240 + 14 * Math.sin(t * 2.3), 70, 30 * tilt);
      db += bump(760 + 40 * Math.sin(t * 1.1), 190, 26 * tilt);
      db += bump(2150, 420, 15 * (0.6 + 0.4 * Math.sin(t * 3.1)));
      db += bump(4200, 900, 6 * (0.5 + 0.5 * Math.sin(t * 1.9 + 1)));
      db += 2.2 * Math.sin(k * 0.21 + t * 4) + 1.4 * Math.sin(k * 0.53 - t * 2.7);
      db -= 26 * Math.exp(-Math.pow((f - 9000) / 2600, 2));
      if (state.config.asr || state.config.vocal) db += bump(1400, 500, 3);
      const mag = Math.round(65535 * Math.pow(10, Math.max(-100, Math.min(0, db)) / 20));
      out[k] = Math.max(0, Math.min(65535, mag));
      if (state.statusFlags.noiseReady) noiseProfile[k] = noiseProfile[k] * 0.9 + out[k] * 0.1;
    }
    return out;
  };

  const resetASRRolling = () => {
    rollText = "";
    emittedText = "";
    liveSeq = 0;
    recentFinalKeys = [];
    asrWindowIndex = 0;
  };

  const appendASRRecord = (rec: ASRRecord) => {
    const hist = [...(state.asrHistory ?? []), rec];
    state.asrHistory = hist.slice(-20);
    state.asr = rec;
    state.haveASR = true;
  };

  const finalSentence = (text: string, lang: "zh" | "en", nowMs: number, startMs: number, endMs: number) => {
    const key = captionKey(text);
    if (key === "" || recentFinalKeys.some((prev) => captionsNearDuplicate(prev, key))) return;
    recentFinalKeys = [...recentFinalKeys, key].slice(-32);
    appendASRRecord({
      resultSeq: ++asrSeq,
      windowStartMs: startMs,
      windowEndMs: endMs,
      textLen: text.length,
      status: 0,
      flags: 1,
      final: true,
      language: lang,
      text,
      atMs: nowMs,
    });
  };

  const removeLiveRecord = () => {
    if (liveSeq === 0) return;
    state.asrHistory = (state.asrHistory ?? []).filter((r) => r.resultSeq !== liveSeq);
    liveSeq = 0;
  };

  // Simulates one 10 s window every 2 s (8 s overlap): each window repeats the
  // previous sentence and adds the next one, so the preview exercises the same
  // rolling merge/dedupe as the local engine. Every 7th window is a simulated
  // silence window and leaves the last caption untouched.
  const pushASR = (nowMs: number) => {
    const lang: "zh" | "en" = state.asrLanguage === "en" ? "en" : "zh";
    const pool = SENTENCES[lang];
    const idx = asrWindowIndex++;
    if (idx > 0 && idx % 7 === 6) return;
    const start = idx * 2000;
    const end = start + 10000;
    const cur = pool[idx % pool.length];
    const prevSent = idx === 0 ? "" : pool[(idx - 1) % pool.length];
    const text = prevSent === "" ? cur : lang === "en" ? `${prevSent} ${cur}` : `${prevSent}${cur}`;
    const merged = mergeTranscript(rollText, text);
    if (merged === "") return;
    const rest = pendingTranscript(emittedText, merged);
    const split = splitSentences(rest);
    const complete = rest.slice(0, split.tailStart).trim();
    let tail = split.tail;
    let emittedLen = merged.length - rest.length + split.tailStart;
    if (complete !== "") {
      removeLiveRecord();
      for (const s of split.sentences) finalSentence(s, lang, nowMs, start, end);
    }
    if (tail !== "") {
      const capped = capLiveTail(tail, 96);
      if (capped.head !== "") {
        if (complete === "") removeLiveRecord();
        finalSentence(capped.head, lang, nowMs, start, end);
        tail = capped.rest;
        if (tail === "") emittedLen = merged.length;
        else {
          const at = merged.lastIndexOf(tail);
          emittedLen = at >= 0 ? at : merged.length - tail.length;
        }
      }
    }
    if (tail !== "") {
      const hist = state.asrHistory ?? [];
      const liveIdx = liveSeq === 0 ? -1 : hist.findIndex((r) => r.resultSeq === liveSeq);
      if (liveIdx >= 0) {
        const rec: ASRRecord = {
          ...hist[liveIdx],
          text: tail,
          textLen: tail.length,
          windowEndMs: Math.max(hist[liveIdx].windowEndMs, end),
          atMs: nowMs,
        };
        const copy = [...hist];
        copy[liveIdx] = rec;
        state.asrHistory = copy;
        state.asr = rec;
        state.haveASR = true;
      } else {
        liveSeq = ++asrSeq;
        appendASRRecord({
          resultSeq: liveSeq,
          windowStartMs: start,
          windowEndMs: end,
          textLen: tail.length,
          status: 0,
          flags: 1,
          final: true,
          language: lang,
          text: tail,
          atMs: nowMs,
        });
      }
    }
    emittedText = merged.slice(0, Math.min(emittedLen, merged.length));
    if (merged.length > 900) {
      const cut = merged.length - 450;
      rollText = merged.slice(cut);
      emittedText = emittedText.length > cut ? emittedText.slice(cut) : "";
    } else {
      rollText = merged;
    }
    state.statusFlags.asrActive = true;
  };

  const applyConfigToBoard = (cfg: ConfigView) => {
    state.statusFlags.vocalActive = cfg.vocal && state.phase !== "idle";
    state.statusFlags.denoiseActive = cfg.denoise && state.statusFlags.noiseReady && active();
    state.statusFlags.asrActive = cfg.asr && state.statusFlags.asrReady && active();
    // Board preview simulates hardware always being available when requested;
    // local mode never uses board PL DSP.
    const hwOn = state.mode === "board" && cfg.hwAccel;
    state.statusFlags.hwReady = hwOn;
    state.statusFlags.hwActive = hwOn && active();
    state.status.configSeq = state.configSeq;
    state.boardConfigSeq = state.configSeq;
    state.status.flags = 0;
  };

  const finishAck = (seq: number, status: number, message: string, nowMs: number) => {
    state.configPending = false;
    state.lastAck = {
      refType: 3,
      refSeq: seq,
      status,
      ok: status === 0,
      timeout: false,
      message,
      atMs: nowMs,
    };
    state.haveAck = true;
    if (status === 0) {
      state.boardConfigSeq = seq;
      applyConfigToBoard(state.config);
    } else {
      state.lastError = message;
    }
    emit();
  };

  const tickOnce = () => {
    if (!listeners.size) return;
    tick++;
    const now = 5000 + tick * 50;
    state.status.uptimeMs = now;
    if (state.phase === "streaming") {
      const step = 10; // 10 × 5 ms blocks per 50 ms
      state.inputBlocksSent = Math.min(state.inputBlocksTotal, state.inputBlocksSent + step);
      state.txAudioPackets += step;
      state.txDataBlocks += step;
      state.txZeroBlocks = Math.max(0, state.inputBlocksSent - state.inputBlocksTotal);
      state.totalTxAudio += step;
      state.rxAudioPackets += step;
      state.rxBlocks += step;
      state.status.rxAudioPackets += step;
      state.status.txAudioPackets += step;
      state.status.rxLost = state.rxMissing;
      state.status.rxReordered = state.reordered;
      state.status.processingUsAvg = 38 + Math.round(4 * Math.sin(tick / 9));
      state.status.processingUsMax = 74;
      state.playerStats.written += step;
      state.playerStats.queued = 2;

      const breath = 0.5 + 0.5 * Math.sin(tick / 7);
      const l = 0.18 + 0.22 * breath + 0.03 * Math.sin(tick / 2.1);
      state.levels = {
        L: l,
        R: l * 0.94,
        M: 0.2 + 0.25 * breath,
        S: 0.05 + 0.04 * breath,
      };
      if (state.config.vocal) {
        state.levels.S *= 0.25;
        state.levels.M *= 1.1;
      }
      state.spectrumSampleIndex += 240;
      state.spectrum = synthesizeSpectrum(state.spectrumSampleIndex);
      state.haveSpectrum = true;
      const rttBase = 11 + Math.round(1.5 * Math.sin(tick / 11));
      state.rttMs = rttBase;
    } else if (state.phase === "finished") {
      state.levels = { L: 0, R: 0, M: 0, S: 0 };
    }

    if (state.phase === "streaming" && state.config.asr && state.statusFlags.asrReady) {
      asrEvery++;
      if (asrEvery >= 40) { // 2 s hop of the 10 s rolling window
        asrEvery = 0;
        pushASR(now);
      }
    }

    if (state.phase === "streaming" && state.inputBlocksSent >= state.inputBlocksTotal && state.inputBlocksTotal > 0) {
      state.phase = "finishing";
      window.setTimeout(() => {
        if (state.phase === "finishing") {
          state.phase = "finished";
          state.statusFlags.streamActive = false;
          state.statusFlags.denoiseActive = false;
          state.statusFlags.asrActive = false;
          state.paused = false;
          stopTimer();
          emit();
        }
      }, 450);
    }
    emit();
  };

  // beginPreviewServiceStart simulates spawning the managed ASR process: the
  // state goes starting → ready after a short model-load delay.
  const beginPreviewServiceStart = (message: string, model: string) => {
    if (serviceTimer !== null) {
      window.clearTimeout(serviceTimer);
      serviceTimer = null;
    }
    state.asrService = {
      ...state.asrService,
      state: "starting",
      model,
      message,
      pid: 4321,
      logTail: [
        `[preview] uv run --project <asr> --frozen python server.py --model ${model} --host 0.0.0.0 --port 8765`,
        "[preview] loading model…",
      ],
    };
    previewHealth();
    emit();
    emitASRService();
    serviceTimer = window.setTimeout(() => {
      serviceTimer = null;
      if (state.asrService.state !== "starting") return;
      state.asrService = {
        ...state.asrService,
        state: "ready",
        message: "本机 ASR 服务已就绪",
        logTail: [...(state.asrService.logTail ?? []), "[preview] Uvicorn running on http://0.0.0.0:8765"],
      };
      state.notice = "本机 ASR 服务已就绪";
      previewHealth();
      emit();
      emitASRService();
    }, 1300);
  };

  const startTimer = () => {
    if (timer === null) {
      timer = window.setInterval(tickOnce, 50);
    }
  };

  const stopTimer = () => {
    if (timer !== null) {
      window.clearInterval(timer);
      timer = null;
    }
  };

  const previewHealth = () => {
    const url = state.localAsrUrl;
    const svc = state.asrService;
    let ok = false;
    let message = "无法连接（请确认本机 ASR 服务已启动）";
    if (url === PREVIEW_LOCAL_ASR) {
      if (svc.state === "ready") {
        ok = true;
        message = `模型 ${state.asrModel} · cpu`;
      } else if (svc.state === "starting") {
        message = "本机 ASR 服务启动中，请稍候…";
      } else if (svc.state === "error") {
        message = svc.message || "本机 ASR 服务启动失败";
      } else {
        message = "无法连接（请在“本机 ASR 服务”中启动服务）";
      }
    }
    state.localAsr = { url, ok, checked: true, message, latencyMs: ok ? 6 : 0 };
    if (state.mode === "local") {
      state.statusFlags.asrReady = ok;
      if (!ok) state.statusFlags.asrActive = false;
    }
  };

  const backend: Backend = {
    preview: true,

    async getState() {
      previewHealth();
      return snapshot();
    },

    async getASRManagerState() {
      return {
        ...state.asrService,
        logTail: state.asrService.logTail ? [...state.asrService.logTail] : [],
      };
    },

    async getPresets() {
      return PRESETS.map((p) => ({ ...p, stages: p.stages.map((s) => ({ ...s })) }));
    },

    async selectFile() {
      if (active()) throw new Error("请先停止播放再更换音频文件");
      const mono = state.source.selected && !state.source.mono;
      const durationMs = mono ? 96_000 : 222_000;
      const blocks = Math.floor(durationMs / 5);
      state.source = {
        selected: true,
        path: mono ? "D:/audio/mono-note.wav" : "D:/audio/demo-track.flac",
        name: mono ? "mono-note.wav" : "demo-track.flac",
        format: mono ? "wav" : "flac",
        decoder: mono ? "go" : "ffmpeg",
        sampleRate: mono ? 44100 : 48000,
        channels: mono ? 1 : 2,
        frames: Math.round((durationMs / 1000) * (mono ? 44100 : 48000)),
        durationMs,
        blocks,
        mono,
        monoWarning: mono
          ? "当前为单声道源：人声提取需要立体声输入（人声提取已禁用）；歌词/字幕等其他功能可正常使用。"
          : "",
      };
      state.notice = `已载入 ${state.source.name}（${mono ? "WAV / 纯 Go" : "FLAC / ffmpeg"}，${blocks} 块，${(
        durationMs / 1000
      ).toFixed(1)} 秒）`;
      emit();
      return { ...state.source };
    },

    async setMode(mode: RunMode) {
      if (mode !== "board" && mode !== "local") throw new Error(`不支持的运行模式 "${mode}"`);
      if (active()) throw new Error("请先停止播放再切换模式");
      state.mode = mode;
      state.target = mode === "local" ? "local" : state.board;
      state.bindAddr = mode === "local" ? "" : "0.0.0.0:9101";
      state.connected = false;
      if (mode === "board") state.statusFlags.asrReady = true;
      state.statusFlags.hwReady = mode === "board" && state.config.hwAccel;
      state.statusFlags.hwActive = false;
      previewHealth();
      state.notice =
        mode === "local"
          ? "已切换到本地模式：不连接开发板、不驱动板载 LED"
          : "已切换到板卡模式（UDP）";
      persistPreviewSettings();
      emit();
    },

    async resetSettings() {
      if (active()) throw new Error("请先停止播放再恢复默认设置");
      if (state.asrService.state === "starting" || state.asrService.state === "ready") {
        throw new Error("请先停止本机 ASR 服务再恢复默认设置");
      }
      state.mode = "board";
      state.target = DEFAULT_BOARD;
      state.bindAddr = "0.0.0.0:9101";
      state.board = DEFAULT_BOARD;
      state.localAsrUrl = PREVIEW_LOCAL_ASR;
      state.localAsr = { url: PREVIEW_LOCAL_ASR, ok: false, checked: false, message: "", latencyMs: 0 };
      state.asrService = {
        ...state.asrService,
        state: "stopped",
        message: "本机 ASR 服务未启动",
        asrDir: "",
        configured: false,
        pid: 0,
        logTail: [],
      };
      state.asrLanguage = "auto";
      state.asrModel = "large-v3";
      state.asrService = { ...state.asrService, model: "large-v3" };
      state.config = defaultPreviewConfig();
      state.connected = false;
      state.statusFlags.hwReady = false;
      state.statusFlags.hwActive = false;
      previewHealth();
      state.notice = "已恢复默认设置";
      persistPreviewSettings();
      emit();
      emitASRService();
    },

    async setLocalASRURL(raw: string) {
      const u = raw.trim().replace(/\/+$/, "");
      if (!u) throw new Error("ASR 服务地址不能为空（示例：http://127.0.0.1:8765）");
      if (!/^https?:\/\/[^\s/]+$/i.test(u)) {
        throw new Error(`ASR 服务地址无效："${raw}"（示例：http://127.0.0.1:8765）`);
      }
      state.localAsrUrl = u;
      state.localAsr = { url: u, ok: false, checked: false, message: "", latencyMs: 0 };
      previewHealth();
      state.notice = "本机 ASR 服务地址已设置为 " + u;
      emit();
    },

    async checkLocalASR() {
      previewHealth();
      emit();
      if (!state.localAsr.ok) throw new Error("本机 ASR 服务不可用：" + state.localAsr.message);
    },

    async startLocalASR() {
      if (!state.asrService.configured) {
        throw new Error(
          "未配置 ASR 项目文件夹：请先选择包含 pyproject.toml、uv.lock 与 server.py 的 asr 文件夹",
        );
      }
      if (state.asrService.state === "starting" || state.asrService.state === "ready") return;
      beginPreviewServiceStart(`正在启动本机 ASR 服务（模型 ${state.asrModel}）…`, state.asrModel);
      state.notice = `正在启动本机 ASR 服务（模型 ${state.asrModel}）…`;
    },

    async setASRModel(model: string) {
      if (!isASRModel(model)) {
        throw new Error(`不支持的 ASR 模型 "${model}"（可选：large-v3、large-v3-turbo、medium、small、base、tiny）`);
      }
      if (state.asrModel === model) return;
      const running = state.asrService.state === "starting" || state.asrService.state === "ready";
      state.asrModel = model;
      state.asrService = { ...state.asrService, model };
      persistPreviewSettings();
      if (!running) {
        state.notice = state.asrService.configured
          ? `已保存 ASR 模型 ${model}，下次启动本机 ASR 服务时生效`
          : `已保存 ASR 模型 ${model}`;
        emit();
        emitASRService();
        return;
      }
      // Restart the simulated managed service with the new model.
      if (state.asrService.state === "starting") {
        // A start is already in flight: restart it with the new model.
        if (serviceTimer !== null) {
          window.clearTimeout(serviceTimer);
          serviceTimer = null;
        }
      }
      asrEvery = 0;
      resetASRRolling();
      state.notice = `正在用模型 ${model} 重启本机 ASR 服务…`;
      beginPreviewServiceStart(`正在启动本机 ASR 服务（模型 ${model}），首次加载模型可能需要 10–20 秒…`, model);
    },

    async stopLocalASR() {
      if (serviceTimer !== null) {
        window.clearTimeout(serviceTimer);
        serviceTimer = null;
      }
      state.asrService = {
        ...state.asrService,
        state: "stopped",
        message: "本机 ASR 服务已停止",
        pid: 0,
      };
      state.notice = "本机 ASR 服务已停止";
      previewHealth();
      emit();
      emitASRService();
    },

    async pickASRFolder() {
      if (state.asrService.state === "starting" || state.asrService.state === "ready") {
        throw new Error("请先停止本机 ASR 服务再修改 ASR 项目文件夹");
      }
      return "./asr";
    },

    async saveASRSettings(raw: string) {
      if (state.asrService.state === "starting" || state.asrService.state === "ready") {
        throw new Error("请先停止本机 ASR 服务再修改 ASR 项目文件夹");
      }
      const dir = raw.trim();
      if (!dir) {
        throw new Error(
          "未配置 ASR 项目文件夹：请选择包含 pyproject.toml、uv.lock 与 server.py 的目录（仓库中的 asr/ 目录）",
        );
      }
      if (!isPreviewASRDir(dir)) {
        throw new Error(
          `ASR 项目文件夹缺少 pyproject.toml、uv.lock 或 server.py：${dir}（应指向仓库中的 asr/ 目录）`,
        );
      }
      state.asrService = { ...state.asrService, asrDir: dir, configured: true };
      state.notice = "ASR 项目文件夹已保存";
      persistPreviewSettings();
      emit();
      emitASRService();
    },

    async setBoardAddress(addr: string) {
      const trimmed = addr.trim();
      const match = /^([^\s:]+):(\d{1,5})$/.exec(trimmed);
      if (!match) throw new Error("板卡地址格式应为 IP:端口（例如 192.168.7.2:9100）");
      const port = Number(match[2]);
      if (!Number.isFinite(port) || port < 1 || port > 65535) {
        throw new Error(`端口号无效：${match[2]}（应为 1..65535）`);
      }
      if (active()) throw new Error("请先停止播放再修改板卡地址");
      state.board = trimmed;
      if (state.mode === "board") state.target = trimmed;
      state.notice = "板卡地址已设置为 " + trimmed;
      persistPreviewSettings();
      emit();
    },

    async start() {
      if (!state.source.selected) throw new Error("请先选择音频文件");
      if (active()) throw new Error("正在播放中，请先停止");
      if (state.config.denoise) {
        state.config.denoise = false;
      }
      if (state.mode === "local") previewHealth();
      state.statusFlags.asrReady =
        state.mode === "local" ? state.localAsr.checked && state.localAsr.ok : true;
      if (state.config.asr && !state.statusFlags.asrReady) {
        // Mirror the backend: unavailable ASR never blocks Start; ASR stays off.
        state.config.asr = false;
      }
      state.target = state.mode === "local" ? "local" : state.board;
      state.bindAddr = state.mode === "local" ? "" : "0.0.0.0:9101";
      session = session + 1;
      state.session = session;
      state.status = {
        ...state.status,
        session,
        uptimeMs: 0,
        rxAudioPackets: 0,
        rxLost: 0,
        rxReordered: 0,
        txAudioPackets: 0,
        txDropped: 0,
        clippedSamples: 0,
        modelVersion: 0x00010000,
      };
      state.statusFlags.plReady = true;
      state.statusFlags.streamActive = true;
      state.statusFlags.noiseReady = false;
      state.statusFlags.noiseLearning = false;
      state.statusFlags.hwReady = state.mode === "board" && state.config.hwAccel;
      state.statusFlags.hwActive = false;
      state.connected = true;
      state.paused = false;
      state.phase = "streaming";
      state.haveStatus = true;
      state.haveSpectrum = false;
      state.spectrum = null;
      state.haveASR = false;
      state.asrHistory = [];
      state.asr = { ...state.asr, text: "", language: "" };
      state.inputBlocksTotal = state.source.blocks;
      state.inputBlocksSent = 0;
      state.txAudioPackets = 0;
      state.txDataBlocks = 0;
      state.txZeroBlocks = 0;
      state.rxAudioPackets = 0;
      state.rxBlocks = 0;
      state.rxMissing = 0;
      state.reordered = 0;
      state.underruns = 0;
      state.lastError = "";
      state.playerStats = { written: 0, queued: 0, overruns: 0, underruns: 0, paused: false };
      state.estimatedLatencyMs = 42;
      state.jitterBuffered = 3;
      state.jitterStarted = true;
      asrEvery = 0;
      asrSeq = 0;
      resetASRRolling();
      state.notice =
        state.mode === "local"
          ? `已在本地模式开始播放，配置 #${state.configSeq + 1} 已生效`
          : `已开始播放，配置 #${state.configSeq + 1} 等待板端 ACK`;
      const seq = ++state.configSeq;
      state.configSeq = seq;
      state.configPending = true;
      state.configPendingSeq = seq;
      emit();
      startTimer();
      if (ackTimer !== null) window.clearTimeout(ackTimer);
      if (state.mode === "local") {
        finishAck(seq, 0, "ok", tick * 50);
      } else {
        ackTimer = window.setTimeout(() => {
          ackTimer = null;
          finishAck(seq, 0, "ok", tick * 50);
        }, 70);
      }
    },

    async pause() {
      if (!active()) throw new Error("当前未在播放");
      state.phase = "paused";
      state.paused = true;
      state.playerStats.paused = true;
      state.levels = { L: 0, R: 0, M: 0, S: 0 };
      state.notice = "已暂停";
      emit();
    },

    async resume() {
      if (!active()) throw new Error("当前未在播放");
      state.phase = "streaming";
      state.paused = false;
      state.playerStats.paused = false;
      state.notice = "继续播放";
      emit();
    },

    async stop() {
      stopTimer();
      if (state.phase !== "idle") {
        state.phase = "idle";
        state.connected = false;
        state.paused = false;
        state.statusFlags.streamActive = false;
        state.statusFlags.vocalActive = false;
        state.statusFlags.denoiseActive = false;
        state.statusFlags.asrActive = false;
        state.statusFlags.noiseLearning = false;
        state.statusFlags.hwActive = false;
        state.levels = { L: 0, R: 0, M: 0, S: 0 };
        state.configPending = false;
        state.playerStats.queued = 0;
        state.playerStats.paused = false;
      }
      state.notice = "已停止播放";
      emit();
    },

    async setConfig(view: ConfigView) {
      const next = cloneConfig(view);
      if ((next.stages ?? []).length > 6) throw new Error("滤波器级数无效（最多 6 级）");
      for (const s of next.stages ?? []) {
        if (s.fcHz < 20 || s.fcHz > 20000) throw new Error("配置参数无效：截止频率应在 20..20000 Hz");
        if (s.q < 0.1 || s.q > 20) throw new Error("配置参数无效：Q 应在 0.1..20");
        if (s.gainDb < -24 || s.gainDb > 24) throw new Error("配置参数无效：增益应在 -24..24 dB");
      }
      if (!next.preset) next.preset = "custom";
      // ASR is optional: when its service is not ready keep ASR off instead
      // of rejecting EQ/vocal/denoise changes.
      let asrForcedOff = false;
      if (next.asr) {
        const snapUnavailable = state.haveStatus && !state.statusFlags.asrReady;
        const localUnavailable =
          state.mode === "local" && !(state.localAsr.checked && state.localAsr.ok);
        if (snapUnavailable || localUnavailable) {
          next.asr = false;
          asrForcedOff = true;
        }
      }
      if (next.denoise && state.haveStatus && !state.statusFlags.noiseReady) {
        throw new Error("尚未学习噪声谱：请先在“降噪”页面点击“学习噪声”");
      }
      state.config = next;
      persistPreviewSettings();
      if (next.asr && active() && state.statusFlags.asrReady) {
        if (!state.config.asr) resetASRRolling();
        if (asrEvery < 39) asrEvery = 39; // first recognition window arrives on the next tick
      }
      if (active()) {
        const seq = ++state.configSeq;
        state.configSeq = seq;
        state.configPending = true;
        state.configPendingSeq = seq;
        state.notice = asrForcedOff
          ? `已发送配置 #${seq}，等待板端 ACK（ASR 未就绪，保持关闭）`
          : `已发送配置 #${seq}，等待板端 ACK`;
        emit();
        if (ackTimer !== null) window.clearTimeout(ackTimer);
        ackTimer = window.setTimeout(() => {
          ackTimer = null;
          finishAck(seq, 0, "ok", tick * 50);
        }, 80);
      } else {
        state.notice = asrForcedOff
          ? "配置已保存，开始播放时生效（ASR 服务未就绪，ASR 保持关闭）"
          : "配置已保存，开始播放时生效";
        applyConfigToBoard(next);
        emit();
      }
    },

    async setNoiseLearn() {
      if (state.phase !== "streaming" && state.phase !== "paused" && state.phase !== "finishing") {
        throw new Error("请先开始播放再学习噪声");
      }
      if (state.statusFlags.noiseLearning) throw new Error("噪声学习已在进行中");
      state.statusFlags.noiseLearning = true;
      state.notice = `已发送噪声学习请求（配置 #${state.configSeq + 1}），等待板端 ACK`;
      const seq = ++state.configSeq;
      state.configSeq = seq;
      state.configPending = true;
      state.configPendingSeq = seq;
      emit();
      if (learnTimer !== null) window.clearTimeout(learnTimer);
      learnTimer = window.setTimeout(() => {
        learnTimer = null;
        state.statusFlags.noiseLearning = false;
        state.statusFlags.noiseReady = true;
        state.configPending = false;
        state.lastAck = {
          refType: 3,
          refSeq: seq,
          status: 0,
          ok: true,
          timeout: false,
          message: "ok",
          atMs: tick * 50,
        };
        state.haveAck = true;
        state.notice = "噪声谱学习完成，可以开启降噪";
        emit();
      }, 1000);
    },

    async setASRLanguage(lang: string) {
      const norm = lang.trim().toLowerCase();
      let value: ASRLanguage;
      if (norm === "" || norm === "auto" || norm === "自动") value = "auto";
      else if (["zh", "zh-cn", "cn", "中文", "chinese"].includes(norm)) value = "zh";
      else if (["en", "en-us", "english", "英文", "英语"].includes(norm)) value = "en";
      else throw new Error(`不支持的语言选项 "${lang}"（可选：auto、中文、English）`);
      if (state.asrLanguage !== value) resetASRRolling();
      state.asrLanguage = value;
      state.notice =
        value === "zh"
          ? "ASR 语言偏好已设置为中文（auto/zh/en；板端 --asr-language 决定实际请求语言）"
          : value === "en"
            ? "ASR 语言偏好已设置为 English（auto/zh/en；板端 --asr-language 决定实际请求语言）"
            : "ASR 语言偏好已设置为自动检测（板端 --asr-language 决定实际请求语言）";
      persistPreviewSettings();
      emit();
    },

    onState(cb: (s: UIState) => void) {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },

    onASRService(cb: (svc: ASRServiceState) => void) {
      asrServiceListeners.add(cb);
      return () => {
        asrServiceListeners.delete(cb);
      };
    },
  };

  return backend;
}
