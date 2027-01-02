import { useEffect, useRef, useState, type CSSProperties } from "react";
import { Alert } from "./components/Alert";
import { ConfigBar } from "./components/ConfigBar";
import { Icon } from "./components/Icon";
import { LedMirror } from "./components/LedMirror";
import { Segmented, type SegmentedOption } from "./components/Segmented";
import { connectionSummary, isStreamActive, localAsrTone } from "./lib/mode";
import { applyTheme, readTheme, type ThemePref } from "./lib/theme";
import type { RunMode } from "./lib/types";
import { DiagnosticsPage } from "./pages/DiagnosticsPage";
import { EqualizerPage } from "./pages/EqualizerPage";
import { LyricsPage } from "./pages/LyricsPage";
import { PlaybackPage } from "./pages/PlaybackPage";
import { SpectrumPage } from "./pages/SpectrumPage";
import { VoicePage } from "./pages/VoicePage";
import { HardwarePage } from "./pages/HardwarePage";
import { AudioProvider, useAudio } from "./state/AudioContext";
import { PAGES, readLastPage, saveLastPage, type PageId } from "./state/pages";
import { useSidebarWidth, type SidebarWidthController } from "./state/useSidebarWidth";

const THEME_OPTIONS: ReadonlyArray<SegmentedOption<ThemePref>> = [
  { value: "light", icon: "sun", title: "浅色主题" },
  { value: "dark", icon: "moon", title: "深色主题" },
  { value: "system", icon: "monitor", title: "跟随系统" },
];

const MODE_OPTIONS: ReadonlyArray<SegmentedOption<RunMode>> = [
  { value: "board", icon: "plug", label: "板卡模式", title: "板卡模式：经 UDP 发送到 AX7Z020，由板端处理并调用本机 ASR" },
  { value: "local", icon: "headphones", label: "本地模式", title: "本地模式：本机 DSP + winmm 输出 + 直接调用本机 ASR，不连接开发板、不驱动板载 LED" },
];

const NAV_GROUPS: ReadonlyArray<"工作台" | "系统"> = ["工作台", "系统"];
const DRAFT_PAGES: ReadonlyArray<PageId> = ["equalizer", "voice", "lyrics", "hardware"];

function Sidebar({
  page,
  onNavigate,
  dirty,
  sidebar,
}: {
  page: PageId;
  onNavigate: (page: PageId) => void;
  dirty: boolean;
  sidebar: SidebarWidthController;
}) {
  const { state } = useAudio();
  const conn = connectionSummary(state);
  const mode: RunMode = state?.mode ?? "board";
  const localHealth = state?.localAsr;
  const localTone = localHealth ? localAsrTone(localHealth) : "neutral";

  return (
    <aside className="sidebar">
      <div className="brand">
        <div className="brand-mark" aria-hidden="true">
          <Icon name="spectrum" size={17} />
        </div>
        <div className="brand-text">
          <span className="brand-name">Zynq Audio Studio</span>
          <span className="brand-sub">AX7Z020 · 实时音频工作站</span>
        </div>
      </div>

      <nav className="nav" aria-label="主导航">
        {NAV_GROUPS.map((group) => (
          <div key={group} className="nav-group">
            <div className="nav-group-label">{group}</div>
            {PAGES.filter((p) => p.group === group).map((p) => {
              const current = p.id === page;
              return (
                <button
                  key={p.id}
                  type="button"
                  className="nav-item"
                  aria-current={current ? "page" : undefined}
                  title={p.label}
                  onClick={() => onNavigate(p.id)}
                >
                  <Icon name={p.icon} size={16} className="nav-icon" />
                  <span className="nav-label">{p.label}</span>
                  {dirty && DRAFT_PAGES.includes(p.id) && (
                    <span className="nav-badge" title="有未应用的配置更改" aria-label="有未应用的配置更改" />
                  )}
                </button>
              );
            })}
          </div>
        ))}
      </nav>

      <div className="side-status">
        <div className="side-status-block">
          <span className="side-status-heading">运行模式</span>
          <div className="side-status-line">
            <span className={conn.dot} />
            <span className="side-status-line-text">{conn.label}</span>
          </div>
          {mode === "board" ? (
            <>
              <div className="side-status-pair" title="本机出口地址（实际路由选出的本机 IP 与 UDP 端口）">
                <span className="side-status-key">本机</span>
                <span className="side-status-val">{state?.localAddr || "—"}</span>
              </div>
              <div className="side-status-pair" title="板卡目标地址">
                <span className="side-status-key">板卡</span>
                <span className="side-status-val">{state?.board || "—"}</span>
              </div>
            </>
          ) : (
            <>
              <div className="side-status-pair">
                <span className="side-status-key">输出</span>
                <span className="side-status-val">winmm · 48 kHz</span>
              </div>
              <div className="side-status-pair" title={localHealth?.message || state?.localAsrUrl}>
                <span className="side-status-key">ASR</span>
                <span className="side-status-val">
                  <span className={`dot dot-${localTone}`} />
                  {localHealth?.checked ? (localHealth.ok ? "就绪" : "不可用") : "未检查"}
                </span>
              </div>
            </>
          )}
        </div>

        {mode === "board" ? (
          <div className="side-status-block">
            <span className="side-status-heading">4-LED 状态镜像</span>
            {state ? <LedMirror state={state} compact /> : <span className="side-status-val">—</span>}
          </div>
        ) : (
          <div className="side-status-block">
            <span className="side-status-heading">本地处理</span>
            <span className="side-status-note">
              解码、EQ、人声、降噪、频谱与字幕均在本机完成，不连接开发板、不驱动板载 LED。
            </span>
          </div>
        )}
      </div>

      <div className="sidebar-edge" {...sidebar.handleProps} />
    </aside>
  );
}

