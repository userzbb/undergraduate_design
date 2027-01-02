import { deriveLeds } from "../lib/leds";
import type { UIState } from "../lib/types";

export function LedMirror({ state, compact }: { state: UIState; compact?: boolean }) {
  const leds = deriveLeds(state);
  const summary = leds.map((l) => `${l.name}${l.on ? "亮" : "灭"}`).join("，");
  return (
    <div
      className={`leds${compact ? " leds-compact" : ""}`}
      role="img"
      aria-label={`4-LED 状态镜像：${summary}`}
    >
      {leds.map((led) => (
        <div
          key={led.id}
          className={`led${led.on ? " is-on" : ""}${led.id === "attention" ? " is-attention" : ""}`}
          title={`${led.name}：${led.on ? "亮" : "灭"} — ${led.detail}`}
        >
          <span className="led-lamp" />
          <span className="led-name">{led.short}</span>
        </div>
      ))}
    </div>
  );
}
