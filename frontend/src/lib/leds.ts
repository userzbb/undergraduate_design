import type { UIState } from "./types";

export type LedId = "stream" | "processing" | "asr" | "attention";

export interface LedState {
  id: LedId;
  short: string;
  name: string;
  detail: string;
  on: boolean;
}

// Mirrors the board's 4-LED rules (docs/board-setup.md §6) from the status
// flags and the applied configuration. Only valid once STATUS has arrived.
export function deriveLeds(state: UIState): LedState[] {
  const live = state.haveStatus;
  const flags = state.statusFlags;
  const cfg = state.config;
  const hasEnabledStage = (cfg.stages ?? []).some((s) => s.enabled);
  const ackFailed = state.haveAck && !state.lastAck.ok;
  const asrFailed = state.haveASR && state.asr.status === 1;

  const stream = live && flags.streamActive;
  const processing =
    live && (hasEnabledStage || cfg.vocal || flags.denoiseActive || flags.vocalActive);
  const asr = live && cfg.asr && flags.asrReady;
  const attention =
    live &&
    (ackFailed ||
      (cfg.denoise && !flags.noiseReady) ||
      (cfg.asr && !flags.asrReady) ||
      (cfg.asr && asrFailed));

  return [
    {
      id: "stream",
      short: "流",
      name: "LED1 · 流",
      detail: "板卡正在接收音频包（stream_active）",
      on: stream,
    },
    {
      id: "processing",
      short: "处理",
      name: "LED2 · 处理",
      detail: "已启用滤波级、人声提取或降噪生效",
      on: processing,
    },
    {
      id: "asr",
      short: "ASR",
      name: "LED3 · ASR",
      detail: "ASR 已启用且服务就绪",
      on: asr,
    },
    {
      id: "attention",
      short: "注意",
      name: "LED4 · 注意",
      detail: "配置错误、噪声谱未学习或 ASR 不可用/失败",
      on: attention,
    },
  ];
}
