import { useEffect, useMemo, useRef } from "react";
import { HwAccelBadge } from "../components/HwAccelBadge";
import { Icon } from "../components/Icon";
import { Kv, KvGrid } from "../components/Kv";
import {
  SPECTRUM_BIN_HZ,
  SPECTRUM_BINS,
  formatCount,
  formatDb,
  formatHz,
} from "../lib/format";
import { drawSpectrum, findPeak } from "../lib/spectrum";
import { subscribeTheme } from "../lib/theme";
import { useAudio } from "../state/AudioContext";

export function SpectrumPage() {
  const { state } = useAudio();
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const spectrum = state?.spectrum ?? null;
  const haveSpectrum = !!state?.haveSpectrum;
  const spectrumRef = useRef<number[] | null>(spectrum);
  spectrumRef.current = haveSpectrum ? spectrum : null;

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    drawSpectrum(canvas, spectrumRef.current);
  }, [spectrum, haveSpectrum]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const redraw = () => drawSpectrum(canvas, spectrumRef.current);
    const observer = new ResizeObserver(redraw);
    observer.observe(canvas);
    const unsubscribe = subscribeTheme(redraw);
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    media.addEventListener("change", redraw);
    return () => {
      observer.disconnect();
      unsubscribe();
      media.removeEventListener("change", redraw);
    };
  }, []);

  const peak = useMemo(
    () => (haveSpectrum && spectrum ? findPeak(spectrum) : null),
    [haveSpectrum, spectrum],
  );

  if (!state) return null;
  const local = state.mode === "local";
  const streaming = state.phase === "streaming";
  const liveLabel = !haveSpectrum
    ? "等待数据"
    : streaming
      ? "实时 · 20 Hz 刷新"
      : state.phase === "paused"
        ? "已暂停 · 保留上一帧"
        : "已停止 · 保留最后一帧";
  const liveDot = !haveSpectrum ? "dot" : streaming ? "dot dot-green dot-pulse" : "dot dot-amber";

  return (
    <>
      <p className="page-lead">
        {local ? "本地模式：跟踪本机 DSP 输出的实时幅度谱。" : "板卡模式：跟踪板端回传的实时幅度谱。"}
        纵轴为 dBFS（−100 至 0 dB），横轴线性覆盖 0–24 kHz；bin k 对应 k × {SPECTRUM_BIN_HZ} Hz，共{" "}
        {SPECTRUM_BINS} 个 bin。
      </p>

      <section className="card" aria-labelledby="card-spectrum">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-spectrum">
              实时频谱
            </h2>
            <p className="card-desc">
              {local
                ? "来自本机 DSP：对每个 5 ms 输出块做 1024 点 Hann 窗 FFT，幅度归一化到 0–65535，界面以 20 Hz 刷新。"
                : "来自板端 SPECTRUM 包（Type 6）：1024 点 Hann 窗 FFT，幅度归一化到 0–65535，每 5 ms 计算一次，界面以 20 Hz 刷新。"}
            </p>
          </div>
          <div className="card-head-side">
            <HwAccelBadge state={state} requested={state.config.hwAccel} algo="频谱 FFT" />
            <span className="badge badge-neutral">512 bins · 46.875 Hz/bin</span>
          </div>
        </div>
        <div className="card-body">
          <div className="spectrum-wrap">
            <canvas
              ref={canvasRef}
              className="spectrum-canvas"
              role="img"
              aria-label={peak ? `实时频谱，峰值 ${formatHz(peak.frequencyHz)}，${formatDb(peak.db)}` : "实时频谱（暂无数据）"}
            />
            {!haveSpectrum && (
              <div className="spectrum-empty">
                <Icon name="spectrum" size={22} />
                <span className="spectrum-empty-title">开始播放后显示实时频谱</span>
                <span>
                  {local
                    ? "在“播放”页开始播放，本机 DSP 开始分析输出块后此处每 50 ms 刷新一次。"
                    : "在“播放”页开始发送音频，板端回传 SPECTRUM 包后此处每 50 ms 刷新一次。"}
                </span>
              </div>
            )}
          </div>

          <KvGrid>
            <Kv
              label="峰值频率"
              value={peak ? formatHz(peak.frequencyHz) : "—"}
              title="忽略 DC 分量后能量最大的 bin 对应频率"
            />
            <Kv
              label="峰值电平"
              value={peak ? formatDb(peak.db) : "—"}
              tone={peak && peak.db > -3 ? "warn" : undefined}
              title="20·log10(mag / 65535)，满量程为 0 dBFS"
            />
            <Kv
              label="峰值 bin"
              value={peak ? `#${peak.bin}` : "—"}
              unit={peak ? `(${peak.bin} × 46.875 Hz)` : undefined}
            />
            <Kv
              label="频谱采样序号"
              value={state.haveSpectrum ? formatCount(state.spectrumSampleIndex) : "—"}
            />
          </KvGrid>

          <div className="spectrum-meta">
            <span>纵轴 −100 ~ 0 dBFS（满量程 65535）· 横轴线性 0–24 kHz</span>
            <span className="status-line">
              <span className={liveDot} />
              {liveLabel}
            </span>
          </div>
        </div>
      </section>
    </>
  );
}
