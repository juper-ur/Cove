import { Events, Window } from "@wailsio/runtime";
import { Terminal, type ITheme } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon, type ISearchOptions, type ISearchResultChangeEvent } from "@xterm/addon-search";
import { WebLinksAddon } from "@xterm/addon-web-links";
import "@xterm/xterm/css/xterm.css";
import * as Zmodem from "zmodem.js";

import * as ConnectionService from "../bindings/github.com/juper-ur/Cove/internal/service/connectionservice.js";
import * as FileService from "../bindings/github.com/juper-ur/Cove/internal/service/fileservice.js";
import * as LocalTerminalService from "../bindings/github.com/juper-ur/Cove/internal/service/localterminalservice.js";
import * as ProfileService from "../bindings/github.com/juper-ur/Cove/internal/service/profileservice.js";
import * as UpdateService from "../bindings/github.com/juper-ur/Cove/internal/service/updateservice.js";
import * as WindTermService from "../bindings/github.com/juper-ur/Cove/internal/service/windtermservice.js";
import * as WindowService from "../bindings/github.com/juper-ur/Cove/internal/service/windowservice.js";
import {
    AuthMethod,
    SessionKind,
    SessionState,
    UpdateStage,
    type HostKeyInfo,
    type HostProfile,
    type LocalShell,
    type SessionInfo,
    type TerminalOutput,
    type UpdateInfo,
    type UpdateProgress,
    type WindTermImportOptions,
    type WindTermImportReport,
    type WindTermScanResult,
} from "../bindings/github.com/juper-ur/Cove/internal/domain/models.js";
import * as EventNames from "../bindings/events/index.js";
import { formatError } from "./errors.js";
import { SFTPPanel } from "./sftp.js";
import { SettingsStore } from "./settingsStore.js";

const settingsStore = new SettingsStore();

type SessionPhase = "connecting" | "active" | "failed";

interface SessionView {
    info: SessionInfo;
    // 标签页所处阶段：连接中 / 已连接（可交互终端）/ 连接失败。
    phase: SessionPhase;
    pane: HTMLDivElement;
    tab: HTMLButtonElement;
    tabName: HTMLSpanElement;
    tabClose: HTMLSpanElement;
    // 连接中与连接失败时显示的状态面板，升级为终端后移除。
    statePanel: HTMLDivElement | null;
    term?: Terminal;
    fit?: FitAddon;
    search?: SearchAddon;
    searchResultsSub?: { dispose(): void };
    resizeObserver?: ResizeObserver;
    decoder: TextDecoder;
    sentry?: Zmodem.Sentry;
    // 远端 rz 发来的是 ZRINIT，zmodem.js 的 Sentry 只识别 ZRQINIT，需自行扫描。
    scanTail: Uint8Array;
    uploadSession?: Zmodem.Session;
    // 记录用户最近提交的命令行，只有刚执行过 rz/sz 才允许启动 ZMODEM 传输。
    commandLine: string;
    lastCommand?: { text: string; at: number };
    // 终端输入状态机：用于跳过方向键等转义序列，并识别 bracketed paste 起止标记。
    inputState: "none" | "esc" | "csi" | "ss3" | "paste" | "pasteEsc" | "pasteCsi";
    csiParams: string;
    // 用户在连接完成前关闭了标签页：后续后台事件到达时据此清理，不再弹出界面。
    cancelled?: boolean;
    // 发起连接时使用的主机配置，用于失败标签页的「重试」与「编辑主机」。
    profile?: HostProfile;
}

// 正在等待后端分配会话 ID 的连接尝试，用于把前端占位标签页与后端事件绑定起来。
interface AwaitingAttempt {
    view: SessionView;
    profile: HostProfile;
    savedID: string | null;
    bound: boolean;
}

interface GroupNode {
    name: string;
    path: string;
    folders: Map<string, GroupNode>;
    hosts: HostProfile[];
}

interface ThemeChrome {
    bg: string;
    panel: string;
    panel2: string;
    sidebarTop: string;
    sidebarBottom: string;
    border: string;
    borderStrong: string;
    text: string;
    muted: string;
    accent: string;
    accent2: string;
    accentOn: string;
    accentText: string;
    accentSoft: string;
    scrollbar: string;
}

interface ThemePreset {
    id: string;
    name: string;
    chrome: ThemeChrome;
    terminal: ITheme;
}

// 终端主题预设：terminal 控制 xterm.js 配色，chrome 控制菜单、侧栏与弹窗等界面配色。
const THEMES: ThemePreset[] = [
    {
        id: "midnight",
        name: "午夜蓝",
        chrome: {
            bg: "#0b0f17", panel: "#111622", panel2: "#151c2c",
            sidebarTop: "#121826", sidebarBottom: "#0f141f",
            border: "#232c3f", borderStrong: "#2f3a52",
            text: "#e8edf7", muted: "#8a96ad",
            accent: "#5b8cff", accent2: "#6ee7ff", accentOn: "#ffffff",
            accentText: "#a9c2ff", accentSoft: "rgba(91, 140, 255, 0.14)", scrollbar: "#232c3f",
        },
        terminal: {
            background: "#0b0f17", foreground: "#e8edf7", cursor: "#5b8cff", cursorAccent: "#0b0f17",
            selectionBackground: "rgba(91, 140, 255, 0.32)",
            black: "#1b2233", red: "#ff6b7a", green: "#3ddc97", yellow: "#f7c948",
            blue: "#5b8cff", magenta: "#c792ea", cyan: "#6ee7ff", white: "#d7dfee",
            brightBlack: "#5f6b82", brightRed: "#ff8a96", brightGreen: "#6ef0b8", brightYellow: "#ffe08a",
            brightBlue: "#8fb0ff", brightMagenta: "#dcb2ff", brightCyan: "#9af1ff", brightWhite: "#f4f7ff",
        },
    },
    {
        id: "one-dark",
        name: "One Dark",
        chrome: {
            bg: "#21252b", panel: "#282c34", panel2: "#2f343f",
            sidebarTop: "#252a32", sidebarBottom: "#1f2329",
            border: "#3a404c", borderStrong: "#4b5263",
            text: "#d7dce5", muted: "#8b93a3",
            accent: "#61afef", accent2: "#56b6c2", accentOn: "#0b1220",
            accentText: "#9ecbff", accentSoft: "rgba(97, 175, 239, 0.16)", scrollbar: "#3a404c",
        },
        terminal: {
            background: "#282c34", foreground: "#abb2bf", cursor: "#61afef", cursorAccent: "#282c34",
            selectionBackground: "rgba(97, 175, 239, 0.3)",
            black: "#1e222a", red: "#e06c75", green: "#98c379", yellow: "#e5c07b",
            blue: "#61afef", magenta: "#c678dd", cyan: "#56b6c2", white: "#abb2bf",
            brightBlack: "#5c6370", brightRed: "#e06c75", brightGreen: "#98c379", brightYellow: "#e5c07b",
            brightBlue: "#61afef", brightMagenta: "#c678dd", brightCyan: "#56b6c2", brightWhite: "#ffffff",
        },
    },
    {
        id: "dracula",
        name: "Dracula",
        chrome: {
            bg: "#1e1f29", panel: "#282a36", panel2: "#313342",
            sidebarTop: "#242631", sidebarBottom: "#1c1d26",
            border: "#3b3e52", borderStrong: "#4d516b",
            text: "#f1f2f8", muted: "#9aa0c0",
            accent: "#bd93f9", accent2: "#8be9fd", accentOn: "#1a1326",
            accentText: "#d7c4ff", accentSoft: "rgba(189, 147, 249, 0.16)", scrollbar: "#3b3e52",
        },
        terminal: {
            background: "#282a36", foreground: "#f8f8f2", cursor: "#bd93f9", cursorAccent: "#282a36",
            selectionBackground: "rgba(189, 147, 249, 0.3)",
            black: "#21222c", red: "#ff5555", green: "#50fa7b", yellow: "#f1fa8c",
            blue: "#bd93f9", magenta: "#ff79c6", cyan: "#8be9fd", white: "#f8f8f2",
            brightBlack: "#6272a4", brightRed: "#ff6e6e", brightGreen: "#69ff94", brightYellow: "#ffffa5",
            brightBlue: "#d6acff", brightMagenta: "#ff92df", brightCyan: "#a4ffff", brightWhite: "#ffffff",
        },
    },
    {
        id: "nord",
        name: "Nord",
        chrome: {
            bg: "#242933", panel: "#2e3440", panel2: "#353c4a",
            sidebarTop: "#2b313c", sidebarBottom: "#232830",
            border: "#3f4859", borderStrong: "#4c566a",
            text: "#e5e9f0", muted: "#95a0b5",
            accent: "#88c0d0", accent2: "#81a1c1", accentOn: "#10202a",
            accentText: "#b8e0e8", accentSoft: "rgba(136, 192, 208, 0.16)", scrollbar: "#3f4859",
        },
        terminal: {
            background: "#2e3440", foreground: "#d8dee9", cursor: "#88c0d0", cursorAccent: "#2e3440",
            selectionBackground: "rgba(136, 192, 208, 0.3)",
            black: "#3b4252", red: "#bf616a", green: "#a3be8c", yellow: "#ebcb8b",
            blue: "#81a1c1", magenta: "#b48ead", cyan: "#88c0d0", white: "#e5e9f0",
            brightBlack: "#4c566a", brightRed: "#bf616a", brightGreen: "#a3be8c", brightYellow: "#ebcb8b",
            brightBlue: "#81a1c1", brightMagenta: "#b48ead", brightCyan: "#8fbcbb", brightWhite: "#eceff4",
        },
    },
    {
        id: "gruvbox",
        name: "Gruvbox",
        chrome: {
            bg: "#1d2021", panel: "#282828", panel2: "#32302f",
            sidebarTop: "#262626", sidebarBottom: "#1e1e1e",
            border: "#3c3836", borderStrong: "#504945",
            text: "#ebdbb2", muted: "#a89984",
            accent: "#fabd2f", accent2: "#8ec07c", accentOn: "#1d1a14",
            accentText: "#ffe08a", accentSoft: "rgba(250, 189, 47, 0.14)", scrollbar: "#3c3836",
        },
        terminal: {
            background: "#282828", foreground: "#ebdbb2", cursor: "#fe8019", cursorAccent: "#282828",
            selectionBackground: "rgba(254, 128, 25, 0.25)",
            black: "#282828", red: "#cc241d", green: "#98971a", yellow: "#d79921",
            blue: "#458588", magenta: "#b16286", cyan: "#689d6a", white: "#a89984",
            brightBlack: "#928374", brightRed: "#fb4934", brightGreen: "#b8bb26", brightYellow: "#fabd2f",
            brightBlue: "#83a598", brightMagenta: "#d3869b", brightCyan: "#8ec07c", brightWhite: "#ebdbb2",
        },
    },
    {
        id: "solarized-dark",
        name: "Solarized Dark",
        chrome: {
            bg: "#001f27", panel: "#002b36", panel2: "#073642",
            sidebarTop: "#002630", sidebarBottom: "#001b22",
            border: "#0b3f4d", borderStrong: "#155263",
            text: "#eee8d5", muted: "#8fa3a8",
            accent: "#268bd2", accent2: "#2aa198", accentOn: "#ffffff",
            accentText: "#9cc8e8", accentSoft: "rgba(38, 139, 210, 0.18)", scrollbar: "#0b3f4d",
        },
        terminal: {
            background: "#002b36", foreground: "#839496", cursor: "#93a1a1", cursorAccent: "#002b36",
            selectionBackground: "rgba(147, 161, 161, 0.28)",
            black: "#073642", red: "#dc322f", green: "#859900", yellow: "#b58900",
            blue: "#268bd2", magenta: "#d33682", cyan: "#2aa198", white: "#eee8d5",
            brightBlack: "#586e75", brightRed: "#cb4b16", brightGreen: "#586e75", brightYellow: "#657b83",
            brightBlue: "#839496", brightMagenta: "#6c71c4", brightCyan: "#93a1a1", brightWhite: "#fdf6e3",
        },
    },
    {
        id: "tokyo-night",
        name: "Tokyo Night",
        chrome: {
            bg: "#16161e", panel: "#1a1b26", panel2: "#202233",
            sidebarTop: "#1b1d2b", sidebarBottom: "#15161e",
            border: "#2a2e42", borderStrong: "#3b4261",
            text: "#c0caf5", muted: "#7f88ad",
            accent: "#7aa2f7", accent2: "#7dcfff", accentOn: "#0f1424",
            accentText: "#a9c4ff", accentSoft: "rgba(122, 162, 247, 0.16)", scrollbar: "#2a2e42",
        },
        terminal: {
            background: "#1a1b26", foreground: "#c0caf5", cursor: "#7aa2f7", cursorAccent: "#1a1b26",
            selectionBackground: "rgba(122, 162, 247, 0.3)",
            black: "#15161e", red: "#f7768e", green: "#9ece6a", yellow: "#e0af68",
            blue: "#7aa2f7", magenta: "#bb9af7", cyan: "#7dcfff", white: "#c0caf5",
            brightBlack: "#414868", brightRed: "#f7768e", brightGreen: "#9ece6a", brightYellow: "#e0af68",
            brightBlue: "#7aa2f7", brightMagenta: "#bb9af7", brightCyan: "#7dcfff", brightWhite: "#ffffff",
        },
    },
    {
        id: "monokai",
        name: "Monokai",
        chrome: {
            bg: "#1e1f1c", panel: "#272822", panel2: "#31322c",
            sidebarTop: "#24251f", sidebarBottom: "#1d1e1a",
            border: "#3e3d32", borderStrong: "#57564a",
            text: "#f8f8f2", muted: "#a6a28c",
            accent: "#a6e22e", accent2: "#66d9ef", accentOn: "#1c1f12",
            accentText: "#c9f58a", accentSoft: "rgba(166, 226, 46, 0.14)", scrollbar: "#3e3d32",
        },
        terminal: {
            background: "#272822", foreground: "#f8f8f2", cursor: "#f8f8f0", cursorAccent: "#272822",
            selectionBackground: "rgba(166, 226, 46, 0.25)",
            black: "#272822", red: "#f92672", green: "#a6e22e", yellow: "#f4bf75",
            blue: "#66d9ef", magenta: "#ae81ff", cyan: "#a1efe4", white: "#f8f8f2",
            brightBlack: "#75715e", brightRed: "#f92672", brightGreen: "#a6e22e", brightYellow: "#f4bf75",
            brightBlue: "#66d9ef", brightMagenta: "#ae81ff", brightCyan: "#a1efe4", brightWhite: "#f9f8f5",
        },
    },
];

const DEFAULT_THEME_ID = "midnight";
let activeThemeId = DEFAULT_THEME_ID;

function resolveTheme(id: string): ThemePreset {
    return THEMES.find((item) => item.id === id) ?? THEMES[0]!;
}

function currentTerminalTheme(): ITheme {
    return resolveTheme(activeThemeId).terminal;
}

function applyTheme(id: string, persist: boolean): void {
    const preset = resolveTheme(id);
    activeThemeId = preset.id;
    const c = preset.chrome;
    const root = document.documentElement;
    const cssVars: Record<string, string> = {
        "--bg": c.bg,
        "--panel": c.panel,
        "--panel-2": c.panel2,
        "--sidebar-top": c.sidebarTop,
        "--sidebar-bottom": c.sidebarBottom,
        "--border": c.border,
        "--border-strong": c.borderStrong,
        "--text": c.text,
        "--muted": c.muted,
        "--accent": c.accent,
        "--accent-2": c.accent2,
        "--accent-on": c.accentOn,
        "--accent-text": c.accentText,
        "--accent-soft": c.accentSoft,
        "--scrollbar": c.scrollbar,
    };
    for (const [name, value] of Object.entries(cssVars)) {
        root.style.setProperty(name, value);
    }
    // 已打开的终端同步切换配色；xterm.js 重新赋值 options.theme 会立即重绘。
    for (const view of views.values()) {
        if (view.term) {
            view.term.options.theme = preset.terminal;
        }
    }
    if (isTerminalSearchOpen()) {
        runTerminalSearch("next");
    }
    if (persist) {
        settingsStore.update({ theme: preset.id });
        setStatus(`终端主题已切换：${preset.name}`);
    }
}

