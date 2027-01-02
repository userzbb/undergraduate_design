import { useEffect, useState } from "react";
import { Alert } from "../components/Alert";
import { Icon } from "../components/Icon";
import { Segmented, type SegmentedOption } from "../components/Segmented";
import { Switch } from "../components/Switch";
import { asrStatusTone, formatLanguage, formatWindow } from "../lib/format";
import { asrReadyForMode, localAsrTone } from "../lib/mode";
import { ASR_STATUS_TEXT, type ASRLanguage, type ASRRecord } from "../lib/types";
import { useAudio } from "../state/AudioContext";

const LANGUAGE_OPTIONS: ReadonlyArray<SegmentedOption<ASRLanguage>> = [
  { value: "auto", label: "自动" },
  { value: "zh", label: "中文" },
  { value: "en", label: "English" },
];

function normalizeLang(value: string): ASRLanguage {
  if (value === "zh" || value === "en") return value;
  return "auto";
}

function statusLabel(status: number): string {
  return ASR_STATUS_TEXT[status] ?? `状态 ${status}`;
}

function SubtitleStage({ record, active }: { record: ASRRecord | null; active: boolean }) {
  if (!record) {
    return (
      <div className="asr-stage">
        <div className="empty-note">
          {active
            ? "尚无字幕结果。ASR 按 10 秒窗口、每 2 秒步进滚动识别，重叠部分自动合并去重，结果会显示在这里。"
            : "ASR 尚未启用。在上方开启“启用 ASR 识别”并应用配置，开始播放后即可看到滚动字幕。"}
        </div>
      </div>
    );
  }
  const tone = asrStatusTone(record.status);
  const emptyText = record.status === 2 || record.text.trim() === "";
  const isError = record.status === 1;
  return (
    <div className="asr-stage" aria-live="polite">
      <div className="asr-stage-meta">
        <span className="asr-stage-range">{formatWindow(record.windowStartMs, record.windowEndMs)}</span>
        <span className="badge badge-neutral">{formatLanguage(record.language)}</span>
        <span className={`badge badge-${tone}`}>
          <span className={`dot dot-${tone}`} />
          {statusLabel(record.status)}
        </span>
        {record.final && <span className="badge badge-outline">最终结果</span>}
        <span className="mono">#{record.resultSeq}</span>
      </div>
      {isError ? (
        <p className="asr-stage-text is-error">{record.text || "ASR 服务返回错误"}</p>
      ) : emptyText ? (
        <p className="asr-stage-text is-empty">（该时间窗未识别到语音）</p>
      ) : (
        <p className="asr-stage-text">{record.text}</p>
      )}
    </div>
  );
}

