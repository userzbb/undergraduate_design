import { useAudio } from "../state/AudioContext";
import { ACK_STATUS_TEXT } from "../lib/types";
import type { PageId } from "../state/pages";

const CONFIG_PAGES: ReadonlyArray<PageId> = ["equalizer", "voice", "lyrics", "hardware"];

// Docked status/action row shown below the scroll area on pages that edit
// the configuration draft. It is a normal flex row of .main (not an overlay):
// "应用配置" sends the whole draft as one config update: a CONFIG packet in
// board mode, an immediate DSP update in local mode.
export function ConfigBar({ page }: { page: PageId }) {
  const { state, draft, dirty, busy, applyDraft, resetDraft, presets } = useAudio();
  if (!state || !draft || !CONFIG_PAGES.includes(page)) return null;

  const local = state.mode === "local";
  const presetName = presets.find((p) => p.id === draft.preset)?.name ?? draft.preset ?? "custom";
  const saving = busy === "apply";

  let toneClass = "dot-green";
  let text = "当前为默认旁路配置";
  if (dirty) {
    toneClass = "dot-amber";
    text = `预设“${presetName}”有未应用的更改`;
  } else if (state.configPending) {
    toneClass = "dot-accent dot-pulse";
    text = `配置 #${state.configPendingSeq} 等待板端 ACK`;
  } else if (state.haveAck && !state.lastAck.ok) {
    toneClass = "dot-red";
    const reason = ACK_STATUS_TEXT[state.lastAck.status] ?? (state.lastAck.message || "未知错误");
    text = `${local ? "配置" : "板端配置"} #${state.lastAck.refSeq} 被拒绝：${reason}`;
  } else if (state.configSeq > 0) {
    toneClass = "dot-green";
    text = local
      ? `配置 #${state.configSeq} 已生效（本地处理）`
      : state.haveAck && state.lastAck.ok
        ? `配置 #${state.configSeq} 已确认`
        : state.haveStatus
          ? `配置 #${state.configSeq} 已同步`
          : `配置 #${state.configSeq} 已保存，开始播放时生效`;
  } else {
    const stages = draft.stages ?? [];
    const isBypass =
      draft.preset === "bypass" &&
      stages.length === 0 &&
      !draft.vocal &&
      !draft.denoise &&
      !draft.asr &&
      !draft.asrVocalSource &&
      !draft.hwAccel;
    text = isBypass
      ? "当前为默认旁路配置"
      : `预设“${presetName}”已保存，开始播放时生效`;
  }

  return (
    <div className="config-footer">
      <div className="config-footer-inner">
        <div className="config-bar" role="status" aria-live="polite">
          <div className="config-bar-status">
            <span className={`dot ${toneClass}`} />
            <span className="config-bar-text">{text}</span>
          </div>
          <div className="config-bar-spacer" />
          <button type="button" className="btn btn-sm" onClick={resetDraft} disabled={!dirty || saving}>
            还原
          </button>
          <button
            type="button"
            className="btn btn-primary btn-sm"
            onClick={() => void applyDraft()}
            disabled={!dirty || saving}
          >
            {saving ? "发送中…" : "应用配置"}
          </button>
        </div>
      </div>
    </div>
  );
}