const views = new Map<string, SessionView>();
const awaitingAttempts: AwaitingAttempt[] = [];
// 后端已建立但前端在连接中关闭的会话 ID，收到 active 事件时立即断开清理。
const dismissedSessions = new Set<string>();
const PENDING_SESSION_PREFIX = "pending:";
let pendingSessionSeq = 0;
let activeID: string | null = null;
let toastTimer: ReturnType<typeof setTimeout> | undefined;
// 编辑已有主机时保留其 ID，避免保存时新建重复记录；
// 双击已保存主机仅补录凭据时跳过保存，直接按原 ID 连接。
let editingID = "";
let skipSaveOnConnect = false;
let profilesCache: HostProfile[] = [];
// 本机可用 shell 列表（PowerShell、cmd、zsh 等），由 Go 侧按平台探测。
let localShells: LocalShell[] = [];
// 记录用户手动展开的文件夹路径；文件夹默认收起，刷新或重连后保持展开状态。
const expandedGroups = new Set<string>();

// ---------- 终端设置（字号 / 回滚缓冲区 / 光标闪烁） ----------

interface TerminalSettings {
    fontSize: number;
    scrollback: number;
    cursorBlink: boolean;
}

const DEFAULT_SETTINGS: TerminalSettings = { fontSize: 14, scrollback: 5000, cursorBlink: true };

function clampInt(value: number, min: number, max: number, fallback: number): number {
    if (!Number.isFinite(value)) {
        return fallback;
    }
    return Math.min(max, Math.max(min, Math.round(value)));
}

let terminalSettings: TerminalSettings = { ...DEFAULT_SETTINGS };

function el<T extends HTMLElement>(id: string): T {
    const node = document.getElementById(id);
    if (!node) {
        throw new Error(`缺少 DOM 元素: ${id}`);
    }
    return node as T;
}

const appRoot = el<HTMLDivElement>("app");
const menubar = el<HTMLElement>("menubar");
const menuRoots = el<HTMLElement>("menu-roots");
const sidebarResizer = el<HTMLDivElement>("sidebar-resizer");
const sidebarToggle = el<HTMLButtonElement>("btn-sidebar-toggle");
const tabBar = el<HTMLDivElement>("tab-bar");
const terminalHost = el<HTMLDivElement>("terminal-host");
const emptyState = el<HTMLDivElement>("empty-state");
const hostList = el<HTMLDivElement>("host-list");
const hostSearch = el<HTMLInputElement>("host-search");
const statusText = el<HTMLSpanElement>("status-text");
const statusConn = el<HTMLSpanElement>("status-conn");
const statusSize = el<HTMLSpanElement>("status-size");
const modal = el<HTMLDivElement>("modal");
const updateModal = el<HTMLDivElement>("update-modal");
const updateTitle = el<HTMLHeadingElement>("update-title");
const updateVersions = el<HTMLDivElement>("update-versions");
const updateNotes = el<HTMLDivElement>("update-notes");
const updateProgressWrap = el<HTMLDivElement>("update-progress-wrap");
const updateProgressFill = el<HTMLDivElement>("update-progress-fill");
const updateProgressText = el<HTMLDivElement>("update-progress-text");
const btnUpdateInstall = el<HTMLButtonElement>("btn-update-install");
const btnUpdateLater = el<HTMLButtonElement>("btn-update-later");
const btnUpdateClose = el<HTMLButtonElement>("btn-close-update");
const modalTitle = el<HTMLHeadingElement>("modal-title");
const hostKeyModal = el<HTMLDivElement>("hostkey-modal");
const confirmModal = el<HTMLDivElement>("confirm-modal");
const confirmText = el<HTMLParagraphElement>("confirm-text");
const contextMenu = el<HTMLDivElement>("context-menu");
const hkAddress = el<HTMLDivElement>("hk-address");
const hkFingerprint = el<HTMLDivElement>("hk-fingerprint");
const hkType = el<HTMLDivElement>("hk-type");
const toast = el<HTMLDivElement>("toast");
const form = el<HTMLFormElement>("connect-form");

const fName = el<HTMLInputElement>("f-name");
const fGroup = el<HTMLInputElement>("f-group");
const groupOptions = el<HTMLDataListElement>("group-options");
const fHost = el<HTMLInputElement>("f-host");
const fPort = el<HTMLInputElement>("f-port");
const fUser = el<HTMLInputElement>("f-user");
const fAuth = el<HTMLSelectElement>("f-auth");
const fPassword = el<HTMLInputElement>("f-password");
const fKeyPath = el<HTMLInputElement>("f-keypath");
const fPassphrase = el<HTMLInputElement>("f-passphrase");
const fSave = el<HTMLInputElement>("f-save");
const fRemember = el<HTMLInputElement>("f-remember");
const rowPassword = el<HTMLDivElement>("row-password");
const rowKey = el<HTMLDivElement>("row-key");
const rowPassphrase = el<HTMLDivElement>("row-passphrase");
const settingsModal = el<HTMLDivElement>("settings-modal");
const infoModal = el<HTMLDivElement>("info-modal");
const infoTitle = el<HTMLHeadingElement>("info-title");
const infoSubtitle = el<HTMLParagraphElement>("info-subtitle");
const infoBody = el<HTMLDivElement>("info-body");
const setFontSize = el<HTMLInputElement>("set-font-size");
const setScrollback = el<HTMLInputElement>("set-scrollback");
const setCursorBlink = el<HTMLInputElement>("set-cursor-blink");
const newTabBtn = el<HTMLButtonElement>("btn-new-tab");
const newTabMenu = el<HTMLDivElement>("new-tab-menu");
const searchBar = el<HTMLDivElement>("terminal-search");
const searchInput = el<HTMLInputElement>("terminal-search-input");
const searchCount = el<HTMLSpanElement>("terminal-search-count");
const searchCaseBtn = el<HTMLButtonElement>("terminal-search-case");
const searchRegexBtn = el<HTMLButtonElement>("terminal-search-regex");
const searchPrevBtn = el<HTMLButtonElement>("terminal-search-prev");
const searchNextBtn = el<HTMLButtonElement>("terminal-search-next");
const searchCloseBtn = el<HTMLButtonElement>("terminal-search-close");
let sftpPanel: SFTPPanel | null = null;

function showToast(message: string): void {
    toast.textContent = message;
    toast.classList.remove("hidden");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => toast.classList.add("hidden"), 8000);
}

function setStatus(text: string): void {
    statusText.textContent = text;
}

function formatConnection(info: SessionInfo): string {
    if (info.kind === SessionKind.SessionKindLocal) {
        return `本地 · ${info.name}`;
    }
    if (!info.host) {
        return "";
    }
    return `${info.username}@${info.host}:${info.port}`;
}

// ---------- 侧栏宽度拖拽 ----------

const SIDEBAR_DEFAULT = 240;
const SIDEBAR_MIN = 168;
const SIDEBAR_MAX_RATIO = 0.45;

function setSidebarCollapsed(collapsed: boolean, persist: boolean): void {
    appRoot.classList.toggle("sidebar-collapsed", collapsed);
    sidebarToggle.title = collapsed ? "展开侧栏" : "收起侧栏";
    sidebarToggle.textContent = collapsed ? "»" : "☰";
    if (persist) {
        settingsStore.update({ sidebarCollapsed: collapsed });
    }
}

function currentSidebarWidth(): number {
    const value = parseFloat(getComputedStyle(appRoot).getPropertyValue("--sidebar-width"));
    return Number.isFinite(value) && value > 0 ? value : SIDEBAR_DEFAULT;
}

function clampSidebarWidth(width: number): number {
    // 最大占窗口宽度的 45%，保证终端区域始终保留大部分空间。
    const max = Math.max(SIDEBAR_MIN, Math.round(window.innerWidth * SIDEBAR_MAX_RATIO));
    return Math.min(Math.max(Math.round(width), SIDEBAR_MIN), max);
}

function applySidebarWidth(width: number, persist: boolean): void {
    const clamped = clampSidebarWidth(width);
    appRoot.style.setProperty("--sidebar-width", `${clamped}px`);
    if (persist) {
        settingsStore.update({ sidebarWidth: clamped });
    }
}

function initSidebarResize(initialWidth: number, initialCollapsed: boolean): void {
    const width = Number.isFinite(initialWidth) && initialWidth > 0 ? initialWidth : SIDEBAR_DEFAULT;
    applySidebarWidth(width, false);
    setSidebarCollapsed(initialCollapsed, false);
    sidebarToggle.addEventListener("click", () => {
        setSidebarCollapsed(!appRoot.classList.contains("sidebar-collapsed"), true);
    });

    sidebarResizer.addEventListener("pointerdown", (event) => {
        if (event.button !== 0) {
            return;
        }
        event.preventDefault();
        sidebarResizer.setPointerCapture(event.pointerId);
        sidebarResizer.classList.add("dragging");
        document.body.classList.add("resizing");
    });
    sidebarResizer.addEventListener("pointermove", (event) => {
        if (!sidebarResizer.hasPointerCapture(event.pointerId)) {
            return;
        }
        applySidebarWidth(event.clientX - appRoot.getBoundingClientRect().left, false);
    });
    const finishDrag = (event: PointerEvent): void => {
        if (!sidebarResizer.hasPointerCapture(event.pointerId)) {
            return;
        }
        sidebarResizer.releasePointerCapture(event.pointerId);
        sidebarResizer.classList.remove("dragging");
        document.body.classList.remove("resizing");
        applySidebarWidth(currentSidebarWidth(), true);
    };
    sidebarResizer.addEventListener("pointerup", finishDrag);
    sidebarResizer.addEventListener("pointercancel", finishDrag);
    // 双击恢复默认宽度；键盘方向键可微调，Shift 加速。
    sidebarResizer.addEventListener("dblclick", () => applySidebarWidth(SIDEBAR_DEFAULT, true));
    sidebarResizer.addEventListener("keydown", (event) => {
        const step = event.shiftKey ? 40 : 12;
        if (event.key === "ArrowLeft") {
            applySidebarWidth(currentSidebarWidth() - step, true);
            event.preventDefault();
        } else if (event.key === "ArrowRight") {
            applySidebarWidth(currentSidebarWidth() + step, true);
            event.preventDefault();
        } else if (event.key === "Enter") {
            applySidebarWidth(SIDEBAR_DEFAULT, true);
            event.preventDefault();
        }
    });
    window.addEventListener("resize", () => applySidebarWidth(currentSidebarWidth(), false));
}

function syncAuthFields(): void {
    const isKey = fAuth.value === AuthMethod.AuthPrivateKey;
    rowPassword.classList.toggle("hidden", isKey);
    rowKey.classList.toggle("hidden", !isKey);
    rowPassphrase.classList.toggle("hidden", !isKey);
}

function clearForm(): void {
    form.reset();
    fPort.value = "22";
    fAuth.value = AuthMethod.AuthPassword;
    editingID = "";
    skipSaveOnConnect = false;
    syncAuthFields();
}

function openModal(): void {
    clearForm();
    modalTitle.textContent = "新建 SSH 连接";
    modal.classList.remove("hidden");
    fHost.focus();
}

function closeModal(): void {
    modal.classList.add("hidden");
}

// ---------- 设置弹窗 ----------

function openSettingsModal(): void {
    setFontSize.value = String(terminalSettings.fontSize);
    setScrollback.value = String(terminalSettings.scrollback);
    setCursorBlink.checked = terminalSettings.cursorBlink;
    settingsModal.classList.remove("hidden");
    setFontSize.focus();
}

function closeSettingsModal(): void {
    settingsModal.classList.add("hidden");
}

function saveTerminalSettings(): void {
    terminalSettings = {
        fontSize: clampInt(Number(setFontSize.value), 10, 24, terminalSettings.fontSize),
        scrollback: clampInt(Number(setScrollback.value), 1000, 50000, terminalSettings.scrollback),
        cursorBlink: setCursorBlink.checked,
    };
    settingsStore.update({
        fontSize: terminalSettings.fontSize,
        scrollback: terminalSettings.scrollback,
        cursorBlink: terminalSettings.cursorBlink,
    });
    for (const view of views.values()) {
        if (!view.term) {
            continue;
        }
        view.term.options.fontSize = terminalSettings.fontSize;
        view.term.options.cursorBlink = terminalSettings.cursorBlink;
        view.term.options.scrollback = terminalSettings.scrollback;
    }
    const activeView = activeID ? views.get(activeID) : undefined;
    if (activeView?.term && activeView.fit) {
        activeView.fit.fit();
        void ConnectionService.Resize(activeView.info.id, activeView.term.cols, activeView.term.rows).catch(() => undefined);
        statusSize.textContent = `${activeView.term.cols} × ${activeView.term.rows}`;
    }
    closeSettingsModal();
    showToast("设置已保存");
}

function initSettingsModal(): void {
    el<HTMLButtonElement>("btn-close-settings").addEventListener("click", closeSettingsModal);
    el<HTMLButtonElement>("btn-settings-cancel").addEventListener("click", closeSettingsModal);
    el<HTMLButtonElement>("btn-settings-save").addEventListener("click", saveTerminalSettings);
    settingsModal.addEventListener("click", (event) => {
        if (event.target === settingsModal) {
            closeSettingsModal();
        }
    });
}

// ---------- 终端内搜索 ----------

const IS_MAC = /mac/i.test(navigator.platform || navigator.userAgent);
const SEARCH_SHORTCUT_LABEL = IS_MAC ? "⌘F" : "Ctrl+Shift+F";
const QUIT_SHORTCUT_LABEL = IS_MAC ? "⌘Q" : "Ctrl+Q";

let searchCaseSensitive = false;
let searchUseRegex = false;

function isTerminalSearchOpen(): boolean {
    return !searchBar.classList.contains("hidden");
}

function activeTerminalView(): SessionView | undefined {
    if (activeID === null) {
        return undefined;
    }
    const view = views.get(activeID);
    return view?.term ? view : undefined;
}

function isTerminalSearchShortcut(event: KeyboardEvent): boolean {
    if (event.altKey || event.key.toLowerCase() !== "f") {
        return false;
    }
    if (event.ctrlKey && event.shiftKey && !event.metaKey) {
        return true;
    }
    return IS_MAC && event.metaKey && !event.ctrlKey && !event.shiftKey;
}

function rgbaFromHex(color: string, alpha: number): string {
    const match = /^#([0-9a-f]{6})$/i.exec(color.trim());
    if (!match) {
        return color;
    }
    const value = Number.parseInt(match[1], 16);
    return `rgba(${(value >> 16) & 0xff}, ${(value >> 8) & 0xff}, ${value & 0xff}, ${alpha})`;
}

function terminalSearchOptions(incremental: boolean): ISearchOptions {
    const preset = resolveTheme(activeThemeId);
    const accent = preset.chrome.accent;
    const accent2 = preset.chrome.accent2;
    const activeColor = preset.terminal.yellow ?? accent2;
    return {
        caseSensitive: searchCaseSensitive,
        regex: searchUseRegex,
        incremental,
        decorations: {
            matchBackground: rgbaFromHex(accent, 0.28),
            matchBorder: rgbaFromHex(accent2, 0.55),
            matchOverviewRuler: accent,
            activeMatchBackground: rgbaFromHex(activeColor, 0.5),
            activeMatchBorder: activeColor,
            activeMatchColorOverviewRuler: activeColor,
        },
    };
}

