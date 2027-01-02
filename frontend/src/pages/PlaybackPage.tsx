import { Alert } from "../components/Alert";
import { HwAccelBadge } from "../components/HwAccelBadge";
import { Icon } from "../components/Icon";
import { Kv, KvGrid } from "../components/Kv";
import {
  clamp,
  formatClock,
  formatCount,
  formatPercent,
  formatPhase,
  phaseTone,
} from "../lib/format";
import { localAsrTone } from "../lib/mode";
import type { Levels } from "../lib/types";
import { useAudio } from "../state/AudioContext";
import type { PageId } from "../state/pages";

function levelDb(value: number): string {
  if (value <= 0.0005) return "−∞ dB";
  return `${(20 * Math.log10(value)).toFixed(1)} dB`;
}

function LevelMeter({ label, value }: { label: string; value: number }) {
  const v = clamp(value, 0, 1);
  const tone = v > 0.98 ? " is-clip" : v > 0.8 ? " is-hot" : "";
  return (
    <div className="meter-row">
      <span className="meter-label">{label}</span>
      <div
        className="meter"
        role="meter"
        aria-label={`${label} 电平`}
        aria-valuemin={0}
        aria-valuemax={1}
        aria-valuenow={Number(v.toFixed(3))}
      >
        <div className={`meter-fill${tone}`} style={{ width: `${(v * 100).toFixed(1)}%` }} />
      </div>
      <span className="meter-value">{levelDb(value)}</span>
    </div>
  );
}

function LevelsBlock({ levels }: { levels: Levels }) {
  return (
    <div className="levels">
      <LevelMeter label="L" value={levels.L} />
      <LevelMeter label="R" value={levels.R} />
      <LevelMeter label="M" value={levels.M} />
      <LevelMeter label="S" value={levels.S} />
    </div>
  );
}