export function LyricsPage() {
  const { state, draft, busy, updateDraft, setASRLanguage, checkLocalASR } = useAudio();
  const [selectedSeq, setSelectedSeq] = useState<number | null>(null);

  const latestSeq = state?.asr.resultSeq ?? 0;
  useEffect(() => {
    setSelectedSeq(null);
  }, [latestSeq]);

  if (!state || !draft) return null;

  const flags = state.statusFlags;
  const local = state.mode === "local";
  const history = state.asrHistory ?? [];
  const reversed = [...history].reverse();
  const current: ASRRecord | null = state.haveASR ? state.asr : null;
  const shown =
    (selectedSeq !== null ? history.find((r) => r.resultSeq === selectedSeq) : undefined) ?? current;
  const langValue = normalizeLang(state.asrLanguage);
  const ready = asrReadyForMode(state);
  const localTone = localAsrTone(state.localAsr);
  const asrUnavailable = draft.asr && ready === false;
  const readinessTone = local ? localTone : ready === null ? "neutral" : ready ? "green" : "red";
  const readinessLabel = local
    ? `本机 ASR 服务${ready === null ? "未检查" : ready ? "就绪" : "不可用"}`
    : `板端 ASR${ready === null ? "未知" : ready ? "就绪" : "不可用"}`;

  return (
    <>
      <p className="page-lead">
        {local
          ? "本地模式：本机每 2 秒取最近 10 秒音频，直接调用本机 ASR HTTP 服务（/v1/transcribe）；重叠窗口的输出会滚动合并去重，完整句子进入“最近结果”，尾部未说完的部分作为当前字幕持续更新。支持中文与 English，可先过滤伴奏再识别人声。"
          : "板卡模式：板端按识别窗口节拍调用本机 ASR 服务，识别结果以 ASR_RESULT（Type 11）回传并滚动显示（板端窗口长度由板端配置决定）。支持中文与 English，可先过滤伴奏再识别人声。"}
      </p>

      <section className="card" aria-labelledby="card-asr-config">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-asr-config">
              ASR 设置
            </h2>
            <p className="card-desc">
              开关与伴奏过滤属于配置，点击底部“应用配置”后发送；语言偏好单独保存为客户端选项。
            </p>
          </div>
          <div className="card-head-side">
            <span className={`badge badge-${readinessTone}`}>
              <span className={`dot dot-${readinessTone}`} />
              {readinessLabel}
            </span>
            {flags.asrActive && <span className="badge badge-accent">识别中</span>}
          </div>
        </div>
        <div className="card-body">
          <div className="notice-line">
            <Icon name="info" size={14} />
            <span>
              语音识别始终由电脑端本机服务完成，不使用板端硬件加速，本页没有硬件加速开关；硬件加速仅作用于音频处理，可在“硬件加速”页面设置。
            </span>
          </div>
          <div className="option-row">
            <div className="option-text">
              <span className="option-label">启用 ASR 识别</span>
              <span className="option-desc">
                {local
                  ? "映射到本地配置。关闭后本机不再向 ASR 服务发送识别窗口，已有字幕仍保留在下方供查看。"
                  : "映射到 CONFIG FlagASR。关闭后板端不发送识别请求，已有字幕仍保留在下方供查看。"}
              </span>
            </div>
            <Switch
              checked={draft.asr}
              label="启用 ASR 识别"
              disabled={ready === false && !draft.asr}
              onChange={(next) => {
                if (ready === false && next) return;
                updateDraft((d) => ({ ...d, asr: next }));
              }}
            />
          </div>

          <hr className="card-divider" />

          <div className="option-row">
            <div className="option-text">
              <span className="option-label">识别语言偏好</span>
              <span className="option-desc">
                {local
                  ? "保存在客户端并作为 /v1/transcribe 的 language 参数直接发送（auto / zh / en）；“自动”由 ASR 服务检测语种。"
                  : "保存在客户端（auto / zh / en）。实际请求语言由板端 --asr-language 决定；“自动”由 ASR 服务检测语种。"}
              </span>
            </div>
            <Segmented
              label="识别语言偏好"
              value={langValue}
              options={LANGUAGE_OPTIONS}
              disabled={busy === "language"}
              onChange={(next) => {
                if (next !== langValue) void setASRLanguage(next);
              }}
            />
          </div>

          <hr className="card-divider" />

          <label className="check-label">
            <input
              type="checkbox"
              className="checkbox"
              checked={draft.asrVocalSource}
              onChange={(e) => {
                const checked = e.target.checked;
                updateDraft((d) => ({ ...d, asrVocalSource: checked }));
              }}
            />
            <span>
              <span className="option-label">先过滤伴奏再识别（人声提取后送 ASR）</span>
              <span className="option-desc block">
                {local
                  ? "映射到本地 FlagASRVocalSource，与播放用的人声提取开关相互独立：本机先做人声提取，再把单声道人声送给 ASR 服务，而播放仍是原始混音。"
                  : "映射到 FlagASRVocalSource，与“人声与降噪”页的播放人声提取开关相互独立：即使播放仍是原始混音，也能只把人声送去做识别。"}
              </span>
            </span>
          </label>

          <div className="status-line">
            <span>当前配置</span>
            <span className={`badge badge-${draft.asr ? "accent" : "neutral"}`}>
              ASR {draft.asr ? "开启" : "关闭"}
            </span>
            <span className={`badge badge-${draft.asrVocalSource ? "accent" : "neutral"}`}>
              伴奏过滤 {draft.asrVocalSource ? "开启" : "关闭"}
            </span>
            <span className={`badge badge-${draft.vocal ? "accent" : "neutral"}`}>
              播放人声提取 {draft.vocal ? "开启" : "关闭"}
            </span>
          </div>

          {local && (
            <div className="asr-health">
              <span>本机服务</span>
              <span className="mono">{state.localAsrUrl}</span>
              <span className={`badge badge-${localTone}`}>
                <span className={`dot dot-${localTone}`} />
                {!state.localAsr.checked ? "未检查" : state.localAsr.ok ? "服务正常" : "不可用"}
              </span>
              <span className="asr-health-msg">
                {state.localAsr.checked ? state.localAsr.message : "尚未检查健康状态"}
              </span>
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                onClick={() => void checkLocalASR()}
                disabled={busy === "asrCheck"}
              >
                {busy === "asrCheck" ? "检查中…" : "重新检查"}
              </button>
            </div>
          )}

          {ready === false && (
            <Alert tone="warn">
              {local
                ? `本机 ASR 服务当前不可用${state.localAsr.checked && state.localAsr.message ? `（${state.localAsr.message}）` : ""}：可在“连接与诊断”一键启动本机 ASR 服务。EQ、人声提取、降噪与播放不受影响；ASR 保持关闭，其它设置仍可正常应用。`
                : "板端 ASR 当前不可用（请检查板端 --asr-url 与本机 ASR 服务）。EQ、人声提取、降噪与播放不受影响；ASR 保持关闭，其它设置仍可正常应用。"}
            </Alert>
          )}
          {asrUnavailable && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>
                当前草稿开启了 ASR，但服务尚未就绪：应用配置时会保持 ASR 关闭，其它更改照常生效；服务就绪后重新开启并应用即可。
              </span>
            </div>
          )}
          {ready === null && (draft.asr || local) && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>
                {local
                  ? "尚未确认本机 ASR 服务状态：若服务不可用，应用配置时会自动保持 ASR 关闭，其它设置不受影响。"
                  : "尚未收到板端状态：若板端 ASR 未就绪，应用配置时会自动保持 ASR 关闭，其它设置不受影响。"}
              </span>
            </div>
          )}
        </div>
      </section>

      <section className="card" aria-labelledby="card-subtitle">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-subtitle">
              当前字幕
            </h2>
            <p className="card-desc">
              显示滚动字幕（重叠窗口自动合并去重，完整句子进入历史、尾部实时更新）的文本、时间范围（音频流位置）、语种与状态（0 成功 / 1 错误 / 2 空结果）。
            </p>
          </div>
        </div>
        <div className="card-body">
          <SubtitleStage record={shown} active={draft.asr || state.config.asr} />
          {shown && !state.haveASR && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>正在查看历史结果；新的识别窗口到达后会自动回到最新字幕。</span>
            </div>
          )}
        </div>
      </section>

      <section className="card" aria-labelledby="card-history">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-history">
              最近结果
            </h2>
            <p className="card-desc">保留最近 {history.length} / 20 条识别窗口，点击可在大字幕区回看。</p>
          </div>
        </div>
        <div className="card-body">
          {reversed.length === 0 ? (
            <div className="empty-note">暂无历史字幕。启用 ASR 并开始播放后，识别结果会逐条追加到这里。</div>
          ) : (
            <div className="asr-history">
              {reversed.map((rec) => {
                const tone = asrStatusTone(rec.status);
                const isSelected = shown?.resultSeq === rec.resultSeq;
                const text =
                  rec.status === 1
                    ? rec.text || "ASR 服务返回错误"
                    : rec.text.trim() === ""
                      ? "（空结果）"
                      : rec.text;
                return (
                  <button
                    key={rec.resultSeq}
                    type="button"
                    className="asr-history-item"
                    aria-current={isSelected}
                    onClick={() => setSelectedSeq(rec.resultSeq)}
                  >
                    <span className="asr-history-range">{formatWindow(rec.windowStartMs, rec.windowEndMs)}</span>
                    <span className="badge badge-neutral">{formatLanguage(rec.language)}</span>
                    <span className={`asr-status-cell text-${tone === "green" ? "ok" : tone === "red" ? "danger" : "muted"}`}>
                      <span className={`dot dot-${tone}`} />
                      {statusLabel(rec.status)}
                    </span>
                    <span
                      className={`asr-history-text${rec.status === 1 ? " is-error" : rec.text.trim() === "" ? " is-muted" : ""}`}
                    >
                      {text}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </section>
    </>
  );
}
