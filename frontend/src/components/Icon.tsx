import type { ReactNode } from "react";

export type IconName =
  | "play"
  | "pause"
  | "stop"
  | "audio"
  | "sliders"
  | "mic"
  | "spectrum"
  | "captions"
  | "plug"
  | "sun"
  | "moon"
  | "monitor"
  | "chevronDown"
  | "plus"
  | "trash"
  | "arrowUp"
  | "arrowDown"
  | "check"
  | "close"
  | "alert"
  | "info"
  | "reset"
  | "headphones"
  | "clock"
  | "folder"
  | "chip";

const PATHS: Record<IconName, ReactNode> = {
  play: <path d="M7.5 4.8v14.4L19.5 12 7.5 4.8Z" fill="currentColor" stroke="none" />,
  pause: (
    <>
      <rect x="6" y="5" width="4.2" height="14" rx="1.2" fill="currentColor" stroke="none" />
      <rect x="13.8" y="5" width="4.2" height="14" rx="1.2" fill="currentColor" stroke="none" />
    </>
  ),
  stop: <rect x="6" y="6" width="12" height="12" rx="2" fill="currentColor" stroke="none" />,
  audio: (
    <>
      <path d="M9 17.5V5.5l10-2v12" />
      <circle cx="6.2" cy="17.6" r="2.8" />
      <circle cx="16.2" cy="15.6" r="2.8" />
    </>
  ),
  sliders: (
    <>
      <path d="M4 7.5h9M18.5 7.5H20M4 16.5h1.5M11 16.5h9" />
      <circle cx="15.8" cy="7.5" r="2.4" />
      <circle cx="8.2" cy="16.5" r="2.4" />
    </>
  ),
  mic: (
    <>
      <rect x="9" y="3" width="6" height="11" rx="3" />
      <path d="M5.5 11a6.5 6.5 0 0 0 13 0M12 17.5V21M8.5 21h7" />
    </>
  ),
  spectrum: <path d="M3 12h2.5l2.2-6.5 3.6 13.5 3-11 1.9 4H21" />,
  captions: (
    <>
      <rect x="3" y="5" width="18" height="14" rx="2.5" />
      <path d="M7 11h4M14 11h3M7 14.5h6M15.5 14.5h1.5" />
    </>
  ),
  plug: (
    <>
      <path d="M9 3v5M15 3v5" />
      <path d="M6.5 8h11v3.2a5.5 5.5 0 0 1-11 0V8Z" />
      <path d="M12 16.7V21" />
    </>
  ),
  sun: (
    <>
      <circle cx="12" cy="12" r="3.8" />
      <path d="M12 2.5v2M12 19.5v2M4.6 4.6 6 6M18 18l1.4 1.4M2.5 12h2M19.5 12h2M4.6 19.4 6 18M18 6l1.4-1.4" />
    </>
  ),
  moon: <path d="M20 14.2A8.2 8.2 0 0 1 9.8 4a8.2 8.2 0 1 0 10.2 10.2Z" />,
  monitor: (
    <>
      <rect x="3" y="4" width="18" height="12" rx="2" />
      <path d="M8.5 20h7M12 16v4" />
    </>
  ),
  chevronDown: <path d="m6 9.5 6 6 6-6" />,
  plus: <path d="M12 5v14M5 12h14" />,
  trash: <path d="M4.5 7h15M9.5 7V4.2h5V7M6.5 7l.9 12.8h9.2L17.5 7M10.2 10.8v5.8M13.8 10.8v5.8" />,
  arrowUp: <path d="M12 19V5M6.5 10.5 12 5l5.5 5.5" />,
  arrowDown: <path d="M12 5v14M6.5 13.5 12 19l5.5-5.5" />,
  check: <path d="m5 12.6 4.4 4.4L19 7.4" />,
  close: <path d="M6 6l12 12M18 6 6 18" />,
  alert: (
    <>
      <path d="M12 4 21 19.5H3L12 4Z" />
      <path d="M12 10v4.5M12 16.8v.4" />
    </>
  ),
  info: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 11v5.2M12 7.8v.4" />
    </>
  ),
  reset: <path d="M4.5 12a7.5 7.5 0 1 0 2.2-5.3L4 9.4M4 4.5v4.9h4.9" />,
  headphones: (
    <>
      <path d="M4 13.5v-1a8 8 0 0 1 16 0v1" />
      <path d="M4 13.5h2.6v5.5H5.5A1.5 1.5 0 0 1 4 17.5v-4ZM20 13.5h-2.6v5.5h1.1a1.5 1.5 0 0 0 1.5-1.5v-4Z" />
    </>
  ),
  clock: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5.2l3.4 2" />
    </>
  ),
  folder: (
    <>
      <path d="M3.5 7a2 2 0 0 1 2-2h3.6l2 2.2h6.4a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2h-14a2 2 0 0 1-2-2V7Z" />
    </>
  ),
  chip: (
    <>
      <rect x="6.5" y="6.5" width="11" height="11" rx="2" />
      <rect x="9.5" y="9.5" width="5" height="5" rx="1" />
      <path d="M9 3.5v3M12 3.5v3M15 3.5v3M9 17.5v3M12 17.5v3M15 17.5v3M3.5 9h3M3.5 12h3M3.5 15h3M17.5 9h3M17.5 12h3M17.5 15h3" />
    </>
  ),
};

export function Icon({ name, size = 16, className }: { name: IconName; size?: number; className?: string }) {
  return (
    <svg
      className={className}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      {PATHS[name]}
    </svg>
  );
}
