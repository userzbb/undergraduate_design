import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";

import { PREF_KEYS, readPref, writePref } from "../lib/prefs";

export const SIDEBAR_DEFAULT = 240;
export const SIDEBAR_MIN = 200;
export const SIDEBAR_MAX = 380;
const VIEWPORT_SHARE = 0.36;

// Mirrors Magpie's sideFit: the chosen width is honoured while it fits the
// window, and never exceeds 36% of the window width.
export function fitSidebarWidth(want: number, viewportWidth: number): number {
  const upper = Math.max(SIDEBAR_MIN, Math.min(SIDEBAR_MAX, Math.round(viewportWidth * VIEWPORT_SHARE)));
  return Math.round(Math.max(SIDEBAR_MIN, Math.min(want, upper)));
}

function readStoredWidth(): number {
  const raw = Number(readPref(PREF_KEYS.sidebarWidth));
  if (Number.isFinite(raw) && raw >= SIDEBAR_MIN && raw <= SIDEBAR_MAX) return Math.round(raw);
  return SIDEBAR_DEFAULT;
}

function persistWidth(width: number): void {
  writePref(PREF_KEYS.sidebarWidth, String(width));
}

export interface SidebarWidthController {
  width: number;
  min: number;
  max: number;
  dragging: boolean;
  reset: () => void;
  handleProps: {
    role: "separator";
    tabIndex: 0;
    "aria-orientation": "vertical";
    "aria-label": string;
    "aria-valuenow": number;
    "aria-valuemin": number;
    "aria-valuemax": number;
    title: string;
    onPointerDown: (e: ReactPointerEvent<HTMLDivElement>) => void;
    onPointerMove: (e: ReactPointerEvent<HTMLDivElement>) => void;
    onPointerUp: (e: ReactPointerEvent<HTMLDivElement>) => void;
    onPointerCancel: (e: ReactPointerEvent<HTMLDivElement>) => void;
    onDoubleClick: () => void;
    onKeyDown: (e: ReactKeyboardEvent<HTMLDivElement>) => void;
  };
}

export function useSidebarWidth(): SidebarWidthController {
  const [desired, setDesired] = useState<number>(() => readStoredWidth());
  const [viewport, setViewport] = useState<number>(() => window.innerWidth);
  const [dragging, setDragging] = useState(false);
  const desiredRef = useRef(desired);
  desiredRef.current = desired;
  const viewportRef = useRef(viewport);
  viewportRef.current = viewport;
  const dragRef = useRef<{ pointerId: number; startX: number; startWidth: number; latest: number } | null>(
    null,
  );

  useEffect(() => {
    const onResize = () => setViewport(window.innerWidth);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  useEffect(() => {
    if (!dragging) return;
    document.body.classList.add("side-drag");
    return () => document.body.classList.remove("side-drag");
  }, [dragging]);

  const max = Math.max(SIDEBAR_MIN, Math.min(SIDEBAR_MAX, Math.round(viewport * VIEWPORT_SHARE)));
  const width = fitSidebarWidth(desired, viewport);

  const commit = useCallback((want: number, save: boolean) => {
    const next = Math.round(Math.max(SIDEBAR_MIN, Math.min(SIDEBAR_MAX, want)));
    setDesired(next);
    if (save) persistWidth(next);
  }, []);

  const reset = useCallback(() => {
    setDesired(SIDEBAR_DEFAULT);
    persistWidth(SIDEBAR_DEFAULT);
  }, []);

  const onPointerDown = useCallback((e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    const startWidth = fitSidebarWidth(desiredRef.current, viewportRef.current);
    dragRef.current = { pointerId: e.pointerId, startX: e.clientX, startWidth, latest: desiredRef.current };
    setDragging(true);
  }, []);

  const onPointerMove = useCallback((e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== e.pointerId) return;
    const want = drag.startWidth + (e.clientX - drag.startX);
    const next = Math.round(Math.max(SIDEBAR_MIN, Math.min(SIDEBAR_MAX, want)));
    drag.latest = next;
    setDesired(next);
  }, []);

  const finishDrag = useCallback((e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag) return;
    dragRef.current = null;
    setDragging(false);
    try {
      if (e.currentTarget.hasPointerCapture(drag.pointerId)) {
        e.currentTarget.releasePointerCapture(drag.pointerId);
      }
    } catch {
      // pointer capture already released
    }
    persistWidth(drag.latest);
  }, []);

  const onKeyDown = useCallback(
    (e: ReactKeyboardEvent<HTMLDivElement>) => {
      const step = e.shiftKey ? 32 : 8;
      const current = fitSidebarWidth(desiredRef.current, viewportRef.current);
      if (e.key === "ArrowLeft") {
        e.preventDefault();
        commit(current - step, true);
      } else if (e.key === "ArrowRight") {
        e.preventDefault();
        commit(current + step, true);
      } else if (e.key === "Home") {
        e.preventDefault();
        commit(SIDEBAR_MIN, true);
      } else if (e.key === "End") {
        e.preventDefault();
        commit(SIDEBAR_MAX, true);
      }
    },
    [commit],
  );

  return {
    width,
    min: SIDEBAR_MIN,
    max,
    dragging,
    reset,
    handleProps: {
      role: "separator",
      tabIndex: 0,
      "aria-orientation": "vertical",
      "aria-label": "调整侧边栏宽度",
      "aria-valuenow": width,
      "aria-valuemin": SIDEBAR_MIN,
      "aria-valuemax": max,
      title: "拖动调整侧边栏宽度，双击恢复默认",
      onPointerDown,
      onPointerMove,
      onPointerUp: finishDrag,
      onPointerCancel: finishDrag,
      onDoubleClick: reset,
      onKeyDown,
    },
  };
}
