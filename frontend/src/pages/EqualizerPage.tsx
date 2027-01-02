import { useState } from "react";
import { Icon } from "../components/Icon";
import { Switch } from "../components/Switch";
import { applyPresetToDraft } from "../lib/config";
import { MAX_STAGES, STAGE_TYPES, type ConfigView, type StageView } from "../lib/types";
import { hwAccelStatus } from "../lib/mode";
import { useAudio } from "../state/AudioContext";

const DEFAULT_STAGE: StageView = {
  enabled: true,
  type: 3,
  typeName: "PEQ",
  fcHz: 1000,
  q: 1,
  gainDb: 0,
};

function typeNameOf(type: number): string {
  return STAGE_TYPES.find((t) => t.value === type)?.label ?? "PEQ";
}

function clampOnBlur(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.min(max, Math.max(min, value));
}

function formatNumber(value: number, digits: number): string {
  return String(Number(value.toFixed(digits)));
}

// Numeric input that shows a trimmed value at rest (0.707 rather than the
// float32 expansion 0.70710678) while letting the user type freely.
function NumberField({
  value,
  digits,
  min,
  max,
  step,
  label,
  title,
  disabled,
  onCommit,
}: {
  value: number;
  digits: number;
  min: number;
  max: number;
  step: number;
  label: string;
  title: string;
  disabled?: boolean;
  onCommit: (next: number) => void;
}) {
  const [text, setText] = useState<string | null>(null);
  const shown = text ?? formatNumber(value, digits);
  return (
    <input
      className="input input-mono stage-input"
      type="number"
      inputMode="decimal"
      aria-label={label}
      title={title}
      min={min}
      max={max}
      step={step}
      disabled={disabled}
      value={disabled ? 0 : shown}
      onFocus={() => setText(formatNumber(value, digits))}
      onChange={(e) => {
        setText(e.target.value);
        if (Number.isFinite(e.target.valueAsNumber)) onCommit(e.target.valueAsNumber);
      }}
      onBlur={(e) => {
        const next = clampOnBlur(e.target.valueAsNumber, min, max);
        setText(null);
        if (next !== value) onCommit(next);
      }}
    />
  );
}

function StageRow({
  index,
  stage,
  count,
  onPatch,
  onMove,
  onRemove,
}: {
  index: number;
  stage: StageView;
  count: number;
  onPatch: (patch: Partial<StageView>) => void;
  onMove: (dir: -1 | 1) => void;
  onRemove: () => void;
}) {
  const gainInactive = stage.type <= 2; // LP / HP / BP do not use gain
  const position = index + 1;
  return (
    <div className={`stage-row stage-grid${stage.enabled ? "" : " is-bypassed"}`}>
      <span className="stage-index">{position}</span>
      <button
        type="button"
        role="switch"
        aria-checked={stage.enabled}
        aria-label={`第 ${position} 级启用`}
        title={stage.enabled ? "已启用（点击旁路）" : "已旁路（点击启用）"}
        className="switch"
        onClick={() => onPatch({ enabled: !stage.enabled })}
      />
      <div className="select-wrap">
        <select
          className="select"
          aria-label={`第 ${position} 级类型`}
          value={stage.type}
          onChange={(e) => onPatch({ type: Number(e.target.value), typeName: typeNameOf(Number(e.target.value)) })}
        >
          {STAGE_TYPES.map((t) => (
            <option key={t.value} value={t.value}>
              {t.label}
            </option>
          ))}
        </select>
        <span className="select-chevron">
          <Icon name="chevronDown" size={13} />
        </span>
      </div>
      <div className="stage-nums">
        <label className="stage-field">
          <span className="stage-field-label">频率 Hz</span>
          <NumberField
            value={stage.fcHz}
            digits={2}
            min={20}
            max={20000}
            step={10}
            label={`第 ${position} 级频率 Hz`}
            title="截止 / 中心频率 (20–20000 Hz)"
            onCommit={(fcHz) => onPatch({ fcHz })}
          />
        </label>
        <label className="stage-field">
          <span className="stage-field-label">Q</span>
          <NumberField
            value={stage.q}
            digits={3}
            min={0.1}
            max={20}
            step={0.01}
            label={`第 ${position} 级 Q`}
            title="品质因数 Q (0.1–20)"
            onCommit={(q) => onPatch({ q })}
          />
        </label>
        <label className="stage-field">
          <span className="stage-field-label">增益 dB</span>
          <NumberField
            value={gainInactive ? 0 : stage.gainDb}
            digits={2}
            min={-24}
            max={24}
            step={0.5}
            label={`第 ${position} 级增益 dB`}
            title={gainInactive ? "低通 / 高通 / 带通不使用增益" : "增益 (-24–24 dB)"}
            disabled={gainInactive}
            onCommit={(gainDb) => onPatch({ gainDb })}
          />
        </label>
      </div>
      <div className="stage-actions">
        <button
          type="button"
          className="btn btn-ghost btn-sm btn-icon"
          aria-label={`第 ${position} 级上移`}
          title="上移"
          disabled={index === 0}
          onClick={() => onMove(-1)}
        >
          <Icon name="arrowUp" size={14} />
        </button>
        <button
          type="button"
          className="btn btn-ghost btn-sm btn-icon"
          aria-label={`第 ${position} 级下移`}
          title="下移"
          disabled={index === count - 1}
          onClick={() => onMove(1)}
        >
          <Icon name="arrowDown" size={14} />
        </button>
        <button
          type="button"
          className="btn btn-ghost btn-sm btn-icon"
          aria-label={`删除第 ${position} 级`}
          title="删除"
          onClick={onRemove}
        >
          <Icon name="trash" size={14} />
        </button>
      </div>
    </div>
  );
}

