import { Icon } from "../components/Icon";
import { Kv, KvGrid } from "../components/Kv";
import { Switch } from "../components/Switch";
import { hwAccelStatus } from "../lib/mode";
import type { UIState } from "../lib/types";
import { useAudio } from "../state/AudioContext";
import type { PageId } from "../state/pages";

const PL_MODULES: ReadonlyArray<{ name: string; desc: string }> = [
  {
    name: "STFT / ISTFT 引擎",
    desc: "512 点 Hann 窗、hop 128、重叠相加；固定算法延迟 512 样本（约 10.7 ms）。",
  },
  {
    name: "人声提取频点掩蔽",
    desc: "立体声中/侧声道功率比掩蔽，低频平滑衰减并保护人声频段后输出单声道人声。",
  },
  {
    name: "降噪（噪声谱学习 + 谱减）",
    desc: "学习 1 秒（375 帧）平稳噪声功率谱，再按设定强度做谱减与跨帧平滑。",
  },
  {
    name: "6 段 biquad 滤波器",
    desc: "48 kHz 双二阶滤波链，支持 LP / HP / BP / PEQ / LowShelf / HighShelf。",
  },
  {
    name: "1024 点频谱 FFT",
    desc: "512 bin、0–24 kHz、每 20 Hz 更新一次，经 AXI4-Lite 寄存器/流回传或在板端汇总。",
  },
];

const ALGORITHMS: ReadonlyArray<{ name: string; desc: string }> = [
  {
    name: "短时傅里叶变换 STFT / ISTFT",
    desc: "512 点 Hann 窗、hop 128、重叠相加，全部音频处理阶段共用的时频变换。",
  },
  {
    name: "人声提取（中置声道掩蔽）",
    desc: "中/侧声道 M=(L+R)/2、S=(L-R)/2；功率比掩蔽 mask=(|M|²-|S|²)/(|M|²+|S|²)，70–180 Hz 低频平滑衰减（抑制贝斯/底鼓），150–4000 Hz 人声频段掩蔽下限 0.70，时间平滑 0.6×prev + 0.4×new，输出单声道人声复制左右。",
  },
  {
    name: "降噪（平稳噪声谱减）",
    desc: "学习 1 秒（375 帧）平稳噪声功率谱，再按可调强度做谱减。",
  },
  {
    name: "均衡 / 滤波",
    desc: "最多 6 段 RBJ biquad（LP / HP / BP / PEQ / LowShelf / HighShelf）。",
  },
  {
    name: "实时频谱",
    desc: "1024 点 FFT、0–24 kHz、512 bin，每秒 20 次更新推送。",
  },
];

// Read-only effective engine label for the per-stage list.
function stageEngine(
  state: UIState,
  requested: boolean,
): { label: string; tone: "green" | "accent" | "amber" | "neutral" } {
  if (state.mode === "local") return { label: "本机 CPU", tone: "neutral" };
  if (!requested) return { label: "CPU", tone: "neutral" };
  if (state.haveStatus && state.statusFlags.hwActive) return { label: "PL 硬件", tone: "green" };
  if (state.haveStatus && !state.statusFlags.hwReady) return { label: "CPU 回退", tone: "amber" };
  return { label: "等待板端 PL", tone: "accent" };
}