function clearTerminalSearchCount(): void {
    searchCount.textContent = "";
    searchCount.classList.remove("is-error");
}

function setTerminalSearchMessage(text: string, isError = false): void {
    searchCount.textContent = text;
    searchCount.classList.toggle("is-error", isError);
}

function updateTerminalSearchCount(result: ISearchResultChangeEvent): void {
    if (searchInput.value === "") {
        clearTerminalSearchCount();
        return;
    }
    if (result.resultCount <= 0) {
        setTerminalSearchMessage("无结果", true);
        return;
    }
    if (result.resultIndex < 0) {
        setTerminalSearchMessage(`${result.resultCount}+`);
        return;
    }
    setTerminalSearchMessage(`${result.resultIndex + 1}/${result.resultCount}`);
}

function runTerminalSearch(direction: "next" | "previous", incremental = false): void {
    if (!isTerminalSearchOpen()) {
        return;
    }
    const addon = activeTerminalView()?.search;
    if (!addon) {
        clearTerminalSearchCount();
        return;
    }
    const query = searchInput.value;
    if (query === "") {
        addon.clearDecorations();
        clearTerminalSearchCount();
        return;
    }
    try {
        const options = terminalSearchOptions(incremental);
        const found = direction === "next"
            ? addon.findNext(query, options)
            : addon.findPrevious(query, options);
        if (!found) {
            setTerminalSearchMessage("无结果", true);
        }
    } catch {
        setTerminalSearchMessage(searchUseRegex ? "无效的正则" : "搜索失败", true);
    }
}

function syncTerminalSearchToggles(): void {
    searchCaseBtn.setAttribute("aria-pressed", String(searchCaseSensitive));
    searchRegexBtn.setAttribute("aria-pressed", String(searchUseRegex));
}

function openTerminalSearch(): void {
    if (!activeTerminalView()?.search) {
        showToast("当前没有可搜索的终端");
        return;
    }
    closeMenus();
    hideContextMenu();
    closeNewTabMenu();
    if (isTerminalSearchOpen()) {
        searchInput.focus();
        searchInput.select();
        return;
    }
    searchBar.classList.remove("hidden");
    clearTerminalSearchCount();
    searchInput.focus();
    searchInput.select();
    if (searchInput.value !== "") {
        runTerminalSearch("next");
    }
}

function closeTerminalSearch(focusTerminal = true): void {
    if (!isTerminalSearchOpen()) {
        return;
    }
    searchBar.classList.add("hidden");
    searchInput.blur();
    clearTerminalSearchCount();
    const view = activeTerminalView();
    view?.search?.clearDecorations();
    if (focusTerminal) {
        view?.term?.focus();
    }
}

// 搜索栏是全局浮层：切换标签页时清除旧终端高亮，并把当前查询应用到新的活动终端。
function syncTerminalSearchToActive(previousID: string | null): void {
    if (!isTerminalSearchOpen()) {
        return;
    }
    if (previousID !== null) {
        views.get(previousID)?.search?.clearDecorations();
    }
    clearTerminalSearchCount();
    if (!activeTerminalView()?.search) {
        closeTerminalSearch(false);
        return;
    }
    if (searchInput.value !== "") {
        runTerminalSearch("next");
    }
}

function initTerminalSearch(): void {
    syncTerminalSearchToggles();
    const rerunCurrentQuery = (): void => {
        if (searchInput.value === "") {
            activeTerminalView()?.search?.clearDecorations();
            clearTerminalSearchCount();
            return;
        }
        runTerminalSearch("next");
    };

    searchInput.addEventListener("input", () => {
        if (searchInput.value === "") {
            activeTerminalView()?.search?.clearDecorations();
            clearTerminalSearchCount();
            return;
        }
        runTerminalSearch("next", true);
    });
    searchInput.addEventListener("keydown", (event) => {
        if (event.isComposing) {
            return;
        }
        if (event.key === "Enter") {
            event.preventDefault();
            runTerminalSearch(event.shiftKey ? "previous" : "next");
        }
    });
    searchCaseBtn.addEventListener("click", () => {
        searchCaseSensitive = !searchCaseSensitive;
        syncTerminalSearchToggles();
        rerunCurrentQuery();
        searchInput.focus();
    });
    searchRegexBtn.addEventListener("click", () => {
        searchUseRegex = !searchUseRegex;
        syncTerminalSearchToggles();
        rerunCurrentQuery();
        searchInput.focus();
    });
    searchPrevBtn.addEventListener("click", () => runTerminalSearch("previous"));
    searchNextBtn.addEventListener("click", () => runTerminalSearch("next"));
    searchCloseBtn.addEventListener("click", () => closeTerminalSearch());

    // 捕获阶段拦截，避免 Ctrl+Shift+F / Cmd+F 被 xterm 当成终端输入或触发 WebView 查找。
    document.addEventListener("keydown", (event) => {
        if (event.key === "Escape" && isTerminalSearchOpen() && !document.querySelector(".modal:not(.hidden)")) {
            event.preventDefault();
            event.stopPropagation();
            closeTerminalSearch();
            return;
        }
        if (!isTerminalSearchShortcut(event)) {
            return;
        }
        if (document.querySelector(".modal:not(.hidden)")) {
            return;
        }
        event.preventDefault();
        event.stopPropagation();
        openTerminalSearch();
    }, true);
}

// ---------- 标签栏「+」新建会话 ----------

// 标签栏「+」与「文件」菜单共用的新建会话条目。
function newSessionEntries(): MenuEntry[] {
    const entries: MenuEntry[] = [{ label: "新建连接", action: openModal }];
    if (localShells.length > 0) {
        for (const shell of localShells) {
            entries.push({
                label: `本地终端：${shell.name}`,
                action: () => { void openLocalTerminal(shell.id); },
            });
        }
    } else {
        entries.push({ label: "本地终端（未检测到可用 Shell）", disabled: true });
    }
    return entries;
}

function closeNewTabMenu(): void {
    newTabMenu.classList.add("hidden");
    newTabBtn.setAttribute("aria-expanded", "false");
}

function positionNewTabMenu(): void {
    const rect = newTabBtn.getBoundingClientRect();
    newTabMenu.style.left = `${Math.round(rect.left)}px`;
    newTabMenu.style.top = `${Math.round(rect.bottom + 6)}px`;
}

function toggleNewTabMenu(): void {
    if (!newTabMenu.classList.contains("hidden")) {
        closeNewTabMenu();
        return;
    }
    closeMenus();
    hideContextMenu();
    renderMenuEntries(newTabMenu, newSessionEntries());
    positionNewTabMenu();
    newTabMenu.classList.remove("hidden");
    newTabBtn.setAttribute("aria-expanded", "true");
}

function initNewTabButton(): void {
    newTabBtn.addEventListener("click", (event) => {
        event.stopPropagation();
        toggleNewTabMenu();
    });
}

async function loadLocalShells(): Promise<void> {
    try {
        localShells = (await LocalTerminalService.AvailableShells()) ?? [];
    } catch {
        // 探测失败时本地终端菜单显示为不可用，不影响 SSH 功能。
        localShells = [];
    }
    // 若菜单在探测完成前已打开，刷新条目避免一直显示「未检测到可用 Shell」。
    if (!newTabMenu.classList.contains("hidden")) {
        renderMenuEntries(newTabMenu, newSessionEntries());
        positionNewTabMenu();
    }
}

async function openLocalTerminal(shellID: string): Promise<void> {
    try {
        setStatus("正在打开本地终端 ...");
        await LocalTerminalService.OpenTerminal(shellID);
    } catch (err) {
        showToast(formatError(err));
        setStatus(`打开本地终端失败：${formatError(err)}`);
    }
}

function activateSession(id: string): void {
    const previousID = activeID;
    activeID = id;
    for (const [key, view] of views) {
        const active = key === id;
        view.pane.classList.toggle("active", active);
        view.tab.classList.toggle("active", active);
        if (active) {
            if (view.term && view.fit) {
                view.fit.fit();
                void ConnectionService.Resize(key, view.term.cols, view.term.rows).catch(() => undefined);
                statusSize.textContent = `${view.term.cols} × ${view.term.rows}`;
            } else {
                statusSize.textContent = "";
            }
            statusConn.textContent = view.phase === "connecting" ? "" : formatConnection(view.info);
        }
    }
    emptyState.classList.add("hidden");
    sftpPanel?.syncWithActiveSession();
    if (previousID !== id) {
        syncTerminalSearchToActive(previousID);
    }
}

function removeSession(id: string): void {
    const view = views.get(id);
    if (!view) {
        return;
    }
    view.resizeObserver?.disconnect();
    view.searchResultsSub?.dispose();
    view.term?.dispose();
    view.pane.remove();
    view.tab.remove();
    views.delete(id);
    binarySendQueues.delete(id);
    if (activeID === id) {
        activeID = null;
        const next = views.keys().next();
        if (!next.done) {
            activateSession(next.value);
        } else {
            emptyState.classList.remove("hidden");
            statusSize.textContent = "";
            statusConn.textContent = "";
        }
    }
    sftpPanel?.syncWithActiveSession();
    if (activeID === null && isTerminalSearchOpen()) {
        closeTerminalSearch(false);
    }
}

// 关闭标签页：已连接的会话通知后端断开；连接中或失败的标签页直接移除。
function closeSessionTab(view: SessionView): void {
    const id = view.info.id;
    sftpPanel?.onSessionClosed(id);
    if (view.phase === "active") {
        void ConnectionService.Disconnect(id).catch((err: unknown) => {
            showToast(formatError(err));
            removeSession(id);
        });
        return;
    }
    if (view.phase === "connecting") {
        view.cancelled = true;
        if (!id.startsWith(PENDING_SESSION_PREFIX)) {
            // 后端已分配会话 ID 但还在握手：收到 active 事件时自动断开。
            dismissedSessions.add(id);
        }
        setStatus("已取消连接");
    }
    removeSession(id);
}

// 根据视图信息还原主机配置，供失败标签页的「重试」「编辑主机」使用。
function resolveViewProfile(view: SessionView): HostProfile | undefined {
    if (view.info.profileId) {
        const saved = profilesCache.find((item) => item.id === view.info.profileId);
        if (saved) {
            return saved;
        }
    }
    if (view.profile) {
        return view.profile;
    }
    if (!view.info.host) {
        return undefined;
    }
    return {
        id: view.info.profileId ?? "",
        name: view.info.name,
        group: "",
        host: view.info.host,
        port: view.info.port || 22,
        username: view.info.username ?? "",
        authMethod: AuthMethod.AuthPassword,
        keyPath: "",
    };
}

function retryView(view: SessionView): void {
    const profile = resolveViewProfile(view);
    const id = view.info.id;
    if (view.phase === "connecting") {
        view.cancelled = true;
        if (!id.startsWith(PENDING_SESSION_PREFIX)) {
            dismissedSessions.add(id);
        }
    }
    removeSession(id);
    if (!profile) {
        openModal();
        return;
    }
    const saved = profile.id ? profilesCache.find((item) => item.id === profile.id) : undefined;
    if (saved) {
        void connectSavedProfile(saved);
        return;
    }
    // 未保存的快速连接不驻留口令，重试时让用户重新填写。
    openHostModal(profile, true, true);
}

function editViewProfile(view: SessionView): void {
    const profile = resolveViewProfile(view);
    closeSessionTab(view);
    if (!profile) {
        openModal();
        return;
    }
    openHostModal(profile, false, false);
}

function disconnectAllSessions(): void {
    for (const view of [...views.values()]) {
        closeSessionTab(view);
    }
}

// ---------- ZMODEM（rz/sz）支持 ----------

function base64ToBytes(value: string): Uint8Array {
    const binary = atob(value);
    const bytes = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i += 1) {
        bytes[i] = binary.charCodeAt(i);
    }
    return bytes;
}

function bytesToBase64(bytes: Uint8Array): string {
    let binary = "";
    const chunk = 0x8000;
    for (let i = 0; i < bytes.length; i += chunk) {
        binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
    }
    return btoa(binary);
}

// 按会话串行发送二进制回包，保证 ZMODEM 协议帧严格保序到达远端 PTY。
const binarySendQueues = new Map<string, Promise<void>>();

function queueBinaryInput(sessionID: string, octets: Uint8Array | number[]): void {
    const bytes = octets instanceof Uint8Array ? octets : new Uint8Array(octets);
    const payload = bytesToBase64(bytes);
    const previous = binarySendQueues.get(sessionID) ?? Promise.resolve();
    const next = previous
        .then(() => ConnectionService.SendInputBytes(sessionID, payload))
        .catch((err: unknown) => {
            showToast(`发送 ZMODEM 数据失败：${formatError(err)}`);
        });
    binarySendQueues.set(sessionID, next);
}

// 远端 rz 发的是 ZRINIT（** ZDLE B '1'），而 zmodem.js 的 Sentry 只扫描
// ZRQINIT（** ZDLE B '0'），因此这里自行扫描 ZRINIT 并创建发送会话。
const ZRINIT_PREFIX = [0x2a, 0x2a, 0x18, 0x42, 0x31];
const SZ_COMMAND_PATTERN = /(^|[\s;&|])(\S*\/)?(sz|lsz)(\s|$)/i;
const RZ_COMMAND_PATTERN = /(^|[\s;&|])(\S*\/)?(rz|lrz)(\s|$)/i;

function allowZmodemCommand(view: SessionView, pattern: RegExp): boolean {
    const last = view.lastCommand;
    return last !== undefined && Date.now() - last.at < 60_000 && pattern.test(last.text);
}

// 把普通可打印字符记入当前命令行，遇到回车即提交为最近命令。
function trackCommandChar(view: SessionView, ch: string): void {
    if (ch === "\r" || ch === "\n") {
        const text = view.commandLine.trim();
        if (text !== "") {
            view.lastCommand = { text, at: Date.now() };
        }
        view.commandLine = "";
    } else if (ch === "\x7f" || ch === "\b") {
        view.commandLine = view.commandLine.slice(0, -1);
    } else if (ch >= " " && ch <= "~") {
        view.commandLine += ch;
    }
}

function trackCommandInput(view: SessionView, data: string): void {
    for (const ch of data) {
        switch (view.inputState) {
            case "esc":
                // ESC 后若是 CSI（[）或 SS3（O）进入转义序列解析，否则当作 Alt 组合键丢弃。
                if (ch === "[") {
                    view.inputState = "csi";
                    view.csiParams = "";
                } else if (ch === "O") {
                    view.inputState = "ss3";
                } else {
                    view.inputState = "none";
                }
                continue;
            case "csi":
                // CSI 参数/中间字节范围 0x20-0x3f，终止字节 0x40-0x7e；
                // 遇到方向键等完整序列时整段跳过，不再污染命令行记录。
                if (ch >= "@" && ch <= "~") {
                    view.inputState = view.csiParams === "200" && ch === "~" ? "paste" : "none";
                } else if (ch >= " " && ch <= "?") {
                    view.csiParams += ch;
                } else {
                    view.inputState = "none";
                }
                continue;
            case "ss3":
                view.inputState = "none";
                continue;
            case "paste":
                // bracketed paste 内的文本等价于键盘输入，需要照常记录命令。
                if (ch === "\x1b") {
                    view.inputState = "pasteEsc";
                    continue;
                }
                trackCommandChar(view, ch);
                continue;
            case "pasteEsc":
                if (ch === "[") {
                    view.inputState = "pasteCsi";
                    view.csiParams = "";
                } else {
                    view.inputState = "none";
                    trackCommandChar(view, "\x1b");
                    trackCommandChar(view, ch);
                }
                continue;
            case "pasteCsi":
                if (ch >= "@" && ch <= "~") {
                    view.inputState = view.csiParams === "201" && ch === "~" ? "none" : "paste";
                } else if (ch >= " " && ch <= "?") {
                    view.csiParams += ch;
                } else {
                    view.inputState = "paste";
                }
                continue;
            default:
                if (ch === "\x1b") {
                    view.inputState = "esc";
                } else {
                    trackCommandChar(view, ch);
                }
        }
    }
}

