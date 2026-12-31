import * as SettingsService from "../bindings/github.com/juper-ur/Cove/internal/service/settingsservice.js";
import type { AppSettings } from "../bindings/github.com/juper-ur/Cove/internal/domain/models.js";

const DEFAULT_SETTINGS: AppSettings = {
    theme: "midnight",
    fontSize: 14,
    scrollback: 5000,
    cursorBlink: true,
    sidebarWidth: 240,
    sidebarCollapsed: false,
    skipUpdateVersion: "",
};

// 旧版保存在 WebView localStorage 中的键；首次加载时迁移到 settings.json 并清理。
const LEGACY_KEYS: Record<string, readonly string[]> = {
    theme: ["cove.theme", "ssh-terminal.theme"],
    settings: ["cove.settings", "ssh-terminal.settings"],
    sidebarWidth: ["cove.sidebar-width", "ssh-terminal.sidebar-width"],
    sidebarCollapsed: ["cove.sidebar-collapsed", "ssh-terminal.sidebar-collapsed"],
    skipUpdate: ["cove.skip-update", "ssh-terminal.skip-update"],
};

function readLegacyValue(names: readonly string[]): string | null {
    for (const name of names) {
        const value = localStorage.getItem(name);
        if (value !== null) {
            return value;
        }
    }
    return null;
}

function removeLegacyValues(): void {
    for (const names of Object.values(LEGACY_KEYS)) {
        for (const name of names) {
            localStorage.removeItem(name);
        }
    }
}

function clampNumber(value: unknown, min: number, max: number, fallback: number): number {
    const parsed = Number(value);
    if (!Number.isFinite(parsed)) {
        return fallback;
    }
    return Math.min(max, Math.max(min, Math.round(parsed)));
}

function mergeLegacyValues(base: AppSettings): { settings: AppSettings; found: boolean } {
    const settings: AppSettings = { ...base };
    let found = false;

    const theme = readLegacyValue(LEGACY_KEYS.theme);
    if (theme !== null && theme !== "") {
        settings.theme = theme;
        found = true;
    }

    const rawTerminal = readLegacyValue(LEGACY_KEYS.settings);
    if (rawTerminal !== null) {
        found = true;
        try {
            const parsed = JSON.parse(rawTerminal) as Partial<AppSettings>;
            settings.fontSize = clampNumber(parsed.fontSize, 10, 24, settings.fontSize);
            settings.scrollback = clampNumber(parsed.scrollback, 1000, 50000, settings.scrollback);
            if (typeof parsed.cursorBlink === "boolean") {
                settings.cursorBlink = parsed.cursorBlink;
            }
        } catch {
            // 旧值损坏时忽略，保留 settings.json 或默认值。
        }
    }

    const width = readLegacyValue(LEGACY_KEYS.sidebarWidth);
    if (width !== null) {
        settings.sidebarWidth = clampNumber(width, 168, 1000, settings.sidebarWidth);
        found = true;
    }
    const collapsed = readLegacyValue(LEGACY_KEYS.sidebarCollapsed);
    if (collapsed !== null) {
        settings.sidebarCollapsed = collapsed === "1";
        found = true;
    }
    const skipUpdate = readLegacyValue(LEGACY_KEYS.skipUpdate);
    if (skipUpdate !== null && skipUpdate !== "") {
        settings.skipUpdateVersion = skipUpdate;
        found = true;
    }
    return { settings, found };
}

// 界面偏好设置的单一入口：内存缓存 + 异步防抖写入配置目录 settings.json。
export class SettingsStore {
    private current: AppSettings = { ...DEFAULT_SETTINGS };
    private saving = false;
    private dirty = false;

    /** 从后端加载设置；若检测到旧版 localStorage 数据，先迁移并清理旧键。 */
    async load(): Promise<AppSettings> {
        let loaded: AppSettings = { ...DEFAULT_SETTINGS };
        try {
            const remote = await SettingsService.Get();
            if (remote) {
                loaded = { ...DEFAULT_SETTINGS, ...remote };
            }
        } catch {
            // 读取失败时退回默认值，不影响应用其他功能。
        }

        const legacy = mergeLegacyValues(loaded);
        if (legacy.found) {
            try {
                const saved = await SettingsService.Save(legacy.settings);
                this.current = saved ? { ...DEFAULT_SETTINGS, ...saved } : legacy.settings;
                removeLegacyValues();
                return { ...this.current };
            } catch {
                // 保存失败时保留旧键，下次启动继续尝试迁移。
                this.current = legacy.settings;
                return { ...this.current };
            }
        }

        this.current = loaded;
        return { ...this.current };
    }

    snapshot(): AppSettings {
        return { ...this.current };
    }

    update(patch: Partial<AppSettings>): void {
        this.current = { ...this.current, ...patch };
        this.dirty = true;
        // 立即触发保存；进行中的写入完成后若期间又有修改会自动补写最新值。
        void this.flush();
    }

    private async flush(): Promise<void> {
        if (!this.dirty || this.saving) {
            return;
        }
        this.saving = true;
        const payload = { ...this.current };
        this.dirty = false;
        try {
            const saved = await SettingsService.Save(payload);
            if (saved) {
                this.current = { ...DEFAULT_SETTINGS, ...saved };
            }
        } catch {
            // 写入失败时保留内存设置，下次修改会再次尝试落盘。
        } finally {
            this.saving = false;
            if (this.dirty) {
                void this.flush();
            }
        }
    }
}
