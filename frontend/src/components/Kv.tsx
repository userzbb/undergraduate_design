import type { ReactNode } from "react";

export function KvGrid({ children }: { children: ReactNode }) {
  return <div className="kv-grid">{children}</div>;
}

export function Kv({
  label,
  value,
  unit,
  tone,
  title,
  wide,
}: {
  label: string;
  value: ReactNode;
  unit?: string;
  tone?: "ok" | "warn" | "bad";
  title?: string;
  wide?: boolean;
}) {
  return (
    <div className={`kv${wide ? " is-wide" : ""}`} title={title}>
      <span className="kv-label">{label}</span>
      <span className={`kv-value${tone ? ` is-${tone}` : ""}`}>
        {value}
        {unit && <span className="kv-unit">{unit}</span>}
      </span>
    </div>
  );
}