function indexOfBytes(haystack: Uint8Array, needle: number[]): number {
    outer: for (let i = 0; i <= haystack.length - needle.length; i += 1) {
        for (let j = 0; j < needle.length; j += 1) {
            if (haystack[i + j] !== needle[j]) {
                continue outer;
            }
        }
        return i;
    }
    return -1;
}

// 返回末尾与帧头前缀部分匹配的长度，用于跨输出事件识别被拆开的 ZRINIT。
function partialPrefixSuffix(haystack: Uint8Array, prefix: number[]): number {
    const max = Math.min(haystack.length, prefix.length - 1);
    for (let len = max; len > 0; len -= 1) {
        let matched = true;
        for (let j = 0; j < len; j += 1) {
            if (haystack[haystack.length - len + j] !== prefix[j]) {
                matched = false;
                break;
            }
        }
        if (matched) {
            return len;
        }
    }
    return 0;
}

function handleZmodemDetect(view: SessionView, detection: Zmodem.Detection): void {
    // 只有用户刚提交过 sz/rz 命令才接受 ZMODEM，防止 cat 等输出伪造帧头注入字节。
    const pattern = detection.get_session_role() === "send" ? RZ_COMMAND_PATTERN : SZ_COMMAND_PATTERN;
    if (!allowZmodemCommand(view, pattern)) {
        const hint = `检测到 ZMODEM 握手，但最近未执行 rz/sz 命令（最近命令：${view.lastCommand?.text ?? "无"}），已忽略`;
        setStatus(hint);
        showToast(hint);
        detection.deny();
        return;
    }
    const session = detection.confirm();
    if (session.type === "send") {
        startUploadSession(view, session);
        return;
    }
    setStatus("远端准备发送文件（sz），正在协商接收 ...");
    receiveZmodemFiles(session);
}

function startUploadSession(view: SessionView, session: Zmodem.Session): void {
    view.uploadSession = session;
    session.set_sender((octets) => queueBinaryInput(view.info.id, octets));
    session.on("session_end", () => {
        if (view.uploadSession === session) {
            view.uploadSession = undefined;
        }
    });
    setStatus("远端请求上传（rz），正在打开文件选择框 ...");
    void pickFilesToSend(view, session);
}

// 终端输出统一入口：优先交给上传会话，其次扫描 ZRINIT，最后交给 Sentry 处理普通输出与 sz。
function handleTerminalBytes(view: SessionView, bytes: Uint8Array): void {
    if (view.uploadSession) {
        view.uploadSession.consume(Array.from(bytes));
        return;
    }
    const merged = new Uint8Array(view.scanTail.length + bytes.length);
    merged.set(view.scanTail, 0);
    merged.set(bytes, view.scanTail.length);
    view.scanTail = new Uint8Array(0);

    const hit = indexOfBytes(merged, ZRINIT_PREFIX);
    if (hit === -1) {
        const keep = partialPrefixSuffix(merged, ZRINIT_PREFIX);
        if (keep === 0) {
            view.sentry?.consume(merged);
            return;
        }
        view.sentry?.consume(merged.subarray(0, merged.length - keep));
        view.scanTail = merged.slice(merged.length - keep);
        return;
    }
    if (hit > 0) {
        view.sentry?.consume(merged.subarray(0, hit));
    }
    if (!allowZmodemCommand(view, RZ_COMMAND_PATTERN)) {
        const hint = `检测到 ZMODEM 握手，但最近未执行 rz 命令（最近命令：${view.lastCommand?.text ?? "无"}），已忽略`;
        setStatus(hint);
        showToast(hint);
        view.sentry?.consume(merged.subarray(hit));
        return;
    }
    const candidate = Array.from(merged.subarray(hit));
    let session: Zmodem.Session | undefined;
    try {
        session = Zmodem.Session.parse(candidate);
    } catch {
        session = undefined;
    }
    if (!session || session.type !== "send") {
        setStatus("解析 ZRINIT 握手失败，已忽略");
        showToast("解析 ZRINIT 握手失败，已忽略");
        view.sentry?.consume(merged.subarray(hit));
        return;
    }
    startUploadSession(view, session);
    if (candidate.length > 0) {
        session.consume(candidate);
    }
}

interface ZmodemUploadFile {
    name: string;
    size: number;
    mtime: number;
    data: Uint8Array;
}

async function pickFilesToSend(view: SessionView, session: Zmodem.Session): Promise<void> {
    let selected: { name: string; size: number; lastModified: number; dataBase64: string }[] = [];
    try {
        // 使用 Wails 原生文件选择对话框，避免 WebView2 拦截脚本触发的 input.click()。
        selected = (await FileService.OpenFiles()) ?? [];
    } catch (err) {
        showToast(`打开文件选择框失败：${formatError(err)}`);
        setStatus(`打开文件选择框失败：${formatError(err)}`);
        selected = [];
    }
    if (selected.length === 0) {
        try {
            session.abort();
        } catch {
            // 对端可能已超时退出，忽略重复中止。
        }
        view.uploadSession = undefined;
        setStatus("已取消上传");
        return;
    }
    const files: ZmodemUploadFile[] = selected.map((item) => ({
        name: item.name,
        size: item.size,
        mtime: item.lastModified,
        data: base64ToBytes(item.dataBase64),
    }));
    await sendFilesWithZmodem(view, session, files);
}

async function sendFilesWithZmodem(view: SessionView, session: Zmodem.Session, files: ZmodemUploadFile[]): Promise<void> {
    let filesRemaining = files.length;
    let bytesRemaining = files.reduce((sum, file) => sum + file.data.length, 0);
    try {
        for (const file of files) {
            setStatus(`ZMODEM 正在发送 ${file.name} ...`);
            const transfer = await session.send_offer({
                name: file.name,
                size: file.data.length,
                mtime: new Date(file.mtime),
                files_remaining: filesRemaining,
                bytes_remaining: bytesRemaining,
            });
            filesRemaining -= 1;
            bytesRemaining -= file.data.length;
            if (!transfer) {
                showToast(`远端跳过了 ${file.name}（如需覆盖同名文件请在服务器执行 rz -y）`);
                continue;
            }
            // 按 8 KiB 分片发送，与 lrzsz 接受的子包上限保持一致。
            const chunkSize = 8192;
            let offset = 0;
            while (offset < file.data.length) {
                const next = Math.min(offset + chunkSize, file.data.length);
                const chunk = file.data.subarray(offset, next);
                offset = next;
                if (offset >= file.data.length) {
                    await transfer.end(chunk);
                } else {
                    transfer.send(chunk);
                }
                setStatus(`ZMODEM 正在发送 ${file.name} ${Math.min(100, Math.round((offset / file.data.length) * 100))}%`);
            }
            if (file.data.length === 0) {
                await transfer.end(new Uint8Array(0));
            }
        }
        await session.close();
        // 上传完成后远端 rz 退出，自动发送一次回车换行恢复 shell 提示符，不额外弹提示。
        await ConnectionService.SendInput(view.info.id, "\r");
        setStatus(`会话 ${view.info.name} 已连接`);
    } catch (err) {
        view.uploadSession = undefined;
        try {
            session.abort();
        } catch {
            // 会话可能已经结束，忽略重复中止。
        }
        setStatus("ZMODEM 上传失败");
        showToast(`ZMODEM 上传失败：${formatError(err)}`);
    }
}

function receiveZmodemFiles(session: Zmodem.Session): void {
    session.on("offer", (offer) => {
        const details = offer.get_details();
        const name = details.name || "download.bin";
        const size = Number(details.size) || 0;
        void handleZmodemOffer(offer, name, size);
    });
    session.on("session_end", () => {
        setStatus("ZMODEM 会话结束");
    });
    session.start();
}

async function handleZmodemOffer(offer: Zmodem.Offer, name: string, size: number): Promise<void> {
    let savePath = "";
    try {
        savePath = await FileService.ChooseSavePath(name);
    } catch (err) {
        showToast(`选择保存路径失败：${formatError(err)}`);
        offer.skip();
        return;
    }
    if (!savePath) {
        offer.skip();
        setStatus(`已跳过 ${name}`);
        return;
    }
    const chunks: Uint8Array[] = [];
    let received = 0;
    offer.on("input", (octets) => {
        const chunk = new Uint8Array(octets);
        chunks.push(chunk);
        received += chunk.length;
        const percent = size > 0 ? Math.min(100, Math.round((received / size) * 100)) : 0;
        setStatus(size > 0 ? `ZMODEM 正在接收 ${name} ${percent}%` : `ZMODEM 正在接收 ${name} ...`);
    });
    try {
        await offer.accept();
        const merged = new Uint8Array(received);
        let offset = 0;
        for (const chunk of chunks) {
            merged.set(chunk, offset);
            offset += chunk.length;
        }
        await FileService.WriteFileBase64(savePath, bytesToBase64(merged));
        showToast(`已保存 ${name} 到 ${savePath}`);
        setStatus(`已接收 ${name}`);
    } catch (err) {
        setStatus("ZMODEM 接收失败");
        showToast(`ZMODEM 接收失败：${formatError(err)}`);
    }
}

function buildViewShell(
    info: SessionInfo,
    phase: SessionPhase,
    profile?: HostProfile,
): SessionView {
    const pane = document.createElement("div");
    pane.className = "terminal-pane";
    let statePanel: HTMLDivElement | null = null;
    if (phase !== "active") {
        pane.classList.add("session-pending");
        statePanel = document.createElement("div");
        statePanel.className = "session-state";
        const spinner = document.createElement("span");
        spinner.className = "session-spinner";
        const title = document.createElement("div");
        title.className = "session-state-title";
        title.textContent = phase === "connecting" ? "正在连接" : "连接失败";
        const detail = document.createElement("div");
        detail.className = "session-state-detail";
        detail.textContent = formatConnection(info);
        const actions = document.createElement("div");
        actions.className = "session-state-actions";
        statePanel.append(spinner, title, detail, actions);
        pane.appendChild(statePanel);
    }

    const tab = document.createElement("button");
    tab.type = "button";
    tab.className = "tab";
    tab.title = formatConnection(info);
    const tabName = document.createElement("span");
    tabName.className = "tab-name";
    tabName.textContent = info.name;
    const tabClose = document.createElement("span");
    tabClose.className = "tab-close";
    tabClose.textContent = "×";
    tabClose.title = "关闭标签页";
    tab.append(tabName, tabClose);

    terminalHost.appendChild(pane);
    tabBar.appendChild(tab);

    const view: SessionView = {
        info,
        phase,
        pane,
        tab,
        tabName,
        tabClose,
        statePanel,
        decoder: new TextDecoder("utf-8"),
        scanTail: new Uint8Array(0),
        commandLine: "",
        inputState: "none",
        csiParams: "",
        profile,
    };
    tab.addEventListener("click", () => activateSession(view.info.id));
    tab.addEventListener("contextmenu", (event) => {
        event.preventDefault();
        event.stopPropagation();
        showTabContextMenu(view, event.clientX, event.clientY);
    });
    tabClose.addEventListener("click", (event) => {
        event.stopPropagation();
        closeSessionTab(view);
    });
    return view;
}

// 复制会话：按当前标签页的主机配置再开一个独立连接；本地终端则重新打开同一种 Shell。
function duplicateSession(view: SessionView): void {
    if (view.info.kind === SessionKind.SessionKindLocal) {
        const shell = localShells.find((item) => item.name === view.info.name);
        if (!shell) {
            showToast("未找到对应的本地 Shell");
            return;
        }
        void openLocalTerminal(shell.id);
        return;
    }
    const profile = resolveViewProfile(view);
    if (!profile) {
        openModal();
        return;
    }
    const saved = profile.id ? profilesCache.find((item) => item.id === profile.id) : undefined;
    if (saved) {
        void connectSavedProfile(saved);
        return;
    }
    // 快速连接未保存的主机没有可复用凭据，重新弹出表单填写口令（主机信息已预填）。
    openHostModal(profile, true, true);
}

function showTabContextMenu(view: SessionView, x: number, y: number): void {
    hideContextMenu();
    addContextMenuItem("复制会话", false, () => duplicateSession(view));
    addContextMenuItem("关闭标签页", false, () => closeSessionTab(view));
    contextMenu.classList.remove("hidden");
    const rect = contextMenu.getBoundingClientRect();
    const left = Math.min(x, Math.max(8, window.innerWidth - rect.width - 8));
    const top = Math.min(y, Math.max(8, window.innerHeight - rect.height - 8));
    contextMenu.style.left = `${left}px`;
    contextMenu.style.top = `${top}px`;
}

