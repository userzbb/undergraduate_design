// Mirrors the JSON payloads emitted by cmd/audio-link and internal/client.

export type Phase = "idle" | "streaming" | "paused" | "finishing" | "finished" | "disconnected";

export type RunMode = "board" | "local";

export interface LocalASRHealth {
  url: string;
  ok: boolean;
  checked: boolean;
  message: string;
  latencyMs: number;
}

export interface SourceInfo {
  selected: boolean;
  path: string;
  name: string;
  format: string;
  decoder: string;
  sampleRate: number;
  channels: number;
  frames: number;
  durationMs: number;
  blocks: number;
  mono: boolean;
  monoWarning: string;
}

export interface StageView {
  enabled: boolean;
  type: number;
  typeName: string;
  fcHz: number;
  q: number;
  gainDb: number;
}

export interface ConfigView {
  preset: string;
  vocal: boolean;
  denoise: boolean;
  denoiseStrength: number;
  asr: boolean;
  asrVocalSource: boolean;
  hwAccel: boolean;
  stages: StageView[] | null;
}

export interface PresetView {
  id: string;
  name: string;
  stages: StageView[];
}

export interface StatusFlags {
  plReady: boolean;
  noiseReady: boolean;
  noiseLearning: boolean;
  asrReady: boolean;
  streamActive: boolean;
  denoiseActive: boolean;
  vocalActive: boolean;
  asrActive: boolean;
  hwReady: boolean;
  hwActive: boolean;
}

export interface StatusView {
  uptimeMs: number;
  session: number;
  rxAudioPackets: number;
  rxLost: number;
  rxReordered: number;
  txAudioPackets: number;
  txDropped: number;
  processingUsAvg: number;
  processingUsMax: number;
  clippedSamples: number;
  flags: number;
  configSeq: number;
  modelVersion: number;
}

export interface Levels {
  L: number;
  R: number;
  M: number;
  S: number;
}

export interface ASRRecord {
  resultSeq: number;
  windowStartMs: number;
  windowEndMs: number;
  textLen: number;
  status: number;
  flags: number;
  final: boolean;
  language: string;
  text: string;
  atMs: number;
}

export interface AckInfo {
  refType: number;
  refSeq: number;
  status: number;
  ok: boolean;
  timeout: boolean;
  message: string;
  atMs: number;
}

export interface PlayerStats {
  written: number;
  queued: number;
  overruns: number;
  underruns: number;
  paused: boolean;
}

export type ASRModel = "large-v3" | "large-v3-turbo" | "medium" | "small" | "base" | "tiny";

export interface ASRModelOption {
  value: ASRModel;
  label: string;
}

// Whisper models supported by faster-whisper, default first. Mirrors
// asrModelOptions in cmd/audio-link/asr_project.go.
export const ASR_MODEL_OPTIONS: readonly ASRModelOption[] = [
  { value: "large-v3", label: "large-v3（默认 · 最准确）" },
  { value: "large-v3-turbo", label: "large-v3-turbo（更快）" },
  { value: "medium", label: "medium" },
  { value: "small", label: "small" },
  { value: "base", label: "base" },
  { value: "tiny", label: "tiny" },
];

export type ASRServicePhase = "stopped" | "starting" | "ready" | "error";

// State of the PC-local ASR service process managed by the backend.
export interface ASRServiceState {
  state: ASRServicePhase;
  message: string;
  asrDir: string;
  configured: boolean;
  suggestedDir: string;
  localUrl: string;
  boardUrl: string;
  port: number;
  model: string;
  pid: number;
  logTail: string[] | null;
}

export interface EngineState {
  target: string;
  bindAddr?: string;
  session: number;
  phase: Phase;
  connected: boolean;
  paused: boolean;
  rttMs: number;
  boardMs: number;
  status: StatusView;
  haveStatus: boolean;
  statusFlags: StatusFlags;
  configSeq: number;
  boardConfigSeq: number;
  configPending: boolean;
  configPendingSeq: number;
  lastAck: AckInfo;
  haveAck: boolean;
  spectrumSampleIndex: number;
  spectrum: number[] | null;
  haveSpectrum: boolean;
  asr: ASRRecord;
  haveASR: boolean;
  asrHistory: ASRRecord[] | null;
  levels: Levels;
  txAudioPackets: number;
  txDataBlocks: number;
  txZeroBlocks: number;
  rxAudioPackets: number;
  rxBlocks: number;
  rxMissing: number;
  underruns: number;
  late: number;
  duplicate: number;
  reordered: number;
  badPackets: number;
  sessionMismatch: number;
  sendErrors: number;
  jitterBuffered: number;
  jitterStarted: boolean;
  inputBlocksTotal: number;
  inputBlocksSent: number;
  totalTxAudio: number;
  estimatedLatencyMs: number;
  lastError: string;
}

export interface UIState extends EngineState {
  board: string;
  mode: RunMode;
  localAddr: string;
  localAsrUrl: string;
  localAsr: LocalASRHealth;
  asrService: ASRServiceState;
  asrModel: ASRModel;
  asrLanguage: string;
  source: SourceInfo;
  config: ConfigView;
  notice: string;
  playerActive: boolean;
  playerStats: PlayerStats;
}

export type ASRLanguage = "auto" | "zh" | "en";

export const STAGE_TYPES: ReadonlyArray<{ value: number; label: string }> = [
  { value: 0, label: "低通 LP" },
  { value: 1, label: "高通 HP" },
  { value: 2, label: "带通 BP" },
  { value: 3, label: "峰值 PEQ" },
  { value: 4, label: "低架 LowShelf" },
  { value: 5, label: "高架 HighShelf" },
];

export const MAX_STAGES = 6;

export const ACK_STATUS_TEXT: Record<number, string> = {
  0: "OK",
  1: "不支持的配置版本",
  2: "滤波器级数无效",
  3: "参数无效",
  4: "当前没有活动流",
  5: "噪声谱尚未学习",
  6: "ASR 服务不可用",
};

export const ASR_STATUS_TEXT: Record<number, string> = {
  0: "识别成功",
  1: "识别错误",
  2: "空结果",
};
