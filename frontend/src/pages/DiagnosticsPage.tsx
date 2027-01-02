import { useEffect, useState } from "react";
import { Alert } from "../components/Alert";
import { Icon } from "../components/Icon";
import { Kv, KvGrid } from "../components/Kv";
import { LedMirror } from "../components/LedMirror";
import { Switch } from "../components/Switch";
import {
  formatCount,
  formatPercent,
  formatPhase,
  formatUptime,
  phaseTone,
} from "../lib/format";
import { deriveLeds } from "../lib/leds";
import { asrServiceBadge, hwAccelStatus, isStreamActive, localAsrTone } from "../lib/mode";
import { ACK_STATUS_TEXT, ASR_MODEL_OPTIONS, type RunMode, type StatusFlags, type UIState } from "../lib/types";
import { useAudio } from "../state/AudioContext";

const FLAG_ITEMS: ReadonlyArray<{ key: keyof StatusFlags; label: string }> = [
  { key: "plReady", label: "PL 就绪" },
  { key: "streamActive", label: "流活动" },
  { key: "vocalActive", label: "人声生效" },
  { key: "denoiseActive", label: "降噪生效" },
  { key: "noiseReady", label: "噪声谱就绪" },
  { key: "noiseLearning", label: "噪声学习中" },
  { key: "asrReady", label: "ASR 就绪" },
  { key: "asrActive", label: "ASR 活动中" },
  { key: "hwReady", label: "硬件就绪" },
  { key: "hwActive", label: "硬件加速中" },
];

const MODE_CARDS: ReadonlyArray<{ mode: RunMode; title: string; icon: "plug" | "headphones"; desc: string }> = [
  {
    mode: "board",
    title: "板卡模式（UDP）",
    icon: "plug",
    desc: "音频与配置经 UDP 发到 AX7Z020 板卡，由板端 DSP 处理并回传音频、频谱与字幕；板端通过 --asr-url 调用本机 ASR 服务。",
  },
  {
    mode: "local",
    title: "本地模式",
    icon: "headphones",
    desc: "不连接开发板：本机解码后由内置 DSP（EQ、人声、降噪、频谱）处理并直接经 winmm 播放；本机直接调用 ASR 服务生成字幕，不发送 UDP，也不驱动板载 LED。",
  },
];

function AckErrorsCard({ state }: { state: UIState }) {
  const ack = state.lastAck;
  const ackText = !state.haveAck
    ? "尚未收到配置确认"
    : ack.ok
      ? `配置 #${ack.refSeq} 已确认（OK）`
      : ack.timeout
        ? `配置 #${ack.refSeq} 等待 ACK 超时`
        : `配置 #${ack.refSeq} 被拒绝：${ACK_STATUS_TEXT[ack.status] ?? (ack.message || "未知错误")}`;

  return (
    <section className="card" aria-labelledby="card-errors">
      <div className="card-head">
        <div className="card-head-main">
          <h2 className="card-title" id="card-errors">
            最近确认与错误
          </h2>
          <p className="card-desc">
            {state.mode === "local" ? "最近一次本地配置的应用结果、引擎错误与状态提示。" : "最近一次 CONFIG 的板端 ACK、引擎错误与状态提示。"}
          </p>
        </div>
      </div>
      <div className="card-body">
        <KvGrid>
          <Kv label="配置请求序号" value={state.configSeq > 0 ? `#${state.configSeq}` : "—"} />
          <Kv label="已确认序号" value={state.boardConfigSeq > 0 ? `#${state.boardConfigSeq}` : "—"} />
          <Kv
            label="确认状态"
            value={!state.haveAck ? "—" : ack.ok ? "OK" : ack.timeout ? "超时" : `错误 ${ack.status}`}
            tone={!state.haveAck ? undefined : ack.ok ? "ok" : "bad"}
          />
          <Kv
            label="等待确认"
            value={state.configPending ? `#${state.configPendingSeq}` : "无"}
            tone={state.configPending ? "warn" : undefined}
          />
        </KvGrid>
        <div className="status-line">
          <Icon name={ack.ok ? "check" : "info"} size={14} />
          <span>{ackText}</span>
        </div>
        {state.lastError ? (
          <Alert tone="error" title="最近错误">
            {state.lastError}
          </Alert>
        ) : (
          <div className="notice-line">
            <Icon name="check" size={14} />
            <span>当前没有引擎错误。</span>
          </div>
        )}
        {state.notice && (
          <div className="notice-line">
            <Icon name="info" size={14} />
            <span>{state.notice}</span>
          </div>
        )}
      </div>
    </section>
  );
}

