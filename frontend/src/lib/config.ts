import type { ConfigView, PresetView, StageView } from "./types";

export function cloneConfig(cfg: ConfigView): ConfigView {
  return { ...cfg, stages: (cfg.stages ?? []).map((s) => ({ ...s })) };
}

// Normalized form sent to SetConfig: preset always set, stages always an array.
export function normalizeConfig(cfg: ConfigView): ConfigView {
  const out = cloneConfig(cfg);
  if (!out.preset) out.preset = "custom";
  return out;
}

function near(a: number, b: number): boolean {
  return Math.abs(a - b) <= 1e-4 * Math.max(1, Math.abs(a), Math.abs(b));
}

function stagesEqual(a: StageView[] | null, b: StageView[] | null): boolean {
  const sa = a ?? [];
  const sb = b ?? [];
  if (sa.length !== sb.length) return false;
  for (let i = 0; i < sa.length; i++) {
    const x = sa[i];
    const y = sb[i];
    if (x.enabled !== y.enabled || x.type !== y.type) return false;
    if (!near(x.fcHz, y.fcHz) || !near(x.q, y.q) || !near(x.gainDb, y.gainDb)) return false;
  }
  return true;
}

export function configsEqual(a: ConfigView, b: ConfigView): boolean {
  return (
    a.preset === b.preset &&
    a.vocal === b.vocal &&
    a.denoise === b.denoise &&
    a.denoiseStrength === b.denoiseStrength &&
    a.asr === b.asr &&
    a.asrVocalSource === b.asrVocalSource &&
    a.hwAccel === b.hwAccel &&
    stagesEqual(a.stages, b.stages)
  );
}

export function applyPresetToDraft(draft: ConfigView, preset: PresetView): ConfigView {
  const next = cloneConfig(draft);
  next.preset = preset.id;
  // "custom" keeps the current stages; every other preset replaces them
  // ("bypass" carries an empty stage list, so it clears them).
  if (preset.id === "custom") return next;
  next.stages = preset.stages.map((s) => ({ ...s }));
  return next;
}