export function HardwarePage({ onNavigate }: { onNavigate?: (page: PageId) => void }) {
  const { state, draft, updateDraft } = useAudio();
  if (!state || !draft) return null;

  const local = state.mode === "local";
  const hw = hwAccelStatus(state, draft.hwAccel);
  const flags = state.statusFlags;
  const engine = stageEngine(state, draft.hwAccel);
  const requestedButIdle = !local && draft.hwAccel && state.haveStatus && !flags.hwActive;

  return (
    <>
      <p className="page-lead">
        板端 Zynq-7020 PL（FPGA 可编程逻辑）硬件加速的总控制界面：开启后板端的人声提取、降噪、均衡与滤波、实时频谱及流式时频变换均在 Zynq PL 的 DSP 引擎中完成；关闭或硬件不可用时自动回退到板端 Zynq PS（ARM CPU）运行原 Go CPU DSP。歌词字幕的语音识别（Whisper）仍在电脑端完成，不使用板端加速；本地模式没有板端 Zynq PL，开关不可用。
      </p>

      <section className="card" aria-labelledby="card-hw-main">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-hw-main">
              板端硬件加速
            </h2>
            <p className="card-desc">
              唯一总开关：修改先进入草稿，点击底部“应用配置”后发送到板端；其他功能页面只显示硬件加速状态标签。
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
              <span className="option-label">启用板端硬件加速</span>
              <span className="option-desc">
                {local
                  ? "本地模式不适用：不连接开发板、没有板端 Zynq PL，始终由本机 ARM CPU 处理，该设置不会发送到板端。"
                  : "开启后板端的人声提取、降噪、均衡与滤波、实时频谱等处理由 Zynq-7020 PL（FPGA 可编程逻辑）完成；关闭、硬件不可用或运行异常（溢出、超时、地址映射错误）时自动整体回退到板端 Zynq PS（ARM CPU）处理。旧版板端程序会忽略该设置，客户端按 CPU 回退显示。"}
              </span>
            </div>
            <Switch
              checked={draft.hwAccel}
              disabled={local}
              label="启用板端硬件加速"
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

          <hr className="card-divider" />

          <KvGrid>
            <Kv
              label="硬件就绪（FlagHWReady）"
              value={!local && state.haveStatus ? (flags.hwReady ? "就绪" : "未就绪") : "—"}
              tone={!local && state.haveStatus ? (flags.hwReady ? "ok" : "warn") : undefined}
            />
            <Kv
              label="硬件加速中（FlagHWActive）"
              value={!local && state.haveStatus ? (flags.hwActive ? "是" : "否") : "—"}
              tone={!local && state.haveStatus ? (flags.hwActive ? "ok" : undefined) : undefined}
            />
            <Kv
              label="当前生效配置"
              value={local ? "本机 CPU" : state.config.hwAccel ? "请求 PL 加速" : "CPU"}
            />
            <Kv label="当前草稿配置" value={draft.hwAccel ? "开启" : "关闭"} />
          </KvGrid>

          {requestedButIdle && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>
                已启用板端硬件加速，但 PL 当前未在加速（已启用，等待板端 PL 或 CPU 回退）：板端继续由板端处理器执行 Go CPU DSP，不影响播放与配置。
              </span>
            </div>
          )}
          {local && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>本地模式不适用（无板端 PL）：可切换到“板卡模式”后再使用板端硬件加速；保存的开关偏好在本地模式下不会发送。</span>
            </div>
          )}
          {!local && state.haveStatus && !flags.hwReady && !draft.hwAccel && (
            <div className="notice-line">
              <Icon name="info" size={14} />
              <span>板端未报告 PL 硬件就绪；旧版板端程序不会上报硬件状态标志，客户端按 CPU 回退（板端处理器处理）显示。</span>
            </div>
          )}
        </div>
      </section>

      <section className="card" aria-labelledby="card-hw-info">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-hw-info">
              加速硬件与数据通路
            </h2>
            <p className="card-desc">
              加速硬件 = 板端 Zynq-7020 PL（FPGA 可编程逻辑）DSP 引擎，由 Vitis HLS 生成 IP 实现并经 Vivado BD 集成；PS（ARM CPU）只负责网络、控制、音频搬运与回退。
            </p>
          </div>
        </div>
        <div className="card-body">
          <KvGrid>
            <Kv label="器件 / 加速硬件" value="Zynq-7020（xc7z020clg400-2）PL（FPGA 可编程逻辑）" wide />
            <Kv label="PL 引擎" value="audio_dsp_top DSP 引擎" />
            <Kv label="实现方式" value="Vitis HLS 生成 IP（Vivado BD 集成）" />
            <Kv label="数据面" value="AXI4-Stream + AXI DMA（MM2S / S2MM）" />
            <Kv label="DMA 基址" value="0x40020000" />
            <Kv label="控制 / 状态" value="AXI4-Lite，audio_dsp 基址 0x40010000" />
            <Kv label="PS 数据通路" value="PS7 S_AXI_HP0 连 DDR" />
            <Kv label="时钟" value="FCLK0 100 MHz" />
            <Kv label="原有 LED 控制" value="audio_ctrl，基址 0x40000000（不变）" />
          </KvGrid>
        </div>
      </section>

      <section className="card" aria-labelledby="card-hw-modules">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-hw-modules">
              PL 端实现模块
            </h2>
            <p className="card-desc">
              以下模块全部由 Vitis HLS 生成 IP 实现，运行在 Zynq PL 的可编程逻辑中，统一受本页总开关控制；各功能页面只做只读状态展示。
            </p>
          </div>
          <div className="card-head-side">
            <span className={`badge badge-${engine.tone}`}>
              <span className={`dot dot-${engine.tone}`} />
              当前：{engine.label}
            </span>
          </div>
        </div>
        <div className="card-body">
          {PL_MODULES.map((mod, index) => (
            <div key={mod.name}>
              {index > 0 && <hr className="card-divider" />}
              <div className="option-row">
                <div className="option-text">
                  <span className="option-label">{mod.name}</span>
                  <span className="option-desc">{mod.desc}</span>
                </div>
                <span className={`badge badge-${engine.tone}`}>{engine.label}</span>
              </div>
            </div>
          ))}
        </div>
      </section>

      <section className="card" aria-labelledby="card-hw-algo">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-hw-algo">
              算法说明
            </h2>
            <p className="card-desc">
              PL 端由 Vitis HLS 生成 IP 做定点硬件实现，与板端 CPU Go DSP 保持同一套算法语义。
            </p>
          </div>
        </div>
        <div className="card-body">
          {ALGORITHMS.map((algo, index) => (
            <div key={algo.name}>
              {index > 0 && <hr className="card-divider" />}
              <div className="option-text">
                <span className="option-label">{algo.name}</span>
                <span className="option-desc">{algo.desc}</span>
              </div>
            </div>
          ))}
        </div>
      </section>

      <section className="card" aria-labelledby="card-hw-notes">
        <div className="card-head">
          <div className="card-head-main">
            <h2 className="card-title" id="card-hw-notes">
              不加速部分与回退
            </h2>
            <p className="card-desc">
              硬件加速只覆盖板端音频 DSP 处理；语音识别与网络控制不在 PL 中实现。
            </p>
          </div>
          <div className="card-head-side">
            {onNavigate && (
              <button type="button" className="btn btn-sm" onClick={() => onNavigate("diagnostics")}>
                <Icon name="plug" size={14} />
                查看连接与诊断
              </button>
            )}
          </div>
        </div>
        <div className="card-body">
          <div className="notice-line">
            <Icon name="info" size={14} />
            <span>
              不加速部分：ASR / Whisper 语音识别仍在电脑端本机服务完成；板端 PS（ARM Cortex-A9）只做 HTTP 客户端、协议、网络与控制。
            </span>
          </div>
          <div className="notice-line">
            <Icon name="info" size={14} />
            <span>
              回退语义：关闭总开关或 PL 硬件不可用（不存在、ID/版本不匹配、AXI DMA 数据搬运失败、溢出超时等）时，整体回退到板端 PS（ARM Cortex-A9）运行原 Go CPU DSP 实现；STATUS 标志位反映实际是否就绪与是否正在加速，客户端显示 `PL 硬件加速中` / `已启用，等待板端 PL` / `CPU 回退（板端处理器处理）` 等状态。
            </span>
          </div>
          <div className="notice-line">
            <Icon name="info" size={14} />
            <span>
              本地模式不适用（无板端 PL）：不连接开发板、不驱动板载指示灯，所有处理由本机 CPU 完成；开启或关闭硬件加速不改变语音识别路径或字幕行为。
            </span>
          </div>
        </div>
      </section>
    </>
  );
}
