import { formatPhase } from "./format";
import type { ASRServiceState, LocalASRHealth, UIState } from "./types";

export interface ServiceBadge {
  tone: "neutral" | "accent" | "green" | "red";
  label: string;
}

// Badge for the managed PC-local ASR service process state.
export function asrServiceBadge(svc: ASRServiceState): ServiceBadge {
  switch (svc.state) {
    case "ready":
      return { tone: "green", label: "可用" };
    case "starting":
      return { tone: "accent", label: "启动中" };
    case "error":
      return { tone: "red", label: "错误" };
    default:
      return { tone: "neutral", label: svc.configured ? "已停止" : "未配置" };
  }
}

export function isStreamActive(state: UIState | null | undefined): boolean {
  if (!state) return false;
  return state.phase === "streaming" || state.phase === "paused" || state.phase === "finishing";
}

export interface ConnectionSummary {
  dot: string;
  label: string;
}

export function connectionSummary(state: UIState | null): ConnectionSummary {
  if (!state) return { dot: "dot", label: "正在连接后端…" };
  const streaming = state.phase === "streaming";
  const active = isStreamActive(state);
  if (state.mode === "local") {
    if (streaming) {
      return { dot: "dot dot-green dot-pulse", label: `本地模式 · ${formatPhase(state.phase)}` };
    }
    if (state.phase === "paused") {
      return { dot: "dot dot-amber", label: `本地模式 · ${formatPhase(state.phase)}` };
    }
    if (state.phase === "finishing") {
      return { dot: "dot dot-accent dot-pulse", label: `本地模式 · ${formatPhase(state.phase)}` };
    }
    return {
      dot: state.phase === "finished" ? "dot dot-accent" : "dot dot-neutral",
      label: `本地模式 · ${formatPhase(state.phase)}`,
    };
  }
  if (state.phase === "disconnected") {
    return { dot: "dot dot-red", label: `板卡模式 · ${formatPhase(state.phase)}` };
  }
  if (state.phase === "finished") {
    return { dot: "dot dot-accent", label: `板卡模式 · ${formatPhase(state.phase)}` };
  }
  if (state.connected) {
    return {
      dot: `dot dot-green${streaming ? " dot-pulse" : ""}`,
      label: `板卡模式 · ${formatPhase(state.phase)}`,
    };
  }
  if (active) return { dot: "dot dot-amber dot-pulse", label: `板卡模式 · 等待板卡 · ${formatPhase(state.phase)}` };
  return { dot: "dot dot-neutral", label: "板卡模式 · 未连接" };
}

export function localAsrTone(health: LocalASRHealth): "neutral" | "green" | "red" {
  if (!health.checked) return "neutral";
  return health.ok ? "green" : "red";
}

export interface HwAccelStatus {
  tone: "neutral" | "accent" | "green" | "amber";
  label: string;
}

// Board PL DSP hardware-acceleration state from STATUS flags.
// FlagHWReady/FlagHWActive are absent on older board firmware: missing bits
// mean CPU fallback, never an error. `requested` is whether the user enabled
// hwAccel in the config/draft.
export function hwAccelStatus(state: UIState | null, requested: boolean): HwAccelStatus {
  if (!state || state.mode === "local") {
    return { tone: "neutral", label: "本地模式不适用（无板端 Zynq PL）" };
  }
  if (!requested) {
    // A stale/partial status must not claim acceleration the user did not ask for.
    return state.haveStatus && state.statusFlags.hwReady
      ? { tone: "neutral", label: "Zynq PL 就绪（硬件加速未启用）" }
      : { tone: "neutral", label: "未启用（Zynq PS CPU 处理）" };
  }
  if (!state.haveStatus) {
    return { tone: "neutral", label: "已启用，等待板端 Zynq PL" };
  }
  const flags = state.statusFlags;
  if (flags.hwActive) return { tone: "green", label: "Zynq PL 硬件加速中" };
  if (flags.hwReady) return { tone: "accent", label: "已启用，等待板端 Zynq PL" };
  return { tone: "amber", label: "CPU 回退（Zynq PS 处理器处理）" };
}

// Whether the ASR service that this mode depends on is ready. Local mode
// calls the PC-local service directly; board mode depends on the board's
// ASR readiness flag from STATUS. null means "unknown / not checked yet".
export function asrReadyForMode(state: UIState): boolean | null {
  if (state.mode === "local") {
    if (!state.localAsr.checked) return null;
    return state.localAsr.ok;
  }
  return state.haveStatus ? state.statusFlags.asrReady : null;
}
