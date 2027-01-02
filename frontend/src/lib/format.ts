// Display formatting helpers. All numeric readouts use the mono / tabular
// treatment defined in tokens.css so digits stay aligned while streaming.

export const SPECTRUM_BINS = 512;
export const SPECTRUM_BIN_HZ = 46.875; // 48000 / 1024
export const SPECTRUM_DB_FLOOR = -100;
export const SPECTRUM_FULL_SCALE = 65535;

export function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

export function formatClock(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return "0:00";
  const total = Math.floor(ms / 1000);
  const m = Math.floor(total / 60);
  const s = total % 60;
  return `${m}:${String(s).padStart(2, "0")}`;
}

export function formatClockTenths(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return "0:00.0";
  const tenths = Math.floor(ms / 100);
  const m = Math.floor(tenths / 600);
  const s = Math.floor((tenths % 600) / 10);
  const d = tenths % 10;
  return `${m}:${String(s).padStart(2, "0")}.${d}`;
}

export function formatWindow(startMs: number, endMs: number): string {
  return `${formatClockTenths(startMs)} – ${formatClockTenths(endMs)}`;
}

export function formatHz(hz: number): string {
  if (!Number.isFinite(hz)) return "—";
  if (hz >= 1000) return `${(hz / 1000).toFixed(hz >= 10000 ? 1 : 2)} kHz`;
  return `${Math.round(hz)} Hz`;
}

export function binFrequencyHz(bin: number): number {
  return bin * SPECTRUM_BIN_HZ;
}

export function magnitudeToDb(mag: number): number {
  if (!Number.isFinite(mag) || mag <= 0) return SPECTRUM_DB_FLOOR;
  const db = 20 * Math.log10(mag / SPECTRUM_FULL_SCALE);
  return clamp(db, SPECTRUM_DB_FLOOR, 0);
}

export function formatDb(db: number, digits = 1): string {
  if (!Number.isFinite(db)) return "—";
  const rounded = db <= SPECTRUM_DB_FLOOR ? SPECTRUM_DB_FLOOR : Math.round(db * 10 ** digits) / 10 ** digits;
  return `${rounded.toFixed(digits)} dB`;
}

export function formatPercent(ratio: number, digits = 1): string {
  if (!Number.isFinite(ratio)) return "0%";
  return `${(ratio * 100).toFixed(digits)}%`;
}

export function formatUptime(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "0 s";
  const total = Math.floor(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  if (h > 0) return `${h}h ${String(m).padStart(2, "0")}m ${String(s).padStart(2, "0")}s`;
  if (m > 0) return `${m}m ${String(s).padStart(2, "0")}s`;
  return `${s} s`;
}

export function formatCount(n: number): string {
  if (!Number.isFinite(n)) return "0";
  return n.toLocaleString("en-US");
}

export function formatLanguage(lang: string): string {
  const norm = (lang || "").trim().toLowerCase();
  if (!norm || norm === "auto" || norm === "unknown") return "自动";
  if (norm.startsWith("zh") || norm === "cmn" || norm === "chinese") return "中文";
  if (norm.startsWith("en") || norm === "english") return "English";
  return lang.trim();
}

export function formatPhase(phase: string): string {
  switch (phase) {
    case "idle":
      return "空闲";
    case "streaming":
      return "播放中";
    case "paused":
      return "已暂停";
    case "finishing":
      return "收尾中";
    case "finished":
      return "已完成";
    case "disconnected":
      return "连接断开";
    default:
      return phase;
  }
}

export function phaseTone(phase: string): "neutral" | "green" | "amber" | "red" | "accent" {
  switch (phase) {
    case "streaming":
      return "green";
    case "paused":
      return "amber";
    case "finishing":
      return "accent";
    case "disconnected":
      return "red";
    case "finished":
      return "accent";
    default:
      return "neutral";
  }
}

export function asrStatusTone(status: number): "green" | "red" | "neutral" {
  if (status === 0) return "green";
  if (status === 1) return "red";
  return "neutral";
}