export function PlaybackPage({ onNavigate }: { onNavigate: (page: PageId) => void }) {
  const { state, busy, selectFile, start, pause, resume, stop } = useAudio();
  if (!state) return null;

  const source = state.source;
  const local = state.mode === "local";
  const streaming = state.phase === "streaming";
  const paused = state.phase === "paused";
  const active = streaming || paused || state.phase === "finishing";
  const total = state.inputBlocksTotal || source.blocks;
  const sent = state.inputBlocksSent;
  const ratio = total > 0 ? clamp(sent / total, 0, 1) : 0;
  const playedMs = source.selected ? Math.min(sent * 5, source.durationMs) : 0;
  const lossPct = state.txAudioPackets > 0 ? state.rxMissing / state.txAudioPackets : 0;
  const tone = phaseTone(state.phase);
  const localHealth = state.localAsr;
  const localTone = localAsrTone(localHealth);

  const connectionText = local
    ? active
      ? "本地实时处理中"
      : state.phase === "finished"
        ? "本地处理完成"
        : "本地引擎待机"
    : state.connected
      ? "板卡已连接"
      : active
        ? "等待板卡响应"
        : "板卡未连接";

  return (
    <>
      <p className="page-lead">
        {local
          ? "本地模式：音频在本机解码后，由内置 DSP（滤波 / EQ、人声提取、降噪、频谱）逐块处理并送入 winmm 播放；字幕直接调用本机 ASR 服务，不连接开发板、不经过 UDP。支持 WAV / MP3（纯 Go 解码）以及 FLAC / OGG / AAC / M4A / Opus（经 ffmpeg 解码为 48 kHz 立体声 PCM）。"
          : "板卡模式（UDP）：选择音频文件并发送到 AX7Z020，板端完成滤波、人声提取、降噪并回传实时结果，本机经 winmm 同步输出回传音频。支持 WAV / MP3（纯 Go 解码）以及 FLAC / OGG / AAC / M4A / Opus（经 ffmpeg 解码为 48 kHz 立体声 PCM，每块 5 ms / 240 帧）。"}
      </p>

      <section className="card" aria-labelledby="card-source">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-source">
              音频源
            </h2>
            <p className="card-desc">
              {local
                ? "解码结果直接进入本机 DSP，不发送任何网络数据。"
                : "每块 5 ms / 240 帧立体声 PCM；播放中不可更换文件，请先停止。"}
            </p>
          </div>
          <div className="card-head-side">
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => void selectFile()}
              disabled={active || busy === "selectFile"}
              title={active ? "请先停止播放再更换音频文件" : undefined}
            >
              <Icon name="audio" size={15} />
              {busy === "selectFile" ? "打开中…" : source.selected ? "更换文件…" : "选择文件…"}
            </button>
          </div>
        </div>
        <div className="card-body">
          {source.selected ? (
            <>
              <div className="source-row">
                <div className="source-icon">
                  <Icon name="audio" size={22} />
                </div>
                <div className="source-main">
                  <span className="source-name" title={source.path}>
                    {source.name}
                  </span>
                  <span className="source-sub" title={source.path}>
                    {source.path}
                  </span>
                </div>
              </div>
              <KvGrid>
                <Kv
                  label="格式 / 解码"
                  value={`${source.format.toUpperCase()} / ${source.decoder === "ffmpeg" ? "ffmpeg" : "纯 Go"}`}
                />
                <Kv label="源采样率" value={formatCount(source.sampleRate)} unit="Hz" />
                <Kv
                  label="声道"
                  value={source.channels === 1 ? "单声道" : `${source.channels} 声道`}
                  tone={source.mono ? "warn" : undefined}
                />
                <Kv
                  label="时长"
                  value={formatClock(source.durationMs)}
                  unit={`(${(source.durationMs / 1000).toFixed(1)} s)`}
                />
                <Kv label="帧数" value={formatCount(source.frames)} />
                <Kv label="发送数据块" value={formatCount(source.blocks)} unit="×5 ms" />
              </KvGrid>
              {source.monoWarning && <Alert tone="warn">{source.monoWarning}</Alert>}
            </>
          ) : (
            <div className="empty-note">
              尚未选择音频文件。点击“选择文件…”载入一段音频后即可开始播放。
            </div>
          )}
        </div>
      </section>

      <section className="card" aria-labelledby="card-playback">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-playback">
              播放与传输
            </h2>
            <p className="card-desc">
              {local
                ? "开始后创建本地会话并应用当前配置；暂停冻结处理并暂停 winmm 输出，停止结束本次会话。每次新会话都会重置噪声谱。"
                : "开始后先发送 CONFIG 并建立 UDP 会话；暂停保留会话，停止结束本次流。每次新会话都会重置板端噪声谱。"}
            </p>
          </div>
          <div className="card-head-side">
            <HwAccelBadge state={state} requested={state.config.hwAccel} algo="STFT/ISTFT + DSP" />
            <span className={`badge badge-${tone}`}>{formatPhase(state.phase)}</span>
          </div>
        </div>
        <div className="card-body">
          <div className="transport-row">
            <button
              type="button"
              className="btn btn-primary btn-lg"
              onClick={() => void start()}
              disabled={!source.selected || active || busy === "start"}
            >
              <Icon name="play" size={15} />
              {busy === "start" ? "启动中…" : "开始播放"}
            </button>
            <button
              type="button"
              className="btn"
              onClick={() => void pause()}
              disabled={!streaming || busy === "pause"}
            >
              <Icon name="pause" size={14} />
              暂停
            </button>
            <button
              type="button"
              className="btn"
              onClick={() => void resume()}
              disabled={!paused || busy === "resume"}
            >
              <Icon name="play" size={14} />
              继续
            </button>
            <button
              type="button"
              className="btn"
              onClick={() => void stop()}
              disabled={!active || busy === "stop"}
            >
              <Icon name="stop" size={13} />
              停止
            </button>
            <div className="transport-phase">
              <span className="status-line">
                <span
                  className={`dot ${
                    local
                      ? streaming
                        ? "dot-green dot-pulse"
                        : active
                          ? "dot-amber"
                          : "dot-neutral"
                      : state.connected
                        ? "dot-green"
                        : active
                          ? "dot-amber"
                          : "dot-accent"
                  }`}
                />
                {connectionText}
              </span>
            </div>
          </div>

          <div className="progress-block">
            <div className="progress-head">
              <span>
                已发送 <strong>{formatCount(sent)}</strong> / {formatCount(total)} 块
              </span>
              <strong>{(ratio * 100).toFixed(1)}%</strong>
            </div>
            <div
              className="progress"
              role="progressbar"
              aria-label="播放进度"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={Math.round(ratio * 100)}
            >
              <div className="progress-fill" style={{ width: `${(ratio * 100).toFixed(1)}%` }} />
            </div>
            <div className="progress-foot">
              <span className="mono">
                {formatClock(playedMs)} / {formatClock(source.durationMs)}
              </span>
              <span>
                会话 #{state.session || "—"} ·{" "}
                {local ? "本地处理（无 UDP）" : `目标 ${state.board}`}
              </span>
            </div>
          </div>

          <div className="notice-line">
            <Icon name="info" size={14} />
            <span>{state.notice || "就绪：选择文件后点击“开始播放”。"}</span>
          </div>
        </div>
      </section>

      <div className="grid-2">
        <section className="card" aria-labelledby="card-levels">
          <div className="card-head">
            <div className="card-head-main">
              <h2 className="card-title" id="card-levels">
                电平与 winmm 输出
              </h2>
              <p className="card-desc">
                输出音频的平滑 RMS 电平（L / R / 中置 M / 侧声道 S）与 winmm 输出队列。
              </p>
            </div>
          </div>
          <div className="card-body">
            <LevelsBlock levels={state.levels} />
            <hr className="card-divider" />
            <KvGrid>
              <Kv
                label="winmm 输出"
                value={state.playerActive ? (state.playerStats.paused ? "已暂停" : "已打开") : "未打开"}
              />
              <Kv label="输出队列" value={`${state.playerStats.queued} / 8`} unit="块" />
              <Kv
                label="本地欠载"
                value={formatCount(state.playerStats.underruns)}
                tone={state.playerStats.underruns > 0 ? "warn" : undefined}
              />
              <Kv
                label="本地溢出"
                value={formatCount(state.playerStats.overruns)}
                tone={state.playerStats.overruns > 0 ? "warn" : undefined}
              />
              <Kv label="已写块" value={formatCount(state.playerStats.written)} />
              <Kv label="估算端到端延迟" value={state.estimatedLatencyMs.toFixed(0)} unit="ms" />
            </KvGrid>
          </div>
        </section>

        {local ? (
          <section className="card" aria-labelledby="card-local-dsp">
            <div className="card-head">
              <div className="card-head-main">
                <h2 className="card-title" id="card-local-dsp">
                  本地 DSP 与 ASR 服务
                </h2>
                <p className="card-desc">
                  本地模式在本机完成与板端相同的 DSP 链，并直接调用本机 ASR HTTP 服务，不连接开发板。
                </p>
              </div>
              <div className="card-head-side">
                <button
                  type="button"
                  className="btn btn-ghost btn-sm"
                  onClick={() => onNavigate("diagnostics")}
                >
                  本地设置
                </button>
              </div>
            </div>
            <div className="card-body">
              <KvGrid>
                <Kv label="处理块数" value={formatCount(state.txAudioPackets)} />
                <Kv label="处理耗时均值" value={formatCount(state.status.processingUsAvg)} unit="µs" />
                <Kv label="处理耗时峰值" value={formatCount(state.status.processingUsMax)} unit="µs" />
                <Kv
                  label="削波样点"
                  value={formatCount(state.status.clippedSamples)}
                  tone={state.status.clippedSamples > 0 ? "warn" : undefined}
                />
                <Kv
                  label="ASR 服务"
                  value={!localHealth.checked ? "未检查" : localHealth.ok ? "就绪" : "不可用"}
                  tone={localTone === "green" ? "ok" : localTone === "red" ? "bad" : undefined}
                />
                <Kv
                  label="本地配置"
                  value={state.configSeq > 0 ? `#${state.configSeq} 已生效` : "默认旁路"}
                  tone={state.haveAck && !state.lastAck.ok ? "bad" : state.configSeq > 0 ? "ok" : undefined}
                />
              </KvGrid>
              <div className="notice-line">
                <Icon name="info" size={14} />
                <span>
                  {localHealth.checked
                    ? `ASR ${state.localAsrUrl}：${localHealth.message || (localHealth.ok ? "服务正常" : "不可用")}`
                    : `ASR 服务地址 ${state.localAsrUrl}，尚未检查健康状态。`}
                </span>
              </div>
              {state.lastError && <Alert tone="error">{state.lastError}</Alert>}
            </div>
          </section>
        ) : (
          <section className="card" aria-labelledby="card-udp">
            <div className="card-head">
              <div className="card-head-main">
                <h2 className="card-title" id="card-udp">
                  UDP 链路
                </h2>
                <p className="card-desc">PC 侧统计的往返时延、丢包与乱序；每秒发送一次 PING。</p>
              </div>
              <div className="card-head-side">
                <button
                  type="button"
                  className="btn btn-ghost btn-sm"
                  onClick={() => onNavigate("diagnostics")}
                >
                  详细诊断
                </button>
              </div>
            </div>
            <div className="card-body">
              <KvGrid>
                <Kv
                  label="RTT"
                  value={state.rttMs > 0 ? state.rttMs : "—"}
                  unit="ms"
                  tone={state.rttMs > 80 ? "warn" : undefined}
                />
                <Kv
                  label="丢包"
                  value={formatCount(state.rxMissing)}
                  unit={state.txAudioPackets > 0 ? `(${formatPercent(lossPct, 2)})` : ""}
                  tone={state.rxMissing > 0 ? "warn" : undefined}
                />
                <Kv
                  label="乱序"
                  value={formatCount(state.reordered)}
                  tone={state.reordered > 0 ? "warn" : undefined}
                />
                <Kv
                  label="收 / 发音频包"
                  value={`${formatCount(state.rxAudioPackets)} / ${formatCount(state.txAudioPackets)}`}
                />
                <Kv label="迟到 / 重复" value={`${formatCount(state.late)} / ${formatCount(state.duplicate)}`} />
                <Kv
                  label="发送错误"
                  value={formatCount(state.sendErrors + state.badPackets + state.sessionMismatch)}
                  tone={
                    state.sendErrors + state.badPackets + state.sessionMismatch > 0 ? "bad" : undefined
                  }
                />
              </KvGrid>
              {state.lastError && <Alert tone="error">{state.lastError}</Alert>}
            </div>
          </section>
        )}
      </div>
    </>
  );
}
