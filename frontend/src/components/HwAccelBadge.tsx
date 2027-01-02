import { hwAccelStatus } from "../lib/mode";
import type { UIState } from "../lib/types";

// Lightweight per-feature hardware-acceleration status badge. Display only:
// the global on/off switch lives on the 硬件加速 page (系统 section) so
// feature pages never grow their own toggle or block playback/config on HW
// state.
export function HwAccelBadge({
  state,
  requested,
  prefix = "",
  algo = "",
}: {
  state: UIState;
  requested: boolean;
  prefix?: string;
  algo?: string;
}) {
  const hw = hwAccelStatus(state, requested);
  return (
    <span
      className={`badge badge-${hw.tone}`}
      title={
        state.mode === "local"
          ? "本地模式没有板端 Zynq PL：总开关在“硬件加速”页面"
          : `状态来自板端回报的硬件就绪/硬件加速标志与当前配置${algo ? `（加速模块：${algo}）` : ""}；总开关在“硬件加速”页面`
      }
    >
      <span className={`dot dot-${hw.tone}`} />
      {prefix ? `${prefix}：${hw.label}` : hw.label}
      {algo ? ` · ${algo}` : ""}
    </span>
  );
}
