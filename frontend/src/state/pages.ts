import type { IconName } from "../components/Icon";
import { PREF_KEYS, readPref, writePref } from "../lib/prefs";

export type PageId = "playback" | "equalizer" | "voice" | "spectrum" | "lyrics" | "diagnostics" | "hardware";

export interface PageMeta {
  id: PageId;
  label: string;
  title: string;
  icon: IconName;
  group: "工作台" | "系统";
}

export const PAGES: ReadonlyArray<PageMeta> = [
  { id: "playback", label: "播放", title: "播放", icon: "play", group: "工作台" },
  { id: "equalizer", label: "均衡与滤波", title: "均衡与滤波", icon: "sliders", group: "工作台" },
  { id: "voice", label: "人声与降噪", title: "人声与降噪", icon: "mic", group: "工作台" },
  { id: "spectrum", label: "实时频谱", title: "实时频谱", icon: "spectrum", group: "工作台" },
  { id: "lyrics", label: "歌词字幕", title: "歌词字幕", icon: "captions", group: "工作台" },
  { id: "hardware", label: "硬件加速", title: "硬件加速", icon: "chip", group: "系统" },
  { id: "diagnostics", label: "连接与诊断", title: "连接与诊断", icon: "plug", group: "系统" },
];

export function readLastPage(): PageId {
  const raw = readPref(PREF_KEYS.lastPage);
  const match = PAGES.find((p) => p.id === raw);
  return match ? match.id : "playback";
}

export function saveLastPage(page: PageId): void {
  writePref(PREF_KEYS.lastPage, page);
}