function TopBar({
  title,
  theme,
  onTheme,
}: {
  title: string;
  theme: ThemePref;
  onTheme: (next: ThemePref) => void;
}) {
  const { state, setMode, busy } = useAudio();
  const conn = connectionSummary(state);
  const mode: RunMode = state?.mode ?? "board";
  const switchingBlocked = isStreamActive(state) || busy === "mode";

  return (
    <header className="topbar">
      <h1 className="topbar-title">{title}</h1>
      <div className="topbar-right">
        {state && (
          <>
            <Segmented
              label="运行模式"
              value={mode}
              options={MODE_OPTIONS}
              disabled={switchingBlocked}
              onChange={(next) => {
                if (next !== mode) void setMode(next);
              }}
            />
            <span
              className="conn-pill"
              title={
                mode === "local"
                  ? "本地模式（本机处理，不连接开发板）"
                  : `板卡模式：${state.localAddr || "本机"} → ${state.board}`
              }
            >
              <span className={conn.dot} />
              <span className="conn-text">{conn.label}</span>
              {mode === "board" && state.connected && state.rttMs > 0 && (
                <span className="mono">RTT {state.rttMs} ms</span>
              )}
            </span>
          </>
        )}
        <Segmented label="主题" value={theme} options={THEME_OPTIONS} onChange={onTheme} />
      </div>
    </header>
  );
}

function PageContent({ page, onNavigate }: { page: PageId; onNavigate: (page: PageId) => void }) {
  switch (page) {
    case "playback":
      return <PlaybackPage onNavigate={onNavigate} />;
    case "equalizer":
      return <EqualizerPage />;
    case "voice":
      return <VoicePage />;
    case "spectrum":
      return <SpectrumPage />;
    case "lyrics":
      return <LyricsPage />;
    case "hardware":
      return <HardwarePage onNavigate={onNavigate} />;
    case "diagnostics":
      return <DiagnosticsPage onNavigate={onNavigate} />;
  }
}

function AppShell() {
  const { state, loadError, actionError, dismissActionError, dismissAsrActionError, dirty } = useAudio();
  const [page, setPage] = useState<PageId>(() => readLastPage());
  const [theme, setTheme] = useState<ThemePref>(() => readTheme());
  const contentRef = useRef<HTMLDivElement>(null);
  const sidebar = useSidebarWidth();
  // Stale error banners (including ASR/health errors) never follow the user
  // to another page.
  useEffect(() => {
    dismissActionError();
    dismissAsrActionError();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [page]);

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  useEffect(() => {
    saveLastPage(page);
    const el = contentRef.current;
    if (el) el.scrollTop = 0;
  }, [page]);

  const meta = PAGES.find((p) => p.id === page) ?? PAGES[0];

  if (loadError) {
    return (
      <div className="boot">
        <div className="boot-card">
          <h1 className="boot-title">无法连接客户端后端</h1>
          <Alert tone="error">{loadError}</Alert>
          <p className="boot-hint">
            请在 Zynq Audio Studio 桌面应用（audio-link.exe）中打开本界面；浏览器预览请使用
            <span className="mono"> ?preview=1</span>。
          </p>
        </div>
      </div>
    );
  }

  if (!state) {
    return (
      <div className="boot">
        <div className="boot-card">
          <div className="boot-spinner" aria-hidden="true" />
          <p className="boot-hint">正在连接后端…</p>
        </div>
      </div>
    );
  }

  return (
    <div className="app" style={{ "--sidebar-w-user": `${sidebar.width}px` } as CSSProperties}>
      <Sidebar page={page} onNavigate={setPage} dirty={dirty} sidebar={sidebar} />
      <div className="main">
        <TopBar title={meta.title} theme={theme} onTheme={setTheme} />
        <main className="content" ref={contentRef}>
          <div className="content-inner">
            {actionError && (
              <Alert tone="error" title="操作失败" onDismiss={dismissActionError}>
                {actionError}
              </Alert>
            )}
            <PageContent page={page} onNavigate={setPage} />
          </div>
        </main>
        <ConfigBar page={page} />
      </div>
    </div>
  );
}

export default function App() {
  return (
    <AudioProvider>
      <AppShell />
    </AudioProvider>
  );
}