export function EqualizerPage() {
  const { state, draft, presets, updateDraft } = useAudio();
  if (!state || !draft) return null;

  const stages = draft.stages ?? [];
  const activePreset = presets.find((p) => p.id === draft.preset);
  const local = state.mode === "local";
  const hw = hwAccelStatus(state, draft.hwAccel);

  const mutate = (fn: (d: ConfigView) => ConfigView) => updateDraft(fn);

  const patchStage = (index: number, patch: Partial<StageView>) => {
    mutate((d) => {
      const next = [...(d.stages ?? [])];
      const current = next[index];
      if (!current) return d;
      next[index] = { ...current, ...patch };
      return { ...d, stages: next, preset: "custom" };
    });
  };

  const moveStage = (index: number, dir: -1 | 1) => {
    mutate((d) => {
      const next = [...(d.stages ?? [])];
      const target = index + dir;
      const a = next[index];
      const b = next[target];
      if (!a || !b) return d;
      next[index] = b;
      next[target] = a;
      return { ...d, stages: next, preset: "custom" };
    });
  };

  const removeStage = (index: number) => {
    mutate((d) => {
      const next = (d.stages ?? []).filter((_, i) => i !== index);
      return { ...d, stages: next, preset: "custom" };
    });
  };

  const addStage = () => {
    mutate((d) => {
      const next = [...(d.stages ?? []), { ...DEFAULT_STAGE }];
      return { ...d, stages: next, preset: "custom" };
    });
  };

  const clearStages = () => {
    mutate((d) => ({ ...d, stages: [], preset: "custom" }));
  };

  return (
    <>
      <p className="page-lead">
        {local
          ? "本地模式：48 kHz 双二阶滤波链在本机内置 DSP 中运行，最多 6 级，可任意组合低通、高通、带通、峰值 EQ 与高低架。修改先进入草稿，点击底部“应用配置”后立即生效。"
          : "板卡模式：板端 48 kHz 双二阶滤波链，最多 6 级，可任意组合低通、高通、带通、峰值 EQ 与高低架。所有修改先进入草稿，点击底部“应用配置”后作为一个 CONFIG 包发送并等待板端 ACK。"}
      </p>

      <section className="card" aria-labelledby="card-hw-accel">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-hw-accel">
              FPGA 硬件加速（板端 DSP）
            </h2>
            <p className="card-desc">
              启用 PL FPGA 硬件加速；关闭或硬件不可用时自动回退板端 CPU DSP。
            </p>
          </div>
          <div className="card-head-side">
            <span className={`badge badge-${hw.tone}`}>
              <span className={`dot dot-${hw.tone}`} />
              {hw.label}
            </span>
          </div>
        </div>
        <div className="card-body">
          <div className="option-row">
            <div className="option-text">
              <span className="option-label">启用 PL FPGA 硬件加速</span>
              <span className="option-desc">
                {local
                  ? "仅板卡模式可用：本地模式无板端 PL，始终由本机 CPU DSP 处理。"
                  : "映射到 CONFIG FlagHWAccel。开启后板端优先使用 PL 硬件 DSP；硬件不可用或运行异常时板端自动回退 CPU DSP，不阻塞播放与配置。旧版板端固件会忽略该位，客户端按 CPU 回退显示。"}
              </span>
            </div>
            <Switch
              checked={draft.hwAccel}
              disabled={local}
              label="FPGA 硬件加速（板端 DSP）"
              onChange={(next) => updateDraft((d) => ({ ...d, hwAccel: next }))}
            />
          </div>
          <div className="status-line">
            <span>{local ? "本地处理状态" : "板端状态"}</span>
            <span className={`badge badge-${hw.tone}`}>{hw.label}</span>
            <span className={`badge badge-${draft.hwAccel ? "accent" : "neutral"}`}>
              {local ? "配置：本地不发送" : draft.hwAccel ? "配置：开启" : "配置：关闭"}
            </span>
            {state.config.hwAccel !== draft.hwAccel && (
              <span className="badge badge-amber">有待应用的更改</span>
            )}
          </div>
          {!local && draft.hwAccel && state.haveStatus && !state.statusFlags.hwActive && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>
                已请求 FPGA 硬件加速，但板端当前未在硬件中运行（未就绪或自动回退）：板端继续使用 CPU DSP，不影响播放。
              </span>
            </div>
          )}
        </div>
      </section>

      <section className="card" aria-labelledby="card-presets">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-presets">
              预设
            </h2>
            <p className="card-desc">
              选择预设会替换当前滤波级；“自定义”保留现有级数供继续微调。
            </p>
          </div>
          <div className="card-head-side">
            <span className="badge badge-neutral">
              {activePreset ? activePreset.name : draft.preset} · {stages.length}/{MAX_STAGES} 级
            </span>
          </div>
        </div>
        <div className="card-body">
          <div className="preset-list" role="group" aria-label="均衡预设">
            {presets.map((preset) => (
              <button
                key={preset.id}
                type="button"
                className="preset-chip"
                aria-pressed={draft.preset === preset.id}
                onClick={() => mutate((d) => applyPresetToDraft(d, preset))}
              >
                {preset.name}
                {preset.stages.length > 0 && (
                  <span className="preset-chip-count">{preset.stages.length}</span>
                )}
              </button>
            ))}
          </div>
        </div>
      </section>

      <section className="card" aria-labelledby="card-stages">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-stages">
              滤波级
            </h2>
            <p className="card-desc">
              频率 20–20000 Hz，Q 0.1–20，增益 −24–24 dB；低通 / 高通 / 带通不使用增益。
            </p>
          </div>
          <div className="card-head-side">
            <span className="stage-count">
              {stages.length} / {MAX_STAGES}
            </span>
          </div>
        </div>
        <div className="card-body">
          {stages.length > 0 ? (
            <div className="stage-table">
              <div className="stage-grid stage-head" aria-hidden="true">
                <span>#</span>
                <span>启用</span>
                <span>类型</span>
                <span className="stage-head-nums">
                  <span>频率 Hz</span>
                  <span>Q</span>
                  <span>增益 dB</span>
                </span>
                <span />
              </div>
              {stages.map((stage, index) => (
                <StageRow
                  key={index}
                  index={index}
                  stage={stage}
                  count={stages.length}
                  onPatch={(patch) => patchStage(index, patch)}
                  onMove={(dir) => moveStage(index, dir)}
                  onRemove={() => removeStage(index)}
                />
              ))}
            </div>
          ) : (
            <div className="empty-note">
              当前没有滤波级（旁路）。选择一个预设，或点击“添加滤波级”手动搭建。
            </div>
          )}

          <div className="stage-toolbar">
            <button
              type="button"
              className="btn"
              onClick={addStage}
              disabled={stages.length >= MAX_STAGES}
            >
              <Icon name="plus" size={15} />
              添加滤波级
            </button>
            <button
              type="button"
              className="btn btn-ghost"
              onClick={clearStages}
              disabled={stages.length === 0}
            >
              清空全部
            </button>
            {stages.length >= MAX_STAGES && (
              <span className="text-xs text-muted">已达 6 级上限</span>
            )}
          </div>
        </div>
      </section>
    </>
  );
}