// 会话就绪后在标签页内创建 xterm 终端并接入输入输出。
function mountTerminal(view: SessionView): void {
    const info = view.info;
    view.statePanel?.remove();
    view.statePanel = null;
    view.pane.classList.remove("session-pending");
    const term = new Terminal({
        cursorBlink: terminalSettings.cursorBlink,
        fontFamily: "Cascadia Mono, Consolas, 'Courier New', monospace",
        fontSize: terminalSettings.fontSize,
        lineHeight: 1.2,
        scrollback: terminalSettings.scrollback,
        theme: currentTerminalTheme(),
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.loadAddon(new WebLinksAddon());
    const search = new SearchAddon({ highlightLimit: 5000 });
    term.loadAddon(search);
    view.search = search;
    view.searchResultsSub = search.onDidChangeResults((result) => {
        if (isTerminalSearchOpen() && activeTerminalView() === view) {
            updateTerminalSearchCount(result);
        }
    });
    view.term = term;
    view.fit = fit;
    term.open(view.pane);
    fit.fit();

    // 输入经 Wails 绑定转发到 Go 侧 PTY；输出由 terminal:output 事件驱动。
    term.onData((data) => {
        trackCommandInput(view, data);
        void ConnectionService.SendInput(view.info.id, data).catch((err: unknown) => showToast(formatError(err)));
    });
    // 所有终端输出先经过 Sentry：普通文本交给 xterm，ZMODEM 启动序列触发文件传输。
    view.sentry = new Zmodem.Sentry({
        to_terminal: (octets) => {
            view.term?.write(view.decoder.decode(new Uint8Array(octets), { stream: true }));
        },
        sender: (octets) => {
            queueBinaryInput(view.info.id, octets);
        },
        on_detect: (detection) => {
            handleZmodemDetect(view, detection);
        },
        on_retract: () => undefined,
    });

    // 窗口尺寸变化时节流同步远端 PTY，避免 resize 风暴。
    let resizeTimer: ReturnType<typeof setTimeout> | undefined;
    const observer = new ResizeObserver(() => {
        clearTimeout(resizeTimer);
        resizeTimer = setTimeout(() => {
            if (!view.term || !view.fit) {
                return;
            }
            view.fit.fit();
            void ConnectionService.Resize(view.info.id, view.term.cols, view.term.rows).catch(() => undefined);
            if (activeID === view.info.id) {
                statusSize.textContent = `${view.term.cols} × ${view.term.rows}`;
            }
        }, 120);
    });
    observer.observe(terminalHost);
    view.resizeObserver = observer;

    if (activeID === info.id) {
        fit.fit();
        void ConnectionService.Resize(info.id, term.cols, term.rows).catch(() => undefined);
        statusSize.textContent = `${term.cols} × ${term.rows}`;
        term.focus();
        if (isTerminalSearchOpen()) {
            clearTerminalSearchCount();
            if (searchInput.value !== "") {
                runTerminalSearch("next");
            }
        }
    }
}

// 占位标签页收到后端 active 状态后就地升级为可交互终端。
function upgradeViewToTerminal(view: SessionView, info: SessionInfo): void {
    view.phase = "active";
    view.info = info;
    view.tab.classList.remove("connecting", "failed");
    view.tab.title = formatConnection(info);
    view.tabName.textContent = info.name;
    view.tabClose.title = "断开会话";
    mountTerminal(view);
    if (activeID === info.id) {
        statusConn.textContent = formatConnection(info);
        sftpPanel?.syncWithActiveSession();
    }
}

function createSessionView(info: SessionInfo): SessionView {
    const view = buildViewShell(info, "active");
    views.set(info.id, view);
    activateSession(info.id);
    upgradeViewToTerminal(view, info);
    return view;
}

// 点击连接后立即创建的占位标签页，界面先展示连接进度，成功后再创建终端。
function createPendingView(profile: HostProfile): SessionView {
    const info: SessionInfo = {
        id: `${PENDING_SESSION_PREFIX}${++pendingSessionSeq}`,
        profileId: profile.id,
        kind: SessionKind.SessionKindSSH,
        name: profile.name || profile.host,
        host: profile.host,
        port: profile.port,
        username: profile.username,
        state: SessionState.StateConnecting,
        cols: 0,
        rows: 0,
    };
    const view = buildViewShell(info, "connecting", profile);
    view.tab.classList.add("connecting");
    views.set(info.id, view);
    activateSession(info.id);
    return view;
}

function updateConnectingView(view: SessionView, message: string): void {
    if (view.phase === "connecting") {
        const detail = view.statePanel?.querySelector<HTMLDivElement>(".session-state-detail");
        if (detail) {
            detail.textContent = message;
        }
    }
    setStatus(message);
}

function markViewFailed(view: SessionView, message: string): void {
    view.phase = "failed";
    view.info.state = SessionState.StateFailed;
    view.info.message = message;
    view.tab.classList.remove("connecting");
    view.tab.classList.add("failed");
    view.tab.title = message;
    view.tabClose.title = "关闭标签页";
    const panel = view.statePanel;
    if (panel) {
        panel.classList.add("failed");
        panel.querySelector(".session-spinner")?.remove();
        const title = panel.querySelector<HTMLDivElement>(".session-state-title");
        if (title) {
            title.textContent = "连接失败";
        }
        const detail = panel.querySelector<HTMLDivElement>(".session-state-detail");
        if (detail) {
            detail.textContent = message;
        }
        const actions = panel.querySelector<HTMLDivElement>(".session-state-actions");
        if (actions) {
            actions.replaceChildren();
            const retry = document.createElement("button");
            retry.type = "button";
            retry.className = "btn btn-primary";
            retry.textContent = "重试";
            retry.addEventListener("click", () => retryView(view));
            const edit = document.createElement("button");
            edit.type = "button";
            edit.className = "btn";
            edit.textContent = "编辑主机";
            edit.addEventListener("click", () => editViewProfile(view));
            const close = document.createElement("button");
            close.type = "button";
            close.className = "btn";
            close.textContent = "关闭";
            close.addEventListener("click", () => closeSessionTab(view));
            actions.append(retry, edit, close);
        }
    }
    if (activeID === view.info.id) {
        statusConn.textContent = formatConnection(view.info);
        statusSize.textContent = "";
    }
}

// 后端事件到达时，把前端占位标签页绑定到真实会话 ID。
function bindViewToSession(attempt: AwaitingAttempt, info: SessionInfo): void {
    const view = attempt.view;
    const oldID = view.info.id;
    const merged: SessionInfo = { ...view.info, ...info };
    if (oldID !== info.id) {
        views.delete(oldID);
        views.set(info.id, view);
        if (activeID === oldID) {
            activeID = info.id;
        }
    }
    view.info = merged;
    attempt.bound = true;
    view.tab.title = formatConnection(merged);
    if (merged.name) {
        view.tabName.textContent = merged.name;
    }
    if (activeID === info.id) {
        statusConn.textContent = view.phase === "connecting" ? "" : formatConnection(merged);
    }
}

function findMatchingAttempt(info: SessionInfo): AwaitingAttempt | undefined {
    if (info.kind !== SessionKind.SessionKindSSH) {
        return undefined;
    }
    return awaitingAttempts.find((attempt) => {
        if (attempt.bound) {
            return false;
        }
        if (attempt.savedID && info.profileId) {
            return attempt.savedID === info.profileId;
        }
        return info.host === attempt.profile.host
            && info.port === attempt.profile.port
            && info.username === attempt.profile.username;
    });
}

function openHostModal(profile: HostProfile, focusCredential = false, skipSave = false): void {
    clearForm();
    editingID = profile.id;
    skipSaveOnConnect = skipSave;
    modalTitle.textContent = skipSave ? "输入连接口令" : "编辑 SSH 连接";
    fName.value = profile.name;
    fGroup.value = profile.group ?? "";
    fHost.value = profile.host;
    fPort.value = String(profile.port);
    fUser.value = profile.username;
    fAuth.value = profile.authMethod;
    fKeyPath.value = profile.keyPath ?? "";
    fSave.checked = !skipSave;
    fRemember.checked = true;
    syncAuthFields();
    modal.classList.remove("hidden");
    if (focusCredential) {
        (profile.authMethod === AuthMethod.AuthPrivateKey ? fPassphrase : fPassword).focus();
    } else {
        fHost.focus();
    }
}

function confirmDeleteHost(profile: HostProfile): Promise<boolean> {
    const label = profile.name || profile.host;
    confirmText.textContent = `确定删除主机「${label}」（${profile.username}@${profile.host}:${profile.port}）吗？此操作只删除本地配置与加密口令，不影响服务器。`;
    confirmModal.classList.remove("hidden");
    return new Promise<boolean>((resolve) => {
        const cleanup = (accepted: boolean): void => {
            confirmModal.classList.add("hidden");
            el<HTMLButtonElement>("confirm-ok").removeEventListener("click", onAccept);
            el<HTMLButtonElement>("confirm-cancel").removeEventListener("click", onCancel);
            resolve(accepted);
        };
        const onAccept = (): void => cleanup(true);
        const onCancel = (): void => cleanup(false);
        el<HTMLButtonElement>("confirm-ok").addEventListener("click", onAccept);
        el<HTMLButtonElement>("confirm-cancel").addEventListener("click", onCancel);
    });
}

async function deleteHost(profile: HostProfile): Promise<void> {
    const accepted = await confirmDeleteHost(profile);
    if (!accepted) {
        return;
    }
    try {
        await ProfileService.Delete(profile.id);
        await refreshHosts();
        setStatus(`已删除主机 ${profile.name || profile.host}`);
    } catch (err) {
        showToast(formatError(err));
    }
}

function hideContextMenu(): void {
    contextMenu.classList.add("hidden");
    contextMenu.replaceChildren();
}

function addContextMenuItem(label: string, danger: boolean, action: () => void): void {
    const button = document.createElement("button");
    button.type = "button";
    button.className = danger ? "context-menu-item danger" : "context-menu-item";
    button.textContent = label;
    button.addEventListener("click", (event) => {
        event.stopPropagation();
        hideContextMenu();
        action();
    });
    contextMenu.appendChild(button);
}

function showHostContextMenu(profile: HostProfile, x: number, y: number): void {
    hideContextMenu();
    addContextMenuItem("连接", false, () => void connectSavedProfile(profile));
    addContextMenuItem("编辑", false, () => openHostModal(profile));
    const separator = document.createElement("div");
    separator.className = "context-menu-sep";
    contextMenu.appendChild(separator);
    addContextMenuItem("删除", true, () => void deleteHost(profile));
    contextMenu.classList.remove("hidden");
    // 靠近窗口边缘时向内收，避免菜单被裁切。
    const rect = contextMenu.getBoundingClientRect();
    const left = Math.min(x, Math.max(8, window.innerWidth - rect.width - 8));
    const top = Math.min(y, Math.max(8, window.innerHeight - rect.height - 8));
    contextMenu.style.left = `${left}px`;
    contextMenu.style.top = `${top}px`;
}

// 判断连接失败是否与凭据有关（口令错误、私钥需要口令等），仅这类错误
// 才需要弹出表单让用户补录；网络超时等错误直接提示，避免误以为自动连接失效。
function isCredentialError(message: string): boolean {
    const lower = message.toLowerCase();
    return lower.includes("authenticate")
        || lower.includes("认证")
        || lower.includes("口令为空")
        || lower.includes("passphrase")
        || lower.includes("解析私钥")
        || lower.includes("私钥口令");
}

async function connectSavedProfile(profile: HostProfile): Promise<void> {
    // 之前失败的标签页在重试时先清理，避免同一主机堆叠多个失败标签页；
    // 已连接或连接中的会话允许继续新建，同一主机可同时打开多个会话。
    for (const [id, view] of [...views]) {
        if (view.phase === "failed" && view.info.profileId === profile.id) {
            removeSession(id);
        }
    }
    let hasStored = false;
    try {
        hasStored = await ConnectionService.HasCredentials(profile.id);
    } catch {
        hasStored = false;
    }
    // 口令认证且未记住口令时必须先补录；私钥认证即使没有保存口令，
    // 也可以直接尝试用本机私钥文件连接（加密私钥失败时再弹出表单补录口令）。
    if (!hasStored && profile.authMethod !== AuthMethod.AuthPrivateKey) {
        openHostModal(profile, true, true);
        return;
    }
    // Go 侧在参数为空时自动从加密凭据存储读取口令。
    const outcome = await performConnect(profile, profile.id, "", "");
    if (outcome.status === "failed" && isCredentialError(outcome.message)) {
        openHostModal(profile, true, true);
    }
}

// ---------- 侧栏文件夹树与搜索 ----------

function groupTree(profiles: HostProfile[]): GroupNode {
    const root: GroupNode = { name: "", path: "", folders: new Map(), hosts: [] };
    for (const profile of profiles) {
        const segments = (profile.group ?? "")
            .split("/")
            .map((segment) => segment.trim())
            .filter((segment) => segment.length > 0);
        let node = root;
        for (const segment of segments) {
            const existing = node.folders.get(segment);
            if (existing) {
                node = existing;
                continue;
            }
            const path = node.path ? `${node.path}/${segment}` : segment;
            const child: GroupNode = { name: segment, path, folders: new Map(), hosts: [] };
            node.folders.set(segment, child);
            node = child;
        }
        node.hosts.push(profile);
    }
    sortTree(root);
    return root;
}

function sortTree(node: GroupNode): void {
    node.hosts.sort((a, b) => (a.name || a.host).localeCompare(b.name || b.host, "zh-CN"));
    for (const child of node.folders.values()) {
        sortTree(child);
    }
}

function countHosts(node: GroupNode): number {
    let total = node.hosts.length;
    for (const child of node.folders.values()) {
        total += countHosts(child);
    }
    return total;
}

function createHostItem(profile: HostProfile, depth: number): HTMLDivElement {
    const item = document.createElement("div");
    item.className = "host-item";
    item.style.marginLeft = `${depth * 10}px`;
    item.title = "双击连接，右键菜单";

    const main = document.createElement("div");
    main.className = "host-main";
    const line = document.createElement("div");
    line.className = "host-line";
    const name = document.createElement("div");
    name.className = "host-name";
    name.textContent = profile.name;
    const isKey = profile.authMethod === AuthMethod.AuthPrivateKey;
    const badge = document.createElement("span");
    badge.className = isKey ? "host-badge key" : "host-badge";
    badge.textContent = isKey ? "密钥" : "口令";
    line.append(name, badge);
    const desc = document.createElement("div");
    desc.className = "host-desc";
    desc.textContent = `${profile.username}@${profile.host}:${profile.port}`;
    main.append(line, desc);

    const del = document.createElement("button");
    del.type = "button";
    del.className = "host-del";
    del.textContent = "×";
    del.title = "删除主机";
    del.addEventListener("contextmenu", (event) => {
        event.stopPropagation();
    });
    del.addEventListener("click", (event) => {
        event.stopPropagation();
        void deleteHost(profile);
    });

    item.append(main, del);
    // 单击不触发编辑，避免误触；右键弹出操作菜单，双击直接连接。
    item.addEventListener("contextmenu", (event) => {
        event.preventDefault();
        event.stopPropagation();
        showHostContextMenu(profile, event.clientX, event.clientY);
    });
    item.addEventListener("dblclick", () => {
        void connectSavedProfile(profile);
    });
    return item;
}

function renderTree(node: GroupNode, container: HTMLElement, depth: number, searching: boolean): void {
    const folders = Array.from(node.folders.values()).sort((a, b) => a.name.localeCompare(b.name, "zh-CN"));
    for (const folder of folders) {
        const wrapper = document.createElement("div");
        // 文件夹默认收起；搜索时强制展开以便查看匹配结果，但不改变用户的展开记录。
        const collapsed = !searching && !expandedGroups.has(folder.path);
        wrapper.className = collapsed ? "folder collapsed" : "folder";

        const row = document.createElement("div");
        row.className = "folder-row";
        row.style.marginLeft = `${depth * 10}px`;
        row.title = collapsed ? "展开文件夹" : "折叠文件夹";
        const chevron = document.createElement("span");
        chevron.className = "folder-chevron";
        chevron.textContent = "▾";
        const icon = document.createElement("span");
        icon.className = "folder-icon";
        icon.textContent = "📁";
        const label = document.createElement("span");
        label.className = "folder-name";
        label.textContent = folder.name;
        const count = document.createElement("span");
        count.className = "folder-count";
        count.textContent = String(countHosts(folder));
        row.append(chevron, icon, label, count);
        row.addEventListener("click", () => {
            if (expandedGroups.has(folder.path)) {
                expandedGroups.delete(folder.path);
            } else {
                expandedGroups.add(folder.path);
            }
            renderHosts(profilesCache);
        });

        const children = document.createElement("div");
        children.className = "folder-children";
        renderTree(folder, children, depth + 1, searching);
        wrapper.append(row, children);
        container.appendChild(wrapper);
    }
    for (const profile of node.hosts) {
        container.appendChild(createHostItem(profile, depth));
    }
}

function renderGroupOptions(profiles: HostProfile[]): void {
    const paths = new Set<string>();
    for (const profile of profiles) {
        const segments = (profile.group ?? "").split("/").filter((segment) => segment.length > 0);
        let current = "";
        for (const segment of segments) {
            current = current ? `${current}/${segment}` : segment;
            paths.add(current);
        }
    }
    groupOptions.replaceChildren();
    for (const path of Array.from(paths).sort((a, b) => a.localeCompare(b, "zh-CN"))) {
        const option = document.createElement("option");
        option.value = path;
        groupOptions.appendChild(option);
    }
}

function renderHosts(profiles: HostProfile[]): void {
    hostList.replaceChildren();
    if (profiles.length === 0) {
        const empty = document.createElement("div");
        empty.className = "host-empty";
        empty.textContent = "暂无保存的主机，点击「新建连接」添加";
        hostList.appendChild(empty);
        return;
    }
    const keyword = hostSearch.value.trim().toLowerCase();
    const filtered = keyword === ""
        ? profiles
        : profiles.filter((profile) => [profile.name, profile.host, profile.username, String(profile.port), profile.group ?? ""]
            .some((value) => value.toLowerCase().includes(keyword)));
    if (filtered.length === 0) {
        const empty = document.createElement("div");
        empty.className = "host-empty";
        empty.textContent = `没有匹配「${keyword}」的主机`;
        hostList.appendChild(empty);
        return;
    }
    renderTree(groupTree(filtered), hostList, 0, keyword !== "");
}

async function refreshHosts(): Promise<void> {
    try {
        const profiles = await ProfileService.List();
        profilesCache = profiles ?? [];
        renderGroupOptions(profilesCache);
        renderHosts(profilesCache);
    } catch (err) {
        showToast(formatError(err));
    }
}

function buildProfile(): HostProfile {
    return {
        id: editingID,
        name: fName.value.trim(),
        group: fGroup.value.trim(),
        host: fHost.value.trim(),
        port: Number(fPort.value) || 22,
        username: fUser.value.trim(),
        authMethod: fAuth.value as AuthMethod,
        keyPath: fAuth.value === AuthMethod.AuthPrivateKey ? fKeyPath.value.trim() : "",
    };
}

async function persistCredential(profileID: string, password: string, passphrase: string): Promise<void> {
    try {
        if (fRemember.checked) {
            if (password !== "" || passphrase !== "") {
                await ConnectionService.SaveCredentials(profileID, password, passphrase);
            }
        } else {
            await ConnectionService.DeleteCredentials(profileID);
        }
    } catch (err) {
        showToast(`保存加密凭据失败：${formatError(err)}`);
    }
}

async function saveProfileOnly(): Promise<void> {
    try {
        const profile = buildProfile();
        const saved = await ProfileService.Save(profile);
        await refreshHosts();
        if (saved) {
            await persistCredential(saved.id, fPassword.value, fPassphrase.value);
        }
        fPassword.value = "";
        fPassphrase.value = "";
        closeModal();
        setStatus(`已保存主机 ${profile.name || profile.host}（未连接）`);
    } catch (err) {
        showToast(formatError(err));
    }
}

function confirmHostKey(info: HostKeyInfo): Promise<boolean> {
    hkAddress.textContent = info.address;
    hkFingerprint.textContent = info.fingerprint;
    hkType.textContent = `密钥类型：${info.keyType}`;
    // 确认指纹期间先收起连接表单，避免两个弹窗叠在一起被误认为无反应。
    modal.classList.add("hidden");
    hostKeyModal.classList.remove("hidden");
    return new Promise<boolean>((resolve) => {
        const cleanup = (accepted: boolean): void => {
            hostKeyModal.classList.add("hidden");
            if (!accepted) {
                modal.classList.remove("hidden");
            }
            el<HTMLButtonElement>("hk-accept").removeEventListener("click", onAccept);
            el<HTMLButtonElement>("hk-cancel").removeEventListener("click", onCancel);
            resolve(accepted);
        };
        const onAccept = (): void => cleanup(true);
        const onCancel = (): void => cleanup(false);
        el<HTMLButtonElement>("hk-accept").addEventListener("click", onAccept);
        el<HTMLButtonElement>("hk-cancel").addEventListener("click", onCancel);
    });
}

type ConnectOutcome =
    | { status: "connected"; info: SessionInfo }
    | { status: "failed"; message: string }
    | { status: "cancelled" };

async function performConnect(
    profile: HostProfile,
    savedID: string | null,
    password: string,
    passphrase: string,
): Promise<ConnectOutcome> {
    // 点击连接后立即新建占位标签页，连接进度与失败原因都在标签页内展示。
    const view = createPendingView(profile);
    updateConnectingView(view, `正在检查 ${profile.host}:${profile.port} 的主机密钥 ...`);
    try {
        const keyInfo = savedID
            ? await ConnectionService.InspectHostKey(savedID)
            : await ConnectionService.InspectHostKeyQuick(profile);
        if (view.cancelled) {
            return { status: "cancelled" };
        }
        if (keyInfo.changed) {
            const message = "远端主机密钥已变更，已拒绝连接，请人工核对 known_hosts";
            markViewFailed(view, message);
            setStatus(`连接失败：${message}`);
            return { status: "failed", message };
        }
        if (!keyInfo.known) {
            const accepted = await confirmHostKey(keyInfo);
            if (view.cancelled) {
                return { status: "cancelled" };
            }
            if (!accepted) {
                removeSession(view.info.id);
                setStatus("已取消连接");
                return { status: "cancelled" };
            }
            if (savedID) {
                await ConnectionService.TrustHostKey(savedID);
            } else {
                await ConnectionService.TrustHostKeyQuick(profile);
            }
            if (view.cancelled) {
                return { status: "cancelled" };
            }
        }
        updateConnectingView(view, `正在连接 ${profile.username}@${profile.host}:${profile.port} ...`);
        const attempt: AwaitingAttempt = { view, profile, savedID, bound: false };
        awaitingAttempts.push(attempt);
        try {
            const info = savedID
                ? await ConnectionService.Connect(savedID, password, passphrase)
                : await ConnectionService.ConnectQuick(profile, password, passphrase);
            if (view.cancelled) {
                // 标签页在握手期间被关闭：立即清理后端已建立的会话。
                dismissedSessions.add(info.id);
                void ConnectionService.Disconnect(info.id)
                    .catch(() => undefined)
                    .finally(() => {
                        dismissedSessions.delete(info.id);
                    });
                return { status: "cancelled" };
            }
            // 事件可能晚于绑定到达，这里主动完成关联与终端挂载。
            if (!attempt.bound) {
                bindViewToSession(attempt, info);
            }
            if (view.phase !== "active") {
                upgradeViewToTerminal(view, info);
                setStatus(`会话 ${info.name} 已连接`);
            }
            return { status: "connected", info };
        } finally {
            const index = awaitingAttempts.indexOf(attempt);
            if (index >= 0) {
                awaitingAttempts.splice(index, 1);
            }
        }
    } catch (err) {
        const message = formatError(err);
        if (view.cancelled) {
            return { status: "cancelled" };
        }
        // 后端 failed 事件可能已经标记过失败；这里兜底处理主机密钥检查等前置阶段错误。
        if (views.has(view.info.id) && view.phase !== "failed") {
            markViewFailed(view, message);
        }
        setStatus(`连接失败：${message}`);
        return { status: "failed", message };
    }
}

form.addEventListener("submit", async (event) => {
    event.preventDefault();
    const profile = buildProfile();
    const password = fPassword.value;
    const passphrase = fPassphrase.value;
    let savedID: string | null = null;
    try {
        const saved = !skipSaveOnConnect && fSave.checked ? await ProfileService.Save(profile) : null;
        if (saved) {
            await refreshHosts();
            setStatus(`已保存主机 ${saved.name || saved.host}，正在发起连接 ...`);
        }
        savedID = saved ? saved.id : (skipSaveOnConnect ? editingID || null : null);
        if (savedID) {
            profile.id = savedID;
        }
    } catch (err) {
        // 保存主机等前置步骤失败时保留弹窗，方便修改后重试。
        showToast(formatError(err));
        setStatus(`保存主机失败：${formatError(err)}`);
        return;
    }
    // 关闭配置弹窗，连接进度与结果改在新建的标签页中展示。
    closeModal();
    const outcome = await performConnect(profile, savedID, password, passphrase);
    if (outcome.status === "connected" && savedID) {
        await persistCredential(savedID, password, passphrase);
    }
    // 口令材料用后立即清空，避免驻留 DOM。
    fPassword.value = "";
    fPassphrase.value = "";
    if (outcome.status === "failed" && isCredentialError(outcome.message)) {
        openHostModal(profile, true, true);
    }
});

fAuth.addEventListener("change", syncAuthFields);
hostSearch.addEventListener("input", () => renderHosts(profilesCache));
el<HTMLButtonElement>("btn-close-modal").addEventListener("click", closeModal);
el<HTMLButtonElement>("btn-save-only").addEventListener("click", () => void saveProfileOnly());
modal.addEventListener("click", (event) => {
    if (event.target === modal) {
        closeModal();
    }
});

// 点击空白处、右键其他区域、按 Esc 或窗口失焦时收起右键菜单。
document.addEventListener("click", (event) => {
    const target = event.target as Node | null;
    if (!contextMenu.contains(target)) {
        hideContextMenu();
    }
    if (!target || !menubar.contains(target)) {
        closeMenus();
    }
    if (!target || !newTabMenu.contains(target)) {
        closeNewTabMenu();
    }
});
document.addEventListener("contextmenu", (event) => {
    const target = event.target as HTMLElement | null;
    if (!target?.closest(".host-item") && !target?.closest(".tab")) {
        hideContextMenu();
    }
    closeMenus();
    closeNewTabMenu();
});
document.addEventListener("keydown", (event) => {
    if (event.key === "Escape") {
        hideContextMenu();
        closeMenus();
        closeNewTabMenu();
        if (!updateModal.classList.contains("hidden")) {
            closeUpdateModal();
        }
        if (!el<HTMLDivElement>("windterm-modal").classList.contains("hidden")) {
            closeWindTermModal();
        }
        if (!settingsModal.classList.contains("hidden")) {
            closeSettingsModal();
        }
        if (!infoModal.classList.contains("hidden")) {
            closeInfoModal();
        }
    }
});
window.addEventListener("blur", () => {
    hideContextMenu();
    closeMenus();
    closeNewTabMenu();
});

Events.On(EventNames.TerminalOutput, (event) => {
    const output = event.data as TerminalOutput;
    const view = views.get(output.sessionId);
    if (!view?.term) {
        return;
    }
    // 后端以 base64 传输原始字节，先还原为 Uint8Array 再统一分流，
    // 保证 ZMODEM 二进制流不被 UTF-8 解码破坏。
    handleTerminalBytes(view, base64ToBytes(output.data));
});

Events.On(EventNames.SessionState, (event) => {
    const info = event.data as SessionInfo;
    // 连接中标签页已被用户关闭：若后端仍连接成功，立即断开清理。
    if (dismissedSessions.has(info.id)) {
        if (info.state === "active") {
            void ConnectionService.Disconnect(info.id)
                .catch(() => undefined)
                .finally(() => {
                    dismissedSessions.delete(info.id);
                });
            return;
        }
        if (info.state === "failed" || info.state === "disconnected") {
            dismissedSessions.delete(info.id);
        }
        return;
    }
    const existing = views.get(info.id);
    if (existing) {
        if (info.state === "active") {
            if (existing.phase !== "active") {
                upgradeViewToTerminal(existing, info);
            } else {
                existing.info = info;
            }
            setStatus(info.kind === SessionKind.SessionKindLocal
                ? `本地终端 ${info.name} 已打开`
                : `会话 ${info.name} 已连接`);
            return;
        }
        if (info.state === "failed") {
            markViewFailed(existing, info.message ?? "连接失败");
            setStatus(`连接失败：${info.message ?? "连接失败"}`);
            return;
        }
        if (info.state === "disconnected") {
            showToast(`${info.name} 已断开`);
            removeSession(info.id);
            return;
        }
        setStatus(`会话 ${info.name} ${info.state}`);
        return;
    }
    // 尚无视图：尝试关联到前端发起连接时创建的占位标签页。
    if (info.state === "connecting" || info.state === "active" || info.state === "failed") {
        const attempt = findMatchingAttempt(info);
        if (attempt) {
            if (info.state === "connecting") {
                if (!attempt.view.cancelled) {
                    bindViewToSession(attempt, info);
                }
                return;
            }
            if (info.state === "active") {
                if (attempt.view.cancelled) {
                    void ConnectionService.Disconnect(info.id).catch(() => undefined);
                    return;
                }
                if (!attempt.bound) {
                    bindViewToSession(attempt, info);
                }
                if (attempt.view.phase !== "active") {
                    upgradeViewToTerminal(attempt.view, info);
                    setStatus(info.kind === SessionKind.SessionKindLocal
                        ? `本地终端 ${info.name} 已打开`
                        : `会话 ${info.name} 已连接`);
                }
                return;
            }
            // failed
            if (attempt.view.cancelled) {
                return;
            }
            if (!attempt.bound) {
                bindViewToSession(attempt, info);
            }
            markViewFailed(attempt.view, info.message ?? "连接失败");
            setStatus(`连接失败：${info.message ?? "连接失败"}`);
            return;
        }
    }
    if (info.state === "active") {
        // 本地终端、或非当前窗口发起的连接没有占位标签页，直接创建终端视图。
        if (!views.has(info.id)) {
            createSessionView(info);
        }
        setStatus(info.kind === SessionKind.SessionKindLocal
            ? `本地终端 ${info.name} 已打开`
            : `会话 ${info.name} 已连接`);
        return;
    }
    if (info.state === "failed") {
        showToast(`${info.name}: ${info.message ?? "连接失败"}`);
        setStatus("连接失败");
        return;
    }
    if (info.state === "disconnected") {
        showToast(`${info.name} 已断开`);
        return;
    }
    setStatus(`会话 ${info.name} ${info.state}`);
});

// ---------- 自动更新（仅使用 NSIS 安装包） ----------

let checkingUpdate = false;let installingUpdate = false;
let pendingUpdate: UpdateInfo | null = null;

function formatMegabytes(bytes: number): string {
    if (!Number.isFinite(bytes) || bytes <= 0) {
        return "";
    }
    return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

function setUpdateButtonsEnabled(enabled: boolean): void {
    btnUpdateInstall.disabled = !enabled;
    btnUpdateLater.disabled = !enabled;
    btnUpdateClose.disabled = !enabled;
}

function closeUpdateModal(): void {
    if (installingUpdate) {
        return;
    }
    if (pendingUpdate) {
        settingsStore.update({ skipUpdateVersion: pendingUpdate.latestVersion });
    }
    updateModal.classList.add("hidden");
}

function showUpdateModal(info: UpdateInfo): void {
    pendingUpdate = info;
    installingUpdate = false;
    updateTitle.textContent = "发现新版本";
    updateVersions.replaceChildren();

    const current = document.createElement("span");
    current.textContent = `当前 v${info.currentVersion}`;
    const arrow = document.createElement("span");
    arrow.textContent = "→";
    const latest = document.createElement("strong");
    latest.textContent = `最新 v${info.latestVersion}`;
    updateVersions.append(current, arrow, latest);

    const metaParts: string[] = [];
    const size = formatMegabytes(info.size ?? 0);
    if (size !== "") {
        metaParts.push(`安装包 ${size}`);
    }
    if (info.publishedAt) {
        metaParts.push(`发布于 ${info.publishedAt.slice(0, 10)}`);
    }
    if (metaParts.length > 0) {
        const meta = document.createElement("span");
        meta.textContent = `（${metaParts.join(" · ")}）`;
        updateVersions.appendChild(meta);
    }

    updateNotes.textContent = info.releaseNotes?.trim() || "该版本未提供更新说明。";
    updateProgressWrap.classList.add("hidden");
    updateProgressFill.style.width = "0%";
    updateProgressText.textContent = "";
    setUpdateButtonsEnabled(true);
    updateModal.classList.remove("hidden");
}

async function checkForUpdates(manual: boolean): Promise<void> {
    if (checkingUpdate || installingUpdate) {
        return;
    }
    checkingUpdate = true;
    if (manual) {
        setStatus("正在检查更新 ...");
    }
    try {
        const info = await UpdateService.Check();
        if (!info.available) {
            if (manual) {
                showToast(`当前已是最新版本 v${info.currentVersion}`);
                setStatus(`当前已是最新版本 v${info.currentVersion}`);
            }
            return;
        }
        // 自动检查时尊重用户上次选择的「稍后提醒」版本，手动检查始终提示。
        if (!manual && settingsStore.snapshot().skipUpdateVersion === info.latestVersion) {
            return;
        }
        showUpdateModal(info);
        setStatus(`发现新版本 v${info.latestVersion}`);
    } catch (err) {
        if (manual) {
            showToast(`检查更新失败：${formatError(err)}`);
            setStatus("检查更新失败");
        }
    } finally {
        checkingUpdate = false;
    }
}

async function startUpdateInstall(): Promise<void> {
    if (installingUpdate) {
        return;
    }
    installingUpdate = true;
    setUpdateButtonsEnabled(false);
    updateProgressWrap.classList.remove("hidden");
    updateProgressFill.style.width = "0%";
    updateProgressText.textContent = "正在准备下载安装包 ...";
    try {
        await UpdateService.InstallLatest();
    } catch (err) {
        installingUpdate = false;
        setUpdateButtonsEnabled(true);
        updateProgressText.textContent = `启动更新失败：${formatError(err)}`;
        showToast(`启动更新失败：${formatError(err)}`);
    }
}

function handleUpdateProgress(progress: UpdateProgress): void {
    switch (progress.stage) {
        case UpdateStage.UpdateStageError: {
            installingUpdate = false;
            setUpdateButtonsEnabled(true);
            const message = progress.message || "更新失败";
            updateProgressText.textContent = message;
            setStatus(`更新失败：${message}`);
            showToast(message);
            return;
        }
        case UpdateStage.UpdateStageDownloading: {
            const percent = Math.max(0, Math.min(100, progress.percent));
            updateProgressFill.style.width = `${percent}%`;
            const written = formatMegabytes(progress.written);
            const total = formatMegabytes(progress.total);
            updateProgressText.textContent = total === ""
                ? `正在下载安装包 ${percent}%`
                : `正在下载安装包 ${percent}%（${written} / ${total}）`;
            setStatus(`正在下载更新：${percent}%`);
            return;
        }
        case UpdateStage.UpdateStageVerifying: {
            updateProgressFill.style.width = "100%";
            updateProgressText.textContent = "下载完成，正在校验安装包 SHA256 ...";
            setStatus("正在校验更新安装包 ...");
            return;
        }
        case UpdateStage.UpdateStageInstalling: {
            updateProgressFill.style.width = "100%";
            updateProgressText.textContent = "正在安装更新，应用将自动退出并重新启动 ...";
            setStatus("正在安装更新 ...");
            return;
        }
        default:
            return;
    }
}

btnUpdateInstall.addEventListener("click", () => {
    void startUpdateInstall();
});
btnUpdateLater.addEventListener("click", closeUpdateModal);
btnUpdateClose.addEventListener("click", closeUpdateModal);
updateModal.addEventListener("click", (event) => {
    if (event.target === updateModal) {
        closeUpdateModal();
    }
});

// ---------- 顶部菜单栏 ----------

interface MenuEntry {
    label?: string;
    separator?: boolean;
    disabled?: boolean;
    checked?: boolean;
    swatch?: string;
    shortcut?: string;
    action?: () => void;
}

// ---------- WindTerm 导入向导 ----------

const WINDTERM_STATUS_LABELS: Record<string, string> = {
    imported: "已导入（含凭据）",
    needs_reauth: "已导入（需重录凭据）",
    decrypt_failed: "解密失败（会话已导入）",
    parse_failed: "解析失败",
    skipped: "已跳过",
};

let windTermResult: WindTermScanResult | null = null;
let windTermSelected = new Set<string>();

function appendWindTermBadge(parent: HTMLElement, text: string, warn = false): void {
    const badge = document.createElement("span");
    badge.className = warn ? "wt-badge warn" : "wt-badge";
    badge.textContent = text;
    parent.appendChild(badge);
}

function updateWindTermActionState(): void {
    const importBtn = el<HTMLButtonElement>("wt-import");
    const sessions = windTermResult?.sessions ?? [];
    importBtn.disabled = windTermResult === null || windTermSelected.size === 0;
    el<HTMLSpanElement>("wt-count").textContent = windTermResult
        ? `已选 ${windTermSelected.size} / ${sessions.length}`
        : "";
}

function renderWindTermSessions(): void {
    const list = el<HTMLDivElement>("wt-session-list");
    list.replaceChildren();
    const sessions = windTermResult?.sessions ?? [];
    if (sessions.length === 0) {
        const empty = document.createElement("div");
        empty.className = "hint-text";
        empty.textContent = "未找到可导入的会话";
        list.appendChild(empty);
        return;
    }
    for (const session of sessions) {
        const row = document.createElement("label");
        row.className = "wt-session-row";
        const checkbox = document.createElement("input");
        checkbox.type = "checkbox";
        checkbox.checked = windTermSelected.has(session.id);
        checkbox.addEventListener("change", () => {
            if (checkbox.checked) {
                windTermSelected.add(session.id);
            } else {
                windTermSelected.delete(session.id);
            }
            updateWindTermActionState();
        });
        const main = document.createElement("div");
        main.className = "wt-session-main";
        const name = document.createElement("div");
        name.className = "wt-session-name";
        name.textContent = session.name || session.host;
        const meta = document.createElement("div");
        meta.className = "wt-session-meta";
        const address = document.createElement("span");
        address.textContent = `${session.username || "?"}@${session.host}:${session.port}`;
        meta.appendChild(address);
        if (session.group) {
            appendWindTermBadge(meta, `分组 ${session.group}`);
        }
        if (session.identityFile) {
            appendWindTermBadge(meta, session.identityFileExists ? "私钥" : "私钥缺失", !session.identityFileExists);
        }
        if (session.hasAutoLogin) {
            appendWindTermBadge(meta, "已保存密码");
        }
        main.append(name, meta);
        row.append(checkbox, main);
        list.appendChild(row);
    }
}

function renderWindTermWarnings(warnings: string[]): void {
    const box = el<HTMLDivElement>("wt-warnings");
    box.replaceChildren();
    if (warnings.length === 0) {
        box.classList.add("hidden");
        return;
    }
    for (const warning of warnings) {
        const line = document.createElement("div");
        line.textContent = warning;
        box.appendChild(line);
    }
    box.classList.remove("hidden");
}

function resetWindTermModal(): void {
    windTermResult = null;
    windTermSelected = new Set<string>();
    el<HTMLInputElement>("wt-folder").value = "";
    el<HTMLInputElement>("wt-master").value = "";
    el<HTMLInputElement>("wt-read-passwords").checked = true;
    el<HTMLInputElement>("wt-overwrite").checked = false;
    el<HTMLDivElement>("wt-scan-info").textContent = "";
    el<HTMLDivElement>("wt-preview-step").classList.add("hidden");
    el<HTMLDivElement>("wt-options-step").classList.add("hidden");
    el<HTMLDivElement>("wt-report-step").classList.add("hidden");
    el<HTMLDivElement>("wt-loading").classList.add("hidden");
    el<HTMLDivElement>("wt-session-list").replaceChildren();
    el<HTMLDivElement>("wt-report-list").replaceChildren();
    el<HTMLDivElement>("wt-report-summary").replaceChildren();
    el<HTMLDivElement>("wt-report-heading").textContent = "";
    el<HTMLDivElement>("wt-warnings").classList.add("hidden");
    el<HTMLButtonElement>("wt-rescan").disabled = true;
    const importBtn = el<HTMLButtonElement>("wt-import");
    importBtn.classList.remove("hidden");
    importBtn.textContent = "开始导入";
    importBtn.disabled = true;
    const doneBtn = el<HTMLButtonElement>("wt-done");
    doneBtn.classList.add("hidden");
    doneBtn.disabled = false;
    el<HTMLButtonElement>("wt-cancel").classList.remove("hidden");
    el<HTMLButtonElement>("wt-cancel").disabled = false;
    el<HTMLButtonElement>("wt-choose").disabled = false;
    el<HTMLButtonElement>("btn-close-windterm").disabled = false;
    el<HTMLSpanElement>("wt-status").textContent = "请选择 WindTerm 数据目录";
}

function openWindTermModal(): void {
    resetWindTermModal();
    el<HTMLDivElement>("windterm-modal").classList.remove("hidden");
}

function closeWindTermModal(): void {
    // 解密与导入尚未完成时忽略关闭请求，避免后台仍在写入却提前清空界面状态。
    if (!el<HTMLDivElement>("wt-loading").classList.contains("hidden")) {
        return;
    }
    // 无论是否导入成功，关闭时都清空主密码输入框，避免凭据驻留 DOM。
    el<HTMLInputElement>("wt-master").value = "";
    el<HTMLDivElement>("windterm-modal").classList.add("hidden");
}

function applyWindTermPasswordInputs(): void {
    const result = windTermResult;
    const hasFingerprint = result !== null && result.hasFingerprint;
    const readPasswords = el<HTMLInputElement>("wt-read-passwords");
    const masterInput = el<HTMLInputElement>("wt-master");
    readPasswords.disabled = !hasFingerprint;
    if (!hasFingerprint) {
        readPasswords.checked = false;
    }
    masterInput.disabled = !hasFingerprint || !readPasswords.checked;
    if (masterInput.disabled) {
        masterInput.value = "";
    }
}

function renderWindTermPreview(result: WindTermScanResult): void {
    const sessions = result.sessions ?? [];
    el<HTMLDivElement>("wt-scan-info").textContent =
        `会话文件：${result.sessionsFile}` +
        (result.configFile ? `；配置文件：${result.configFile}` : "；未找到 user.config") +
        (result.hasFingerprint ? "" : "（缺少指纹，无法解密已保存密码）");
    el<HTMLDivElement>("wt-preview-step").classList.remove("hidden");
    el<HTMLDivElement>("wt-options-step").classList.remove("hidden");
    el<HTMLDivElement>("wt-report-step").classList.add("hidden");
    renderWindTermSessions();
    renderWindTermWarnings(result.warnings ?? []);
    applyWindTermPasswordInputs();
    updateWindTermActionState();
    el<HTMLSpanElement>("wt-status").textContent =
        sessions.length === 0 ? "该目录下没有可导入的会话" : `发现 ${sessions.length} 个会话`;
}

async function scanWindTermFolder(folder: string): Promise<void> {
    el<HTMLSpanElement>("wt-status").textContent = "正在扫描 ...";
    try {
        const result = await WindTermService.Scan(folder);
        windTermResult = result;
        windTermSelected = new Set((result.sessions ?? []).map((session) => session.id));
        el<HTMLInputElement>("wt-folder").value = result.folder || folder;
        el<HTMLButtonElement>("wt-rescan").disabled = false;
        renderWindTermPreview(result);
    } catch (err) {
        windTermResult = null;
        windTermSelected = new Set<string>();
        el<HTMLSpanElement>("wt-status").textContent = "扫描失败";
        updateWindTermActionState();
        showToast(formatError(err));
    }
}

async function chooseWindTermFolder(): Promise<void> {
    try {
        const folder = await WindTermService.ChooseFolder();
        if (!folder) {
            return;
        }
        el<HTMLInputElement>("wt-folder").value = folder;
        el<HTMLButtonElement>("wt-rescan").disabled = false;
        await scanWindTermFolder(folder);
    } catch (err) {
        showToast(formatError(err));
    }
}

function appendWindTermSummaryChip(text: string, kind = ""): void {
    const chip = document.createElement("span");
    chip.className = kind === "" ? "wt-summary-chip" : `wt-summary-chip ${kind}`;
    chip.textContent = text;
    el<HTMLDivElement>("wt-report-summary").appendChild(chip);
}

function renderWindTermReport(report: WindTermImportReport): void {
    el<HTMLDivElement>("wt-loading").classList.add("hidden");
    el<HTMLDivElement>("wt-preview-step").classList.add("hidden");
    el<HTMLDivElement>("wt-options-step").classList.add("hidden");
    el<HTMLDivElement>("wt-report-step").classList.remove("hidden");
    el<HTMLButtonElement>("wt-import").classList.add("hidden");
    el<HTMLButtonElement>("wt-cancel").classList.add("hidden");
    const doneBtn = el<HTMLButtonElement>("wt-done");
    doneBtn.classList.remove("hidden");
    doneBtn.disabled = false;
    el<HTMLButtonElement>("btn-close-windterm").disabled = false;
    el<HTMLSpanElement>("wt-status").textContent = "全部会话已处理完成";

    const items = report.items ?? [];
    el<HTMLDivElement>("wt-report-heading").textContent = `导入完成：共处理 ${items.length} 条会话`;
    const summary = el<HTMLDivElement>("wt-report-summary");
    summary.replaceChildren();
    appendWindTermSummaryChip(`导入成功 ${report.imported}`);
    appendWindTermSummaryChip(`需重录凭据 ${report.needsReauth}`, "needs");
    appendWindTermSummaryChip(`已跳过 ${report.skipped}`);
    appendWindTermSummaryChip(`解密失败 ${report.decryptFailed}`, "fail");
    appendWindTermSummaryChip(`解析失败 ${report.parseFailed}`, "fail");

    const list = el<HTMLDivElement>("wt-report-list");
    list.replaceChildren();
    for (const item of items) {
        const row = document.createElement("div");
        row.className = "wt-session-row";
        row.style.cursor = "default";
        const main = document.createElement("div");
        main.className = "wt-session-main";
        const name = document.createElement("div");
        name.className = "wt-session-name";
        name.textContent = item.name || item.sessionId;
        const meta = document.createElement("div");
        meta.className = "wt-session-meta";
        const status = String(item.status);
        if (item.address) {
            const address = document.createElement("span");
            address.textContent = item.address;
            meta.appendChild(address);
        }
        const badge = document.createElement("span");
        badge.className = `wt-badge wt-status-${status}`;
        badge.textContent = WINDTERM_STATUS_LABELS[status] ?? status;
        meta.appendChild(badge);
        main.append(name, meta);
        if (item.message) {
            const message = document.createElement("div");
            message.className = "hint-text";
            message.textContent = item.message;
            main.appendChild(message);
        }
        row.appendChild(main);
        list.appendChild(row);
    }
}

// setWindTermBusy 在导入进行期间锁定目录选择与弹窗关闭操作，避免后端尚未完成时中途关闭。
function setWindTermBusy(busy: boolean): void {
    for (const id of ["wt-choose", "wt-rescan", "wt-cancel", "btn-close-windterm"]) {
        el<HTMLButtonElement>(id).disabled = busy;
    }
    if (!busy) {
        el<HTMLButtonElement>("wt-rescan").disabled = windTermResult === null;
    }
}

async function runWindTermImport(): Promise<void> {
    const result = windTermResult;
    if (!result || windTermSelected.size === 0) {
        showToast("请先选择至少一个会话");
        return;
    }
    const masterInput = el<HTMLInputElement>("wt-master");
    const readPasswords = el<HTMLInputElement>("wt-read-passwords").checked;
    const options: WindTermImportOptions = {
        folder: result.folder,
        sessionIds: Array.from(windTermSelected),
        masterPassword: readPasswords ? masterInput.value : "",
        readPasswords,
        overwrite: el<HTMLInputElement>("wt-overwrite").checked,
    };
    const importBtn = el<HTMLButtonElement>("wt-import");
    importBtn.disabled = true;
    importBtn.textContent = "正在导入...";
    setWindTermBusy(true);
    // 先收起选择区并显示加载态，等后端完成全部会话的读取、解密与写入后一次性展示报告。
    el<HTMLDivElement>("wt-preview-step").classList.add("hidden");
    el<HTMLDivElement>("wt-options-step").classList.add("hidden");
    el<HTMLDivElement>("wt-report-step").classList.add("hidden");
    el<HTMLDivElement>("wt-loading").classList.remove("hidden");
    el<HTMLSpanElement>("wt-status").textContent = `正在处理 ${windTermSelected.size} 个会话，请稍候 ...`;
    try {
        const report = await WindTermService.Import(options);
        masterInput.value = "";
        el<HTMLDivElement>("wt-loading").classList.add("hidden");
        importBtn.textContent = "开始导入";
        setWindTermBusy(false);
        renderWindTermReport(report);
        await refreshHosts();
        setStatus(
            `WindTerm 导入完成：成功 ${report.imported}，需重录 ${report.needsReauth}，` +
            `跳过 ${report.skipped}，解密失败 ${report.decryptFailed}，解析失败 ${report.parseFailed}`,
        );
    } catch (err) {
        el<HTMLDivElement>("wt-loading").classList.add("hidden");
        el<HTMLDivElement>("wt-preview-step").classList.remove("hidden");
        el<HTMLDivElement>("wt-options-step").classList.remove("hidden");
        importBtn.textContent = "开始导入";
        setWindTermBusy(false);
        importBtn.disabled = windTermSelected.size === 0;
        el<HTMLSpanElement>("wt-status").textContent = "导入失败";
        showToast(formatError(err));
    }
}

function initWindTermWizard(): void {
    el<HTMLButtonElement>("wt-choose").addEventListener("click", () => { void chooseWindTermFolder(); });
    el<HTMLButtonElement>("wt-rescan").addEventListener("click", () => {
        const folder = el<HTMLInputElement>("wt-folder").value.trim();
        if (folder !== "") {
            void scanWindTermFolder(folder);
        }
    });
    el<HTMLButtonElement>("wt-select-all").addEventListener("click", () => {
        windTermSelected = new Set((windTermResult?.sessions ?? []).map((session) => session.id));
        renderWindTermSessions();
        updateWindTermActionState();
    });
    el<HTMLButtonElement>("wt-select-none").addEventListener("click", () => {
        windTermSelected = new Set<string>();
        renderWindTermSessions();
        updateWindTermActionState();
    });
    el<HTMLInputElement>("wt-read-passwords").addEventListener("change", applyWindTermPasswordInputs);
    el<HTMLInputElement>("wt-overwrite").addEventListener("change", () => {
        el<HTMLSpanElement>("wt-status").textContent = el<HTMLInputElement>("wt-overwrite").checked
            ? "将覆盖已存在的同分组同地址主机配置"
            : "";
    });
    el<HTMLButtonElement>("wt-import").addEventListener("click", () => { void runWindTermImport(); });
    el<HTMLButtonElement>("wt-cancel").addEventListener("click", closeWindTermModal);
    el<HTMLButtonElement>("wt-done").addEventListener("click", closeWindTermModal);
    el<HTMLButtonElement>("btn-close-windterm").addEventListener("click", closeWindTermModal);
    el<HTMLDivElement>("windterm-modal").addEventListener("click", (event) => {
        if (event.target === el<HTMLDivElement>("windterm-modal")) {
            closeWindTermModal();
        }
    });
}

// ---------- 无边框窗口控制（窗口拖拽已禁用，仅保留控制按钮与双击最大化） ----------

async function syncWindowMaximiseState(): Promise<void> {
    const btn = el<HTMLButtonElement>("btn-win-max");
    try {
        const maximised = await Window.IsMaximised();
        btn.textContent = maximised ? "❐" : "□";
        btn.title = maximised ? "还原" : "最大化";
        btn.setAttribute("aria-label", btn.title);
    } catch {
        // 非 Wails 环境（如浏览器调试）忽略窗口状态查询失败。
    }
}

function initWindowControls(): void {
    el<HTMLButtonElement>("btn-win-min").addEventListener("click", () => {
        void Window.Minimise().catch((err: unknown) => showToast(formatError(err)));
    });
    el<HTMLButtonElement>("btn-win-max").addEventListener("click", () => {
        void Window.ToggleMaximise().then(syncWindowMaximiseState).catch((err: unknown) => showToast(formatError(err)));
    });
    el<HTMLButtonElement>("btn-win-close").addEventListener("click", () => {
        void Window.Close().catch((err: unknown) => showToast(formatError(err)));
    });
    // 标题栏空白区域双击切换最大化，按钮等交互控件上不触发。
    el<HTMLElement>("menubar").addEventListener("dblclick", (event) => {
        const target = event.target as HTMLElement | null;
        if (target?.closest("button")) {
            return;
        }
        void Window.ToggleMaximise().then(syncWindowMaximiseState).catch((err: unknown) => showToast(formatError(err)));
    });
    window.addEventListener("resize", () => { void syncWindowMaximiseState(); });
    void syncWindowMaximiseState();
}

// ---------- 菜单栏 ----------

interface MenuDefinition {
    id: string;
    label: string;
    entries: () => MenuEntry[];
}

let openMenuID: string | null = null;

function closeMenus(): void {
    openMenuID = null;
    for (const root of menuRoots.querySelectorAll(".menu-root")) {
        root.classList.remove("open");
        root.querySelector(".menu-dropdown")?.classList.add("hidden");
        root.querySelector(".menu-trigger")?.setAttribute("aria-expanded", "false");
    }
}

function renderMenuEntries(dropdown: HTMLDivElement, entries: MenuEntry[]): void {
    dropdown.replaceChildren();
    for (const entry of entries) {
        if (entry.separator) {
            const sep = document.createElement("div");
            sep.className = "menu-sep";
            dropdown.appendChild(sep);
            continue;
        }
        const item = document.createElement("button");
        item.type = "button";
        item.className = "menu-item";
        item.setAttribute("role", "menuitem");
        item.disabled = entry.disabled === true;
        if (entry.checked !== undefined) {
            const check = document.createElement("span");
            check.className = "menu-check";
            check.textContent = entry.checked ? "✓" : "";
            item.appendChild(check);
        }
        if (entry.swatch) {
            const swatch = document.createElement("span");
            swatch.className = "menu-swatch";
            swatch.style.background = entry.swatch;
            item.appendChild(swatch);
        }
        const label = document.createElement("span");
        label.className = "menu-label";
        label.textContent = entry.label ?? "";
        item.appendChild(label);
        if (entry.shortcut) {
            const shortcut = document.createElement("span");
            shortcut.className = "menu-shortcut";
            shortcut.textContent = entry.shortcut;
            item.appendChild(shortcut);
        }
        item.addEventListener("click", (event) => {
            event.stopPropagation();
            if (item.disabled) {
                return;
            }
            closeMenus();
            closeNewTabMenu();
            entry.action?.();
        });
        dropdown.appendChild(item);
    }
}

function disconnectActiveSession(): void {
    if (activeID === null) {
        return;
    }
    const view = views.get(activeID);
    if (!view) {
        return;
    }
    // 失败或连接中的标签页没有可断开的活跃会话，直接关闭标签页。
    if (view.phase !== "active") {
        closeSessionTab(view);
        return;
    }
    void ConnectionService.Disconnect(activeID).catch((err: unknown) => showToast(formatError(err)));
}

// ---------- 操作说明 / 关于弹窗 ----------

function createInfoSection(title: string, items: string[]): HTMLDivElement {
    const section = document.createElement("div");
    section.className = "info-section";
    const heading = document.createElement("div");
    heading.className = "section-title";
    heading.textContent = title;
    const list = document.createElement("ul");
    list.className = "info-list";
    for (const item of items) {
        const li = document.createElement("li");
        li.textContent = item;
        list.appendChild(li);
    }
    section.append(heading, list);
    return section;
}

function openInfoModal(title: string, subtitle: string, content: HTMLElement[]): void {
    infoTitle.textContent = title;
    infoSubtitle.textContent = subtitle;
    infoSubtitle.classList.toggle("hidden", subtitle === "");
    infoBody.replaceChildren(...content);
    infoModal.classList.remove("hidden");
}

function closeInfoModal(): void {
    infoModal.classList.add("hidden");
}

function openHelpModal(): void {
    openInfoModal("操作说明", "常用操作与界面提示", [
        createInfoSection("主机与会话", [
            "双击左侧已保存的主机即可发起连接；右键主机可连接、编辑或删除。同一主机可以同时打开多个独立会话。",
            "点击标签栏「+」或「文件」菜单可以新建 SSH 连接、打开本地终端或从 WindTerm 导入。",
            "连接进度和失败原因显示在标签页内；连接失败后可点「重试」「编辑主机」或「关闭」。",
            "右击标签页可「复制会话」（按相同主机配置再开一个连接）或「关闭标签页」。",
            "首次连接未知主机会弹窗显示 SHA256 指纹，确认后写入本机 known_hosts；主机密钥发生变化时会拒绝连接。",
        ]),
        createInfoSection("界面与终端", [
            "顶部菜单可切换 8 套终端主题、收起/展开侧栏、恢复默认侧栏宽度；拖动侧栏右缘可调整宽度。",
            "「文件 → 设置」可调整终端字号、回滚缓冲区行数与光标闪烁，修改后立即作用于已打开的终端。",
            "终端内搜索：Ctrl+Shift+F（macOS 也可用 ⌘F）打开搜索栏，支持区分大小写、正则、上一个/下一个与全部匹配高亮；Esc 关闭。",
            "本地终端支持 PowerShell、命令提示符（macOS / Linux 为系统 Shell），与 SSH 会话共用标签页和主题。",
            "「视图 → SFTP 文件传输」在右侧打开文件面板：浏览目录、上传下载、新建文件夹、重命名与删除（仅支持删除空目录）；面板跟随当前激活的 SSH 会话。",
            "文件传输：远端执行 rz 上传、sz 下载时，会弹出系统文件对话框完成 ZMODEM 传输。",
        ]),
        createInfoSection("数据与迁移", [
            "「文件 → 从 WindTerm 导入」可批量迁移会话、分组与已保存密码。",
            "主机配置、known_hosts 与凭据保险库保存在本机独立数据目录；口令经 AES-256-GCM 加密，数据密钥保存在系统钥匙串。",
            "「帮助 → 检查更新」通过 GitHub Releases 检查新版本（目前仅 Windows 支持应用内更新）。",
        ]),
    ]);
}

function initInfoModal(): void {
    el<HTMLButtonElement>("btn-close-info").addEventListener("click", closeInfoModal);
    el<HTMLButtonElement>("btn-info-ok").addEventListener("click", closeInfoModal);
    infoModal.addEventListener("click", (event) => {
        if (event.target === infoModal) {
            closeInfoModal();
        }
    });
}

async function showAboutDialog(): Promise<void> {
    let version = "";
    try {
        version = await UpdateService.CurrentVersion();
    } catch {
        version = "";
    }
    const brand = document.createElement("div");
    brand.className = "about-brand";
    const mark = document.createElement("div");
    mark.className = "about-mark";
    mark.textContent = ">_";
    const meta = document.createElement("div");
    meta.className = "about-meta";
    const name = document.createElement("div");
    name.className = "about-name";
    name.textContent = "Cove";
    const tagline = document.createElement("div");
    tagline.className = "about-tagline";
    tagline.textContent = "轻量 SSH 与本地终端客户端";
    meta.append(name, tagline);
    brand.append(mark, meta);

    const facts = document.createElement("div");
    facts.className = "about-facts";
    const rows: [string, string][] = [
        ["版本", version || "未知"],
        ["界面", "Wails v3 · xterm.js"],
        ["仓库", "https://github.com/juper-ur/Cove"],
        ["数据", "主机配置与凭据只保存在本机；口令经 AES-256-GCM 加密，数据密钥保存在系统钥匙串"],
    ];
    for (const [label, value] of rows) {
        const row = document.createElement("div");
        row.className = "about-fact";
        const key = document.createElement("span");
        key.className = "about-fact-label";
        key.textContent = label;
        const text = document.createElement("span");
        text.className = "about-fact-value";
        text.textContent = value;
        row.append(key, text);
        facts.appendChild(row);
    }
    openInfoModal("关于 Cove", "", [brand, facts]);
}

const MENU_DEFINITIONS: MenuDefinition[] = [
    {
        id: "file",
        label: "文件",
        entries: () => [
            ...newSessionEntries(),
            { separator: true },
            { label: "从 WindTerm 导入...", action: openWindTermModal },
            { label: "设置...", action: openSettingsModal },
            {
                label: "隐藏到托盘",
                action: () => {
                    void WindowService.HideMainWindow().catch((err: unknown) => showToast(formatError(err)));
                },
            },
            { separator: true },
            {
                label: "退出",
                shortcut: QUIT_SHORTCUT_LABEL,
                action: () => {
                    void WindowService.Quit().catch((err: unknown) => showToast(formatError(err)));
                },
            },
        ],
    },
    {
        id: "session",
        label: "会话",
        entries: () => [
            { label: "断开当前会话", disabled: activeID === null, action: disconnectActiveSession },
            {
                label: "断开全部会话",
                disabled: views.size === 0,
                action: disconnectAllSessions,
            },
        ],
    },
    {
        id: "view",
        label: "视图",
        entries: () => [
            {
                label: appRoot.classList.contains("sidebar-collapsed") ? "展开侧栏" : "收起侧栏",
                action: () => setSidebarCollapsed(!appRoot.classList.contains("sidebar-collapsed"), true),
            },
            { label: "恢复默认侧栏宽度", action: () => applySidebarWidth(SIDEBAR_DEFAULT, true) },
            { separator: true },
            {
                label: "查找终端内容...",
                shortcut: SEARCH_SHORTCUT_LABEL,
                disabled: !activeTerminalView(),
                action: openTerminalSearch,
            },
            { separator: true },
            {
                label: "SFTP 文件传输",
                checked: sftpPanel?.isOpen() ?? false,
                action: () => sftpPanel?.toggle(),
            },
        ],
    },
    {
        id: "theme",
        label: "终端主题",
        entries: () => THEMES.map((preset) => ({
            label: preset.name,
            checked: preset.id === activeThemeId,
            swatch: preset.terminal.background ?? "#000000",
            action: () => applyTheme(preset.id, true),
        })),
    },
    {
        id: "help",
        label: "帮助",
        entries: () => [
            { label: "检查更新", action: () => { void checkForUpdates(true); } },
            { separator: true },
            {
                label: "操作说明",
                action: openHelpModal,
            },
            { label: "关于 Cove", action: () => { void showAboutDialog(); } },
        ],
    },
];

function openMenu(def: MenuDefinition, root: HTMLDivElement, trigger: HTMLButtonElement, dropdown: HTMLDivElement): void {
    closeMenus();
    closeNewTabMenu();
    openMenuID = def.id;
    renderMenuEntries(dropdown, def.entries());
    root.classList.add("open");
    dropdown.classList.remove("hidden");
    trigger.setAttribute("aria-expanded", "true");
}

function initMenubar(): void {
    for (const def of MENU_DEFINITIONS) {
        const root = document.createElement("div");
        root.className = "menu-root";
        const trigger = document.createElement("button");
        trigger.type = "button";
        trigger.className = "menu-trigger";
        trigger.textContent = def.label;
        trigger.setAttribute("aria-haspopup", "true");
        trigger.setAttribute("aria-expanded", "false");
        const dropdown = document.createElement("div");
        dropdown.className = "menu-dropdown hidden";
        dropdown.setAttribute("role", "menu");
        trigger.addEventListener("click", (event) => {
            event.stopPropagation();
            if (openMenuID === def.id) {
                closeMenus();
            } else {
                openMenu(def, root, trigger, dropdown);
            }
        });
        // 菜单已展开时，鼠标滑到其他顶级菜单自动切换，符合桌面菜单习惯。
        trigger.addEventListener("mouseenter", () => {
            if (openMenuID !== null && openMenuID !== def.id) {
                openMenu(def, root, trigger, dropdown);
            }
        });
        root.append(trigger, dropdown);
        menuRoots.appendChild(root);
    }
}

Events.On(EventNames.UpdateProgress, (event) => {
    handleUpdateProgress(event.data as UpdateProgress);
});

sftpPanel = new SFTPPanel({
    getActiveSession: () => {
        if (activeID === null) {
            return null;
        }
        const view = views.get(activeID);
        if (!view || view.phase !== "active") {
            return null;
        }
        return { id: view.info.id, kind: view.info.kind, name: view.info.name };
    },
    showToast,
    setStatus,
});

async function bootstrapApplication(): Promise<void> {
    const settings = await settingsStore.load();
    terminalSettings = {
        fontSize: settings.fontSize,
        scrollback: settings.scrollback,
        cursorBlink: settings.cursorBlink,
    };
    applyTheme(settings.theme || DEFAULT_THEME_ID, false);
    initSidebarResize(settings.sidebarWidth, settings.sidebarCollapsed);
    setStatus("就绪");
    // 启动后延迟自动检查更新，避免与首屏初始化、SSH 连接抢占资源。
    setTimeout(() => {
        void checkForUpdates(false);
    }, 3000);
}

initMenubar();
initWindowControls();
initWindTermWizard();
initSettingsModal();
initTerminalSearch();
initInfoModal();
initNewTabButton();
void refreshHosts();
void loadLocalShells();
void bootstrapApplication();