export function DiagnosticsPage({ onNavigate }: { onNavigate?: (page: "hardware") => void } = {}) {
  const {
    state,
    busy,
    backend,
    setBoardAddress,
    setMode,
    setLocalASRURL,
    setAsrModel,
    checkLocalASR,
    resetSettings,
    startLocalASR,
    stopLocalASR,
    pickASRFolder,
    saveASRSettings,
    asrActionError,
    dismissAsrActionError,
  } = useAudio();
  const [address, setAddress] = useState("");
  const [asrUrl, setAsrUrl] = useState("");
  const [asrDirDraft, setAsrDirDraft] = useState("");

  const boardValue = state?.board ?? "";
  const asrValue = state?.localAsrUrl ?? "";
  const asrDirValue = state?.asrService.asrDir ?? "";
  useEffect(() => {
    setAddress(boardValue);
  }, [boardValue]);
  useEffect(() => {
    setAsrUrl(asrValue);
  }, [asrValue]);
  useEffect(() => {
    setAsrDirDraft(asrDirValue);
  }, [asrDirValue]);

  if (!state) return null;

  const mode: RunMode = state.mode;
  const local = mode === "local";
  const active = isStreamActive(state);
  const flags = state.statusFlags;
  const hw = hwAccelStatus(state, state.config.hwAccel);
  const leds = deriveLeds(state);
  const lossPct = state.txAudioPackets > 0 ? state.rxMissing / state.txAudioPackets : 0;
  const health = state.localAsr;
  const healthTone = localAsrTone(health);
  const asrDirty = asrUrl.trim().replace(/\/+$/, "") !== state.localAsrUrl;

  const svc = state.asrService;
  const svcRunning = svc.state === "starting" || svc.state === "ready";
  const svcBadge = asrServiceBadge(svc);
  const svcModel = svc.model || state.asrModel;
  const externalSvc = svc.state === "stopped" && state.localAsr.ok;
  const svcBusy = busy === "asrServiceStart" || busy === "asrServiceStop";
  const folderBusy = busy === "asrPick" || busy === "asrSave";
  const asrDirDirty = asrDirDraft.trim() !== svc.asrDir;
  const svcLog = (svc.logTail ?? []).slice(-8);
  const healthBadgeTone = svc.state === "starting" ? "neutral" : healthTone;
  const healthBadgeLabel =
    svc.state === "starting" ? "等待服务" : !health.checked ? "未检查" : health.ok ? "可用" : "不可用";

  const submitAddress = () => {
    void setBoardAddress(address.trim());
  };
  const saveFolder = () => {
    void saveASRSettings(asrDirDraft.trim());
  };
  const pickFolder = async () => {
    const picked = await pickASRFolder();
    if (!picked) return;
    setAsrDirDraft(picked);
    await saveASRSettings(picked);
  };
  const toggleService = (next: boolean) => {
    if (svcBusy) return;
    if (next) void startLocalASR();
    else void stopLocalASR();
  };

  return (
    <>
      <p className="page-lead">
        选择运行模式、配置本机 ASR 服务地址，并查看连接、UDP 链路、板载 LED 镜像与板端状态。板卡模式与本地模式共用同一个本机
        ASR HTTP 服务（默认 127.0.0.1:8765），区别只在于由谁调用它。
      </p>

      <section className="card" aria-labelledby="card-mode">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-mode">
              运行模式
            </h2>
            <p className="card-desc">
              切换模式会在下一次“开始播放”时生效；播放进行中需先停止。顶部栏也提供同样的快捷切换。
            </p>
          </div>
          <div className="card-head-side">
            <span className={`badge badge-${local ? "accent" : "neutral"}`}>
              {local ? "当前：本地模式" : "当前：板卡模式"}
            </span>
          </div>
        </div>
        <div className="card-body">
          <div className="mode-grid" role="radiogroup" aria-label="运行模式">
            {MODE_CARDS.map((item) => {
              const checked = mode === item.mode;
              return (
                <button
                  key={item.mode}
                  type="button"
                  role="radio"
                  aria-checked={checked}
                  className="mode-card"
                  disabled={active || busy === "mode"}
                  onClick={() => {
                    if (!checked) void setMode(item.mode);
                  }}
                >
                  <span className="mode-radio" aria-hidden="true" />
                  <span className="mode-body">
                    <span className="mode-title">
                      <Icon name={item.icon} size={15} />
                      {item.title}
                    </span>
                    <span className="mode-desc">{item.desc}</span>
                  </span>
                </button>
              );
            })}
          </div>
          {active && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>正在播放中：停止播放后才能切换运行模式。</span>
            </div>
          )}
        </div>
      </section>

      <section className="card" aria-labelledby="card-local-asr">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-local-asr">
              本机 ASR 服务
            </h2>
            <p className="card-desc">
              {local
                ? "本地模式直接调用该服务：每 2 秒取最近 10 秒音频 POST 到 /v1/transcribe（10 秒窗、2 秒步进，重叠文本自动合并去重）。"
                : "板卡模式下由板端通过 --asr-url 调用同一个本机 ASR 服务；这里仅显示客户端保存的本地模式地址与本机服务健康状态。"}
            </p>
          </div>
          <div className="card-head-side">
            <span className={`badge badge-${svcBadge.tone}`}>
              <span className={`dot dot-${svcBadge.tone}${svc.state === "starting" ? " dot-pulse" : ""}`} />
              {svcBadge.label}
            </span>
          </div>
        </div>
        <div className="card-body">
          {asrActionError && (
            <Alert tone="error" title="ASR 服务操作失败" onDismiss={dismissAsrActionError}>
              {asrActionError}
            </Alert>
          )}

          <div className="asr-service">
            <div className="asr-service-head">
              <div className="option-row grow">
                <div className="option-text">
                  <span className="option-label">{svcRunning ? "停止本机 ASR 服务" : "启动本机 ASR 服务"}</span>
                  <span className="option-desc">
                    {svcRunning ? (
                      <>
                        服务进程运行中（PID {svc.pid || "—"}）：关闭开关会结束整个进程树。本地模式调用{" "}
                        <span className="mono">{svc.localUrl}</span>，板卡模式由板端调用{" "}
                        <span className="mono">{svc.boardUrl}</span>。
                      </>
                    ) : (
                      <>
                        由客户端在所选文件夹中执行{" "}
                        <span className="code-inline">
                          uv run --project &lt;asr&gt; --frozen python server.py --model {svcModel} --host 0.0.0.0 --port{" "}
                          {svc.port}
                        </span>
                        （项目声明 gpu extra 时追加 --extra gpu）；首次加载 {svcModel} 模型可能需要 10–20 秒，关闭窗口时会自动停止。
                      </>
                    )}
                  </span>
                </div>
                <Switch
                  checked={svcRunning}
                  label={svcRunning ? "停止本机 ASR 服务" : "启动本机 ASR 服务"}
                  disabled={(!svc.configured && !svcRunning) || svcBusy}
                  onChange={toggleService}
                />
              </div>
              <div className="asr-service-badges">
                <span className={`badge badge-${svcBadge.tone}`}>
                  <span className={`dot dot-${svcBadge.tone}${svc.state === "starting" ? " dot-pulse" : ""}`} />
                  {svcBadge.label}
                </span>
                {svc.pid > 0 && <span className="mono text-2xs">PID {svc.pid}</span>}
                <span className={`badge badge-${healthBadgeTone}`}>
                  <span className={`dot dot-${healthBadgeTone}`} />
                  健康：{healthBadgeLabel}
                </span>
              </div>
            </div>
            <div className={`asr-service-msg${svc.state === "error" ? " is-error" : ""}`} role="status">
              {svc.message}
            </div>
            {svc.state === "error" && svc.configured && (
              <div className="status-line">
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => void startLocalASR()}
                  disabled={svcBusy}
                >
                  <Icon name="reset" size={13} />
                  {busy === "asrServiceStart" ? "启动中…" : "重试启动"}
                </button>
                <span className="text-xs text-muted">排查后可直接重试；ASR 未就绪不影响 EQ、人声、降噪与播放。</span>
              </div>
            )}
            {(svc.state === "error" || svc.state === "starting") && svcLog.length > 0 && (
              <pre className="asr-log" aria-label="ASR 服务日志尾部">
                {svcLog.join("\n")}
              </pre>
            )}
            <div className="asr-model-row">
              <div className="option-text">
                <span className="option-label">识别模型</span>
                <span className="option-desc">
                  large-v3 最准确，large-v3-turbo 更快。切换后立即保存到设置；若客户端管理的 ASR 服务正在运行，会自动用新模型重启（短暂显示“启动中”）；外部运行的服务需手动以{" "}
                  <span className="code-inline">--model &lt;model&gt;</span> 重启后生效。
                </span>
                {externalSvc && (
                  <span className="asr-external-hint">
                    <Icon name="info" size={13} />
                    <span>
                      检测到外部运行的本机 ASR 服务：模型切换只保存设置，请用{" "}
                      <span className="mono">--model {state.asrModel}</span> 手动重启该服务后生效。
                    </span>
                  </span>
                )}
              </div>
              <div className="select-wrap asr-model-select">
                <select
                  className="select"
                  aria-label="ASR 识别模型"
                  value={state.asrModel}
                  disabled={busy === "asrModel" || svc.state === "starting"}
                  onChange={(e) => void setAsrModel(e.target.value)}
                  title={svc.state === "starting" ? "服务启动中，稍后可切换模型" : "识别模型（保存到设置）"}
                >
                  {ASR_MODEL_OPTIONS.map((option) => (
                    <option key={option.value} value={option.value}>
                      {option.label}
                    </option>
                  ))}
                </select>
                <Icon name="chevronDown" size={13} className="select-chevron" />
              </div>
            </div>
          </div>

          <hr className="card-divider" />

          <div className="asr-service-section">
            <span className="asr-section-title">ASR 项目文件夹</span>
            <div className="diag-address">
              <label className="field grow" htmlFor="asr-dir">
                <span className="field-label">
                  包含 pyproject.toml、uv.lock 与 server.py 的文件夹（仓库中的 asr/ 目录）
                </span>
                <input
                  id="asr-dir"
                  className="input input-mono"
                  type="text"
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="选择文件夹或粘贴路径…"
                  value={asrDirDraft}
                  disabled={svcRunning}
                  onChange={(e) => setAsrDirDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && asrDirDirty && !svcRunning && !folderBusy) saveFolder();
                  }}
                />
              </label>
              <button
                type="button"
                className="btn"
                onClick={() => void pickFolder()}
                disabled={svcRunning || folderBusy}
                title={svcRunning ? "请先停止本机 ASR 服务再修改文件夹" : "打开文件夹选择器"}
              >
                <Icon name="folder" size={14} />
                {busy === "asrPick" ? "选择中…" : "选择文件夹"}
              </button>
              <button
                type="button"
                className="btn btn-primary"
                onClick={saveFolder}
                disabled={svcRunning || !asrDirDirty || folderBusy}
                title={svcRunning ? "请先停止本机 ASR 服务再修改文件夹" : "校验并保存路径"}
              >
                {busy === "asrSave" ? "保存中…" : "保存路径"}
              </button>
            </div>
            {svc.configured ? (
              <div className="status-line">
                <Icon name="check" size={14} />
                <span>已保存：</span>
                <span className="mono break-any">{svc.asrDir}</span>
              </div>
            ) : (
              <div className="status-line">
                <Icon name="info" size={14} />
                <span>未配置有效的 ASR 项目文件夹；启动服务前必须先选择包含 pyproject.toml、uv.lock、server.py 的目录。</span>
              </div>
            )}
            {!svc.configured && svc.suggestedDir && !svcRunning && (
              <div className="asr-suggest">
                <span>
                  自动发现候选（仅建议，不会自动应用）：
                  <span className="mono break-any">{svc.suggestedDir}</span>
                </span>
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={folderBusy}
                  onClick={() => {
                    setAsrDirDraft(svc.suggestedDir);
                    void saveASRSettings(svc.suggestedDir);
                  }}
                >
                  使用此路径
                </button>
              </div>
            )}
            <div className="asr-endpoints">
              <div className="asr-endpoint">
                <span className="asr-endpoint-key">本地模式端点</span>
                <span className="mono break-any">{svc.localUrl}</span>
                <span className="asr-endpoint-note">客户端直接调用 /v1/transcribe</span>
              </div>
              <div className="asr-endpoint">
                <span className="asr-endpoint-key">板卡模式端点</span>
                <span className="mono break-any">{svc.boardUrl}</span>
                <span className="asr-endpoint-note">
                  板端 --asr-url 填此地址（需放行 TCP {svc.port} 入站；绑定 0.0.0.0:{svc.port}）
                </span>
              </div>
            </div>
          </div>

          <hr className="card-divider" />

          <div className="diag-address">
            <label className="field grow" htmlFor="local-asr-url">
              <span className="field-label">
                服务地址{local ? "" : "（切换到本地模式后使用）"}
              </span>
              <input
                id="local-asr-url"
                className="input input-mono"
                type="url"
                inputMode="url"
                spellCheck={false}
                autoComplete="off"
                placeholder="http://127.0.0.1:8765"
                value={asrUrl}
                onChange={(e) => setAsrUrl(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && asrDirty) void setLocalASRURL(asrUrl.trim());
                }}
              />
            </label>
            <button
              type="button"
              className="btn"
              disabled={!asrDirty || busy === "asrUrl"}
              onClick={() => void setLocalASRURL(asrUrl.trim())}
            >
              {busy === "asrUrl" ? "保存中…" : "保存地址"}
            </button>
            <button
              type="button"
              className="btn"
              disabled={busy === "asrCheck" || asrDirty}
              title={asrDirty ? "先保存新地址再检查" : "立即请求 /health"}
              onClick={() => void checkLocalASR()}
            >
              <Icon name="reset" size={14} />
              {busy === "asrCheck" ? "检查中…" : "立即检查"}
            </button>
          </div>
          <div className="asr-health">
            <span>健康状态</span>
            <span className={`badge badge-${healthTone}`}>
              <span className={`dot dot-${healthTone}`} />
              {!health.checked ? "尚未检查" : health.ok ? "ok" : "失败"}
            </span>
            <span className="asr-health-msg">
              {health.checked ? health.message || (health.ok ? "服务正常" : "不可用") : "点击“立即检查”或播放前会自动检测"}
            </span>
            {health.checked && health.ok && health.latencyMs > 0 && (
              <span className="mono text-2xs">延迟 {health.latencyMs} ms</span>
            )}
          </div>
          <div className="diag-address-hint">
            当前地址：<span className="mono">{state.localAsrUrl}</span>。客户端每 5 秒自动探测一次 /health；
            服务未就绪时不会阻止 EQ、人声、降噪与播放：开启 ASR 的配置会自动保持 ASR 关闭，其它设置照常应用。
          </div>
        </div>
      </section>

      {!local && (
        <>
          <section className="card" aria-labelledby="card-conn">
            <div className="card-head">
              <div className="card-head-main">
                <h2 className="card-title" id="card-conn">
                  板卡连接
                </h2>
                <p className="card-desc">
                  客户端从本机 UDP 端口（绑定 0.0.0.0:9101，实际出口由路由选择）向板卡 9100
                  端口发送音频与配置。格式为 IP:端口，例如 192.168.7.2:9100。
                </p>
              </div>
              <div className="card-head-side">
                <span className={`badge badge-${phaseTone(state.phase)}`}>{formatPhase(state.phase)}</span>
              </div>
            </div>
            <div className="card-body">
              <div className="diag-address">
                <label className="field grow" htmlFor="board-address">
                  <span className="field-label">板卡地址（UDP）</span>
                  <input
                    id="board-address"
                    className="input input-mono"
                    type="text"
                    inputMode="url"
                    spellCheck={false}
                    autoComplete="off"
                    placeholder="192.168.7.2:9100"
                    value={address}
                    disabled={active}
                    onChange={(e) => setAddress(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !active) submitAddress();
                    }}
                  />
                </label>
                <button
                  type="button"
                  className="btn"
                  onClick={submitAddress}
                  disabled={active || busy === "boardAddress" || address.trim() === state.board}
                >
                  {busy === "boardAddress" ? "保存中…" : "设置地址"}
                </button>
              </div>
              <div className="diag-address-hint">
                {active
                  ? "播放进行中：请先停止播放再修改板卡地址。"
                  : `当前生效地址：${state.board}`}
              </div>
              <KvGrid>
                <Kv
                  label="连接状态"
                  value={state.connected ? "已连接" : "未连接"}
                  tone={state.connected ? "ok" : undefined}
                />
                <Kv label="本机出口" value={state.localAddr || "—"} wide />
                <Kv label="目标板卡" value={state.target || state.board} wide />
                <Kv label="会话 ID" value={state.session > 0 ? `#${state.session}` : "—"} />
                <Kv
                  label="RTT"
                  value={state.rttMs > 0 ? state.rttMs : "—"}
                  unit="ms"
                  tone={state.rttMs > 80 ? "warn" : undefined}
                />
                <Kv label="板端时钟" value={state.boardMs > 0 ? formatUptime(state.boardMs) : "—"} />
                <Kv
                  label="硬件加速"
                  value={hw.label}
                  tone={
                    hw.tone === "green" || hw.tone === "accent"
                      ? "ok"
                      : hw.tone === "amber"
                        ? "warn"
                        : undefined
                  }
                  wide
                />
              </KvGrid>
              <div className="diag-address-hint">
                硬件加速总开关与各处理阶段说明在“硬件加速”页面统一设置；这里仅显示只读状态。
                {onNavigate && (
                  <>
                    {" "}
                    <button
                      type="button"
                      className="btn btn-sm"
                      onClick={() => onNavigate("hardware")}
                    >
                      <Icon name="chip" size={13} />
                      前往硬件加速
                    </button>
                  </>
                )}
              </div>
            </div>
          </section>

          <div className="grid-2">
            <section className="card" aria-labelledby="card-leds">
              <div className="card-head">
                <div className="card-head-main">
                  <h2 className="card-title" id="card-leds">
                    4-LED 状态镜像
                  </h2>
                  <p className="card-desc">
                    按板端 LED 规则由 STATUS 标志与当前配置推算，与板载 LED1–LED4 对应。
                  </p>
                </div>
              </div>
              <div className="card-body">
                <LedMirror state={state} />
                <hr className="card-divider" />
                <div className="led-legend">
                  {leds.map((led) => (
                    <div key={led.id} className="led-legend-item">
                      <span
                        className={`led${led.on ? " is-on" : ""}${led.id === "attention" ? " is-attention" : ""}`}
                      >
                        <span className="led-lamp" />
                      </span>
                      <span className="led-legend-text grow">
                        <span className="led-legend-head">
                          <strong>{led.name}</strong>
                          <span
                            className={`badge badge-${led.on ? (led.id === "attention" ? "amber" : "green") : "neutral"}`}
                          >
                            {led.on ? "亮" : "灭"}
                          </span>
                        </span>
                        <span className="led-legend-detail">{led.detail}</span>
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            </section>

            <AckErrorsCard state={state} />
          </div>

          <section className="card" aria-labelledby="card-udp-full">
            <div className="card-head">
              <div className="card-head-main">
                <h2 className="card-title" id="card-udp-full">
                  UDP 链路统计
                </h2>
                <p className="card-desc">
                  PC 侧会话引擎与板端 STATUS 各自统计的收发、丢包、乱序与抖动缓冲数据。
                </p>
              </div>
            </div>
            <div className="card-body">
              <div className="section-label">PC 侧（会话引擎）</div>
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
                <Kv label="迟到" value={formatCount(state.late)} tone={state.late > 0 ? "warn" : undefined} />
                <Kv label="重复" value={formatCount(state.duplicate)} />
                <Kv
                  label="抖动缓冲欠载"
                  value={formatCount(state.underruns)}
                  tone={state.underruns > 0 ? "warn" : undefined}
                />
                <Kv label="发送音频包" value={formatCount(state.txAudioPackets)} />
                <Kv label="接收音频包" value={formatCount(state.rxAudioPackets)} />
                <Kv label="发送数据块" value={formatCount(state.txDataBlocks)} />
                <Kv label="结束零块" value={formatCount(state.txZeroBlocks)} />
                <Kv
                  label="发送错误"
                  value={formatCount(state.sendErrors)}
                  tone={state.sendErrors > 0 ? "bad" : undefined}
                />
                <Kv
                  label="坏包"
                  value={formatCount(state.badPackets)}
                  tone={state.badPackets > 0 ? "bad" : undefined}
                />
                <Kv
                  label="会话不匹配"
                  value={formatCount(state.sessionMismatch)}
                  tone={state.sessionMismatch > 0 ? "bad" : undefined}
                />
                <Kv label="抖动缓冲" value={state.jitterStarted ? `${state.jitterBuffered} 块` : "未启动"} />
                <Kv label="估算端到端延迟" value={state.estimatedLatencyMs.toFixed(0)} unit="ms" />
                <Kv
                  label="已发送块"
                  value={`${formatCount(state.inputBlocksSent)} / ${formatCount(state.inputBlocksTotal)}`}
                />
              </KvGrid>

              <div className="section-label">板端 STATUS（1 Hz 回传）</div>
              {state.haveStatus ? (
                <KvGrid>
                  <Kv label="运行时长" value={formatUptime(state.status.uptimeMs)} />
                  <Kv label="会话" value={state.status.session > 0 ? `#${state.status.session}` : "—"} />
                  <Kv label="收到音频包" value={formatCount(state.status.rxAudioPackets)} />
                  <Kv
                    label="板端丢包"
                    value={formatCount(state.status.rxLost)}
                    tone={state.status.rxLost > 0 ? "warn" : undefined}
                  />
                  <Kv
                    label="板端乱序"
                    value={formatCount(state.status.rxReordered)}
                    tone={state.status.rxReordered > 0 ? "warn" : undefined}
                  />
                  <Kv label="回传音频包" value={formatCount(state.status.txAudioPackets)} />
                  <Kv
                    label="回传丢弃"
                    value={formatCount(state.status.txDropped)}
                    tone={state.status.txDropped > 0 ? "warn" : undefined}
                  />
                  <Kv label="处理耗时均值" value={formatCount(state.status.processingUsAvg)} unit="µs" />
                  <Kv label="处理耗时峰值" value={formatCount(state.status.processingUsMax)} unit="µs" />
                  <Kv
                    label="削波样点"
                    value={formatCount(state.status.clippedSamples)}
                    tone={state.status.clippedSamples > 0 ? "warn" : undefined}
                  />
                  <Kv
                    label="板端配置序号"
                    value={state.status.configSeq > 0 ? `#${state.status.configSeq}` : "—"}
                  />
                  <Kv
                    label="模型 / 版本"
                    value={`0x${state.status.modelVersion.toString(16).toUpperCase().padStart(8, "0")}`}
                  />
                </KvGrid>
              ) : (
                <div className="empty-note">
                  尚未收到 STATUS 包。开始播放后会每秒回传一次板端状态。
                </div>
              )}
            </div>
          </section>

          <section className="card" aria-labelledby="card-flags">
            <div className="card-head">
              <div className="card-head-main">
                <h2 className="card-title" id="card-flags">
                  板端状态标志
                </h2>
                <p className="card-desc">STATUS.Flags 解码结果（位定义见 internal/protocol/telemetry.go）。</p>
              </div>
              <div className="card-head-side">
                <span className="badge badge-neutral mono">
                  0x
                  {state.haveStatus
                    ? state.status.flags.toString(16).toUpperCase().padStart(8, "0")
                    : "00000000"}
                </span>
              </div>
            </div>
            <div className="card-body">
              {state.haveStatus ? (
                <div className="flag-list">
                  {FLAG_ITEMS.map((item) => {
                    const on = flags[item.key];
                    return (
                      <span key={item.key} className={`badge badge-${on ? "green" : "neutral"}`}>
                        <span className={`dot dot-${on ? "green" : "neutral"}`} />
                        {item.label}
                      </span>
                    );
                  })}
                </div>
              ) : (
                <div className="empty-note">
                  尚无板端标志位；收到 STATUS 后显示各功能开关的实时状态。
                </div>
              )}
            </div>
          </section>
        </>
      )}

      {local && (
        <>
          <div className="grid-2">
            <section className="card" aria-labelledby="card-local-output">
              <div className="card-head">
                <div className="card-head-main">
                  <h2 className="card-title" id="card-local-output">
                    本地输出与处理
                  </h2>
                  <p className="card-desc">
                    本地模式直接使用 winmm 输出处理后的 48 kHz 立体声块，不连接开发板、不创建 UDP 会话，也不驱动板载 LED。
                  </p>
                </div>
                <div className="card-head-side">
                  <span className={`badge badge-${phaseTone(state.phase)}`}>{formatPhase(state.phase)}</span>
                </div>
              </div>
              <div className="card-body">
                <KvGrid>
                  <Kv
                    label="winmm 输出"
                    value={state.playerActive ? (state.playerStats.paused ? "已暂停" : "已打开") : "未打开"}
                  />
                  <Kv label="输出队列" value={`${state.playerStats.queued} / 8`} unit="块" />
                  <Kv label="已写块" value={formatCount(state.playerStats.written)} />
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
                  <Kv label="估算处理延迟" value={state.estimatedLatencyMs.toFixed(0)} unit="ms" />
                </KvGrid>
                <KvGrid>
                  <Kv label="会话" value={state.session > 0 ? `#${state.session}` : "—"} />
                  <Kv label="处理块数" value={formatCount(state.txAudioPackets)} />
                  <Kv
                    label="已发送块"
                    value={`${formatCount(state.inputBlocksSent)} / ${formatCount(state.inputBlocksTotal)}`}
                  />
                  <Kv label="处理耗时均值" value={formatCount(state.status.processingUsAvg)} unit="µs" />
                  <Kv label="处理耗时峰值" value={formatCount(state.status.processingUsMax)} unit="µs" />
                  <Kv
                    label="削波样点"
                    value={formatCount(state.status.clippedSamples)}
                    tone={state.status.clippedSamples > 0 ? "warn" : undefined}
                  />
                  <Kv label="频谱采样序号" value={state.haveSpectrum ? formatCount(state.spectrumSampleIndex) : "—"} />
                  <Kv
                    label="噪声谱"
                    value={!flags.noiseReady ? "未学习" : flags.noiseLearning ? "学习中" : "已就绪"}
                    tone={flags.noiseReady ? "ok" : flags.noiseLearning ? "warn" : undefined}
                  />
                  <Kv
                    label="ASR 服务"
                    value={!health.checked ? "未检查" : health.ok ? "就绪" : "不可用"}
                    tone={healthTone === "green" ? "ok" : healthTone === "red" ? "bad" : undefined}
                  />
                </KvGrid>
                <div className="flag-list">
                  <span className={`badge badge-${flags.streamActive ? "green" : "neutral"}`}>
                    <span className={`dot dot-${flags.streamActive ? "green" : "neutral"}`} />
                    流活动
                  </span>
                  <span className={`badge badge-${flags.vocalActive ? "green" : "neutral"}`}>
                    <span className={`dot dot-${flags.vocalActive ? "green" : "neutral"}`} />
                    人声生效
                  </span>
                  <span className={`badge badge-${flags.denoiseActive ? "green" : "neutral"}`}>
                    <span className={`dot dot-${flags.denoiseActive ? "green" : "neutral"}`} />
                    降噪生效
                  </span>
                  <span className={`badge badge-${flags.asrActive ? "green" : "neutral"}`}>
                    <span className={`dot dot-${flags.asrActive ? "green" : "neutral"}`} />
                    ASR 活动
                  </span>
                </div>
              </div>
            </section>

            <AckErrorsCard state={state} />
          </div>

          <Alert tone="info" icon="info">
            本地模式不包含板卡连接、UDP 链路统计、板端 STATUS 与 4-LED 镜像；这些仅在板卡模式下显示。需要板端处理时可在上方切回“板卡模式（UDP）”。
          </Alert>
        </>
      )}

      <section className="card" aria-labelledby="card-settings">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-settings">
              设置与持久化
            </h2>
            <p className="card-desc">
              {backend.preview
                ? "浏览器预览：运行模式、板卡地址、ASR 地址与语言、DSP 配置保存在浏览器 localStorage（audio-link:previewSettings）；主题、侧边栏宽度与上次页面同样保存在本地。刷新页面后会自动恢复。"
                : "运行模式、板卡地址、ASR 地址与语言、DSP 配置以及上次选择的音频文件保存在用户配置目录的 audio-link/settings.json（改动后自动原子写入）；主题、侧边栏宽度与上次页面保存在界面本地存储。播放进度、统计、LED 状态、噪声谱与字幕历史等运行态不会保存，也不会自动开始播放。"}
            </p>
          </div>
          <div className="card-head-side">
            <button
              type="button"
              className="btn btn-danger"
              disabled={active || busy === "resetSettings"}
              title={active ? "请先停止播放再恢复默认设置" : "恢复运行模式、地址、语言与 DSP 配置为默认值"}
              onClick={() => void resetSettings()}
            >
              <Icon name="reset" size={14} />
              {busy === "resetSettings" ? "恢复中…" : "恢复默认设置"}
            </button>
          </div>
        </div>
        <div className="card-body">
          <div className="status-line">
            <span>硬件加速</span>
            <span className={`badge badge-${hw.tone}`}>
              <span className={`dot dot-${hw.tone}`} />
              {hw.label}
            </span>
            {onNavigate && (
              <button type="button" className="btn btn-sm" onClick={() => onNavigate("hardware")}>
                <Icon name="chip" size={13} />
                前往硬件加速
              </button>
            )}
            <span className="text-xs text-muted">
              总开关与只读硬件/算法信息在“硬件加速”页统一管理；本页仅显示只读状态。
            </span>
          </div>
        </div>
      </section>
    </>
  );
}
