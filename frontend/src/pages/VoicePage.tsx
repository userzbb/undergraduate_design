import { Alert } from "../components/Alert";
import { HwAccelBadge } from "../components/HwAccelBadge";
import { Icon } from "../components/Icon";
import { Switch } from "../components/Switch";
import { useAudio } from "../state/AudioContext";

export function VoicePage() {
  const { state, draft, busy, updateDraft, setNoiseLearn } = useAudio();
  if (!state || !draft) return null;

  const source = state.source;
  const local = state.mode === "local";
  const flags = state.statusFlags;
  const active =
    state.phase === "streaming" || state.phase === "paused" || state.phase === "finishing";
  const vocalMonoBlocked = source.selected && source.mono;

  const noiseState = flags.noiseLearning
    ? { tone: "amber", label: "正在学习（约 1 秒）", pulse: true }
    : flags.noiseReady
      ? { tone: "green", label: "已就绪", pulse: false }
      : { tone: "neutral", label: "未学习", pulse: false };

  const learnDisabled = !active || flags.noiseLearning || busy === "noiseLearn";
  const learnHint = !active
    ? "开始播放后才能学习噪声"
    : flags.noiseLearning
      ? "正在学习当前环境的噪声谱"
      : flags.noiseReady
        ? "重新学习会覆盖当前噪声谱"
        : "播放一段平稳噪声，再点击学习";

  const denoiseBlocked = !flags.noiseReady && !draft.denoise;

  return (
    <>
      <p className="page-lead">
        {local
          ? "本地模式：人声提取与降噪由本机内置 DSP 完成（与板端同一套算法）。人声提取是立体声中置声道 STFT 掩蔽，降噪是学习 1 秒平稳噪声后的谱减，不是 AI 音源分离。修改在点击底部“应用配置”后生效。"
          : "板卡模式：板端的人声提取与降噪均为经典 DSP：人声提取是立体声中置声道 STFT 掩蔽，降噪是学习 1 秒平稳噪声后的谱减，不是 AI 音源分离。修改在点击底部“应用配置”后生效。"}
      </p>

      {source.selected && source.mono && (
        <Alert tone="warn" icon="info">
          {source.monoWarning}
        </Alert>
      )}

      <section className="card" aria-labelledby="card-vocal">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-vocal">
              人声提取
            </h2>
            <p className="card-desc">
              保留立体声中置声道的能量并压低两侧伴奏；仅对双声道源有效。
            </p>
          </div>
          <div className="card-head-side">
            <HwAccelBadge state={state} requested={draft.hwAccel} algo="人声掩蔽 + 谱减" />
          </div>
        </div>
        <div className="card-body">
          <div className="option-row">
            <div className="option-text">
              <span className="option-label">启用中置声道人声提取</span>
              <span className="option-desc">
                {vocalMonoBlocked
                  ? "当前为单声道音频，无法进行中置声道分离，请更换立体声文件。"
                  : local
                    ? "开启后本机对每个 5 ms 输出块做 STFT 掩蔽，可与人声增强滤波、ASR 伴奏过滤自由组合。"
                    : "开启后板端对每个 5 ms 块做 STFT 掩蔽，可与人声增强滤波、ASR 伴奏过滤自由组合。"}
              </span>
            </div>
            <Switch
              checked={draft.vocal}
              disabled={vocalMonoBlocked}
              label="人声提取"
              onChange={(next) => updateDraft((d) => ({ ...d, vocal: next }))}
            />
          </div>
          <hr className="card-divider" />
          <div className="status-line">
            <span>{local ? "本地处理状态" : "板端状态"}</span>
            <span className={`badge badge-${flags.vocalActive ? "green" : "neutral"}`}>
              {flags.vocalActive ? "人声提取生效中" : "未生效"}
            </span>
            <span className={`badge badge-${draft.vocal ? "accent" : "neutral"}`}>
              {draft.vocal ? "配置：开启" : "配置：关闭"}
            </span>
            {state.config.vocal !== draft.vocal && (
              <span className="badge badge-amber">有待应用的更改</span>
            )}
          </div>
        </div>
      </section>

      <section className="card" aria-labelledby="card-denoise">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-denoise">
              噪声降噪
            </h2>
            <p className="card-desc">
              平稳噪声谱减：先学习环境的噪声谱，再按强度从频谱中扣除噪声底。每次重新开始播放都会重置噪声谱。人声提取与噪声降噪均由“硬件加速”页的总开关统一控制。
            </p>
          </div>
        </div>
        <div className="card-body">
          <div className="status-line">
            <span className="option-label">噪声谱</span>
            <span className={`badge badge-${noiseState.tone}`}>
              <span className={`dot dot-${noiseState.tone}${noiseState.pulse ? " dot-pulse" : ""}`} />
              {noiseState.label}
            </span>
            <span className={`badge badge-${flags.denoiseActive ? "green" : "neutral"}`}>
              {flags.denoiseActive ? "降噪生效中" : "降噪未生效"}
            </span>
          </div>

          <div className="option-row">
            <div className="option-text">
              <span className="option-label">启用降噪</span>
              <span className="option-desc">
                {denoiseBlocked
                  ? "需要先播放音频并完成一次噪声学习，才能开启降噪。"
                  : "使用已学习的噪声谱进行谱减；建议播放环境保持平稳。"}
              </span>
            </div>
            <Switch
              checked={draft.denoise}
              disabled={denoiseBlocked}
              label="噪声降噪"
              onChange={(next) => updateDraft((d) => ({ ...d, denoise: next }))}
            />
          </div>

          <div className={`denoise-strength${draft.denoise ? "" : " is-disabled"}`}>
            <div className="denoise-strength-head">
              <label htmlFor="denoise-strength">降噪强度</label>
              <span className="denoise-strength-value">{draft.denoiseStrength}%</span>
            </div>
            <input
              id="denoise-strength"
              className="range"
              type="range"
              min={0}
              max={100}
              step={1}
              value={draft.denoiseStrength}
              onChange={(e) =>
                updateDraft((d) => ({ ...d, denoiseStrength: Number(e.target.value) }))
              }
            />
            <div className="denoise-scale" aria-hidden="true">
              <span>0</span>
              <span>50</span>
              <span>100</span>
            </div>
          </div>

          <div className="row row-between row-wrap">
            <span className="text-xs text-muted">
              {flags.noiseLearning
                ? "正在采集平稳段噪声，请保持环境安静…"
                : flags.noiseReady
                  ? "噪声谱已就绪，可开启降噪并应用配置。"
                  : "播放后点击右侧按钮，采集约 1 秒音频作为噪声谱。"}
            </span>
            <button
              type="button"
              className="btn"
              onClick={() => void setNoiseLearn()}
              disabled={learnDisabled}
              title={learnHint}
            >
              <Icon name="mic" size={15} />
              {busy === "noiseLearn"
                ? "发送中…"
                : flags.noiseLearning
                  ? "学习中…"
                  : flags.noiseReady
                    ? "重新学习噪声"
                    : "学习噪声"}
            </button>
          </div>
          {!active && !flags.noiseReady && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>“学习噪声”需要先开始播放并保持流处于活动状态。</span>
            </div>
          )}
        </div>
      </section>
    </>
  );
}
