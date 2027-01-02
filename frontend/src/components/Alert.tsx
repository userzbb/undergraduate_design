import type { ReactNode } from "react";
import { Icon, type IconName } from "./Icon";

export function Alert({
  tone = "neutral",
  icon,
  title,
  children,
  onDismiss,
  role,
}: {
  tone?: "neutral" | "error" | "warn" | "info";
  icon?: IconName;
  title?: string;
  children: ReactNode;
  onDismiss?: () => void;
  role?: "alert" | "status";
}) {
  const fallbackIcon: IconName = tone === "error" || tone === "warn" ? "alert" : "info";
  return (
    <div
      className={`alert alert-${tone}`}
      role={role ?? (tone === "error" || tone === "warn" ? "alert" : "status")}
    >
      {icon !== undefined || tone !== "neutral" ? (
        <Icon name={icon ?? fallbackIcon} size={15} className="alert-icon" />
      ) : null}
      <div className="alert-body">
        {title && <span className="alert-title">{title} </span>}
        {children}
      </div>
      {onDismiss && (
        <button type="button" className="alert-close" aria-label="关闭提示" onClick={onDismiss}>
          <Icon name="close" size={13} />
        </button>
      )}
    </div>
  );
}
