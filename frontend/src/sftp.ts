import * as SFTPFileService from "../bindings/github.com/juper-ur/Cove/internal/service/sftpfileservice.js";
import { SessionKind, type SFTPEntry } from "../bindings/github.com/juper-ur/Cove/internal/domain/models.js";

export interface SFTPActiveSession {
    id: string;
    kind?: SessionKind | string;
    name: string;
}

export interface SFTPPanelDeps {
    getActiveSession(): SFTPActiveSession | null;
    showToast(message: string): void;
    setStatus(text: string): void;
}

interface PromptOptions {
    title: string;
    subtitle: string;
    initial: string;
    okLabel?: string;
}

function formatError(err: unknown): string {
    if (err instanceof Error) {
        const message = err.message.trim();
        return message === "" ? (err.name || "未知错误") : message;
    }
    return typeof err === "string" ? err : String(err);
}

function normalizeRemotePath(input: string): string {
    const raw = input.trim();
    if (raw === "") {
        return "";
    }
    const parts: string[] = [];
    for (const seg of raw.split("/")) {
        if (seg === "" || seg === ".") {
            continue;
        }
        if (seg === "..") {
            parts.pop();
            continue;
        }
        parts.push(seg);
    }
    return `/${parts.join("/")}`;
}

function joinRemotePath(dir: string, name: string): string {
    const base = dir === "/" ? "" : dir.replace(/\/+$/, "");
    return `${base}/${name}`;
}

function parentRemotePath(remotePath: string): string {
    const clean = normalizeRemotePath(remotePath);
    if (clean === "/" || clean === "") {
        return "/";
    }
    const idx = clean.lastIndexOf("/");
    return idx <= 0 ? "/" : clean.slice(0, idx);
}

function validateEntryName(name: string): string | null {
    if (name.trim() === "") {
        return "名称不能为空";
    }
    if (name === "." || name === "..") {
        return "名称不能为 . 或 ..";
    }
    if (/[/\\]/.test(name) || name.includes("\x00")) {
        return "名称不能包含路径分隔符";
    }
    return null;
}

function formatSize(bytes: number): string {
    if (!Number.isFinite(bytes) || bytes < 0) {
        return "";
    }
    if (bytes < 1024) {
        return `${bytes} B`;
    }
    const units = ["KB", "MB", "GB", "TB"];
    let value = bytes / 1024;
    let index = 0;
    while (value >= 1024 && index < units.length - 1) {
        value /= 1024;
        index++;
    }
    return `${value.toFixed(value >= 10 ? 0 : 1)} ${units[index]}`;
}

function formatTime(value?: string): string {
    if (!value) {
        return "";
    }
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) {
        return "";
    }
    const pad = (n: number): string => String(n).padStart(2, "0");
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

// SFTP 文件面板：依附当前激活的 SSH 会话，提供目录浏览、上传、下载、新建/重命名/删除。
export class SFTPPanel {
    private readonly deps: SFTPPanelDeps;
    private readonly panel: HTMLElement;
    private readonly listEl: HTMLDivElement;
    private readonly pathInput: HTMLInputElement;
    private readonly messageEl: HTMLDivElement;
    private readonly summaryEl: HTMLSpanElement;
    private readonly refreshBtn: HTMLButtonElement;
    private readonly upBtn: HTMLButtonElement;
    private readonly uploadBtn: HTMLButtonElement;
    private readonly mkdirBtn: HTMLButtonElement;

    private readonly promptModal: HTMLDivElement;
    private readonly promptTitle: HTMLHeadingElement;
    private readonly promptSub: HTMLParagraphElement;
    private readonly promptInput: HTMLInputElement;
    private readonly promptError: HTMLParagraphElement;
    private promptResolver: ((value: string | null) => void) | null = null;

    private readonly confirmModal: HTMLDivElement;
    private readonly confirmTitle: HTMLHeadingElement;
    private readonly confirmSub: HTMLParagraphElement;
    private readonly confirmText: HTMLParagraphElement;
    private readonly confirmOk: HTMLButtonElement;
    private confirmResolver: ((value: boolean) => void) | null = null;

    private visible = false;
    private sessionId = "";
    private currentPath = "";
    private loadSeq = 0;
    private working = false;

    constructor(deps: SFTPPanelDeps) {
        this.deps = deps;
        this.panel = this.requireEl<HTMLElement>("sftp-panel");
        this.listEl = this.requireEl<HTMLDivElement>("sftp-list");
        this.pathInput = this.requireEl<HTMLInputElement>("sftp-path");
        this.messageEl = this.requireEl<HTMLDivElement>("sftp-message");
        this.summaryEl = this.requireEl<HTMLSpanElement>("sftp-summary");
        this.refreshBtn = this.requireEl<HTMLButtonElement>("sftp-refresh");
        this.upBtn = this.requireEl<HTMLButtonElement>("sftp-up");
        this.uploadBtn = this.requireEl<HTMLButtonElement>("sftp-upload");
        this.mkdirBtn = this.requireEl<HTMLButtonElement>("sftp-mkdir");

        this.promptModal = this.requireEl<HTMLDivElement>("sftp-prompt-modal");
        this.promptTitle = this.requireEl<HTMLHeadingElement>("sftp-prompt-title");
        this.promptSub = this.requireEl<HTMLParagraphElement>("sftp-prompt-sub");
        this.promptInput = this.requireEl<HTMLInputElement>("sftp-prompt-input");
        this.promptError = this.requireEl<HTMLParagraphElement>("sftp-prompt-error");

        this.confirmModal = this.requireEl<HTMLDivElement>("sftp-confirm-modal");
        this.confirmTitle = this.requireEl<HTMLHeadingElement>("sftp-confirm-title");
        this.confirmSub = this.requireEl<HTMLParagraphElement>("sftp-confirm-sub");
        this.confirmText = this.requireEl<HTMLParagraphElement>("sftp-confirm-text");
        this.confirmOk = this.requireEl<HTMLButtonElement>("sftp-confirm-ok");

        this.bindPanelEvents();
        this.bindDialogEvents();
        this.setToolbarEnabled(false);
    }

    private requireEl<T extends HTMLElement>(id: string): T {
        const node = document.getElementById(id);
        if (!node) {
            throw new Error(`缺少 DOM 元素: ${id}`);
        }
        return node as T;
    }

    isOpen(): boolean {
        return this.visible;
    }

    toggle(): void {
        if (this.visible) {
            this.close();
        } else {
            this.open();
        }
    }

    open(): void {
        this.visible = true;
        this.panel.classList.remove("hidden");
        this.syncWithActiveSession();
    }

    close(): void {
        this.visible = false;
        this.panel.classList.add("hidden");
        if (this.sessionId) {
            const closingId = this.sessionId;
            this.sessionId = "";
            this.currentPath = "";
            void SFTPFileService.Close(closingId).catch(() => undefined);
        }
    }

    // 当前激活标签页变化或会话状态变化时由主模块调用。
    syncWithActiveSession(): void {
        if (!this.visible) {
            return;
        }
        const session = this.deps.getActiveSession();
        if (!session || session.kind !== SessionKind.SessionKindSSH) {
            this.detach(session ? "当前标签页是本地终端，SFTP 仅支持 SSH 会话" : "请先打开一个 SSH 会话");
            return;
        }
        if (this.sessionId === session.id && this.currentPath !== "") {
            return;
        }
        void this.attach(session.id);
    }

    // 标签页关闭前调用：若正显示该会话则断开 SFTP 通道并恢复到占位状态。
    onSessionClosed(sessionId: string): void {
        if (this.sessionId !== sessionId) {
            return;
        }
        this.sessionId = "";
        this.currentPath = "";
        void SFTPFileService.Close(sessionId).catch(() => undefined);
        if (this.visible) {
            this.setPlaceholder("请先打开一个 SSH 会话");
        }
    }

    private detach(reason: string): void {
        if (this.sessionId) {
            const old = this.sessionId;
            this.sessionId = "";
            this.currentPath = "";
            void SFTPFileService.Close(old).catch(() => undefined);
        }
        this.loadSeq++;
        this.setPlaceholder(reason);
    }

    private setPlaceholder(reason: string): void {
        this.setToolbarEnabled(false);
        this.pathInput.value = "";
        this.setMessage("");
        this.summaryEl.textContent = "";
        this.listEl.replaceChildren();
        const empty = document.createElement("div");
        empty.className = "sftp-empty";
        empty.textContent = reason;
        this.listEl.appendChild(empty);
    }

    private async attach(sessionId: string): Promise<void> {
        if (this.sessionId && this.sessionId !== sessionId) {
            const previous = this.sessionId;
            this.sessionId = "";
            this.currentPath = "";
            void SFTPFileService.Close(previous).catch(() => undefined);
        }
        this.sessionId = sessionId;
        this.currentPath = "";
        this.setToolbarEnabled(false);
        this.pathInput.value = "";
        this.listEl.replaceChildren();
        this.setMessage("正在连接 SFTP ...");
        this.summaryEl.textContent = "";
        try {
            const home = await SFTPFileService.Open(sessionId);
            if (this.sessionId !== sessionId) {
                return;
            }
            this.currentPath = normalizeRemotePath(home || "/");
            this.pathInput.value = this.currentPath;
            this.setToolbarEnabled(true);
            await this.loadList();
        } catch (err) {
            if (this.sessionId !== sessionId) {
                return;
            }
            this.sessionId = "";
            this.currentPath = "";
            this.setToolbarEnabled(false);
            const message = formatError(err);
            this.setMessage(message, true);
            this.summaryEl.textContent = "";
            this.listEl.replaceChildren();
            const empty = document.createElement("div");
            empty.className = "sftp-empty";
            empty.textContent = "SFTP 不可用，请确认远端已启用 sftp-server";
            this.listEl.appendChild(empty);
            this.deps.showToast(`打开 SFTP 失败：${message}`);
            this.deps.setStatus(`打开 SFTP 失败：${message}`);
        }
    }

    private async loadList(): Promise<void> {
        if (!this.sessionId) {
            return;
        }
        const seq = ++this.loadSeq;
        const sessionId = this.sessionId;
        const dir = this.currentPath;
        this.setMessage("正在读取目录 ...");
        try {
            const entries = (await SFTPFileService.List(sessionId, dir)) ?? [];
            if (seq !== this.loadSeq || sessionId !== this.sessionId) {
                return;
            }
            this.renderEntries(entries);
            this.setMessage("");
            const dirs = entries.filter((entry) => entry.isDir).length;
            this.summaryEl.textContent = `${dir} · ${dirs} 个文件夹，${entries.length - dirs} 个文件`;
        } catch (err) {
            if (seq !== this.loadSeq || sessionId !== this.sessionId) {
                return;
            }
            const message = formatError(err);
            this.setMessage(message, true);
            this.listEl.replaceChildren();
            const empty = document.createElement("div");
            empty.className = "sftp-empty";
            empty.textContent = "无法读取该目录";
            this.listEl.appendChild(empty);
            this.summaryEl.textContent = dir;
        }
    }

    private renderEntries(entries: SFTPEntry[]): void {
        const sorted = [...entries].sort((a, b) => {
            if (a.isDir !== b.isDir) {
                return a.isDir ? -1 : 1;
            }
            return a.name.localeCompare(b.name, "zh-CN");
        });
        if (sorted.length === 0) {
            this.listEl.replaceChildren();
            const empty = document.createElement("div");
            empty.className = "sftp-empty";
            empty.textContent = "空目录";
            this.listEl.appendChild(empty);
            return;
        }
        const fragment = document.createDocumentFragment();
        for (const entry of sorted) {
            fragment.appendChild(this.buildRow(entry));
        }
        this.listEl.replaceChildren(fragment);
    }

    private buildRow(entry: SFTPEntry): HTMLDivElement {
        const row = document.createElement("div");
        row.className = `sftp-row${entry.isDir ? " is-dir" : ""}`;
        row.setAttribute("role", "listitem");

        const icon = document.createElement("span");
        icon.className = "sftp-icon";
        icon.setAttribute("aria-hidden", "true");
        icon.textContent = entry.isDir ? "📁" : "📄";

        const name = document.createElement("span");
        name.className = "sftp-name";
        name.textContent = entry.name;
        name.title = entry.modTime ? `${entry.name}\n修改时间：${formatTime(entry.modTime)}` : entry.name;

        const meta = document.createElement("span");
        meta.className = "sftp-meta";
        meta.textContent = entry.isDir ? "" : formatSize(entry.size);

        const actions = document.createElement("span");
        actions.className = "sftp-row-actions";
        if (!entry.isDir) {
            const download = document.createElement("button");
            download.type = "button";
            download.className = "sftp-mini";
            download.textContent = "下载";
            download.title = "下载到本地";
            download.disabled = this.working;
            download.addEventListener("click", () => {
                void this.download(entry);
            });
            actions.appendChild(download);
        }
        const rename = document.createElement("button");
        rename.type = "button";
        rename.className = "sftp-mini";
        rename.textContent = "改名";
        rename.title = "重命名";
        rename.disabled = this.working;
        rename.addEventListener("click", () => {
            void this.rename(entry);
        });

        const remove = document.createElement("button");
        remove.type = "button";
        remove.className = "sftp-mini danger";
        remove.textContent = "删除";
        remove.title = entry.isDir ? "删除空目录" : "删除文件";
        remove.disabled = this.working;
        remove.addEventListener("click", () => {
            void this.remove(entry);
        });
        actions.append(rename, remove);

        row.append(icon, name, meta, actions);
        row.addEventListener("dblclick", (event) => {
            if ((event.target as HTMLElement).closest("button")) {
                return;
            }
            if (entry.isDir) {
                this.navigateTo(entry.path);
            } else {
                void this.download(entry);
            }
        });
        return row;
    }

    private navigateTo(target: string): void {
        if (!this.sessionId) {
            return;
        }
        const raw = target.trim();
        if (raw === "") {
            return;
        }
        const combined = raw.startsWith("/") ? raw : joinRemotePath(this.currentPath || "/", raw);
        const next = normalizeRemotePath(combined);
        if (next === "") {
            return;
        }
        this.currentPath = next;
        this.pathInput.value = next;
        void this.loadList();
    }

    private async upload(): Promise<void> {
        if (!this.sessionId || this.working) {
            return;
        }
        this.setWorking(true);
        this.deps.setStatus("正在选择要上传的文件 ...");
        try {
            const names = (await SFTPFileService.Upload(this.sessionId, this.currentPath)) ?? [];
            if (names.length > 0) {
                const message = `已上传 ${names.length} 个文件`;
                this.deps.showToast(message);
                this.deps.setStatus(`${message}：${names.join("、")}`);
                await this.loadList();
            } else {
                this.deps.setStatus("已取消上传");
            }
        } catch (err) {
            const message = formatError(err);
            this.setMessage(message, true);
            this.deps.showToast(`上传失败：${message}`);
            this.deps.setStatus(`上传失败：${message}`);
            await this.loadList();
        } finally {
            this.setWorking(false);
        }
    }

    private async download(entry: SFTPEntry): Promise<void> {
        if (!this.sessionId || this.working || entry.isDir) {
            return;
        }
        this.setWorking(true);
        this.deps.setStatus(`正在下载 ${entry.name} ...`);
        try {
            const localPath = await SFTPFileService.Download(this.sessionId, entry.path);
            if (localPath === "") {
                this.deps.setStatus("已取消下载");
            } else {
                this.deps.showToast(`已保存到 ${localPath}`);
                this.deps.setStatus(`下载完成：${entry.name}`);
            }
        } catch (err) {
            const message = formatError(err);
            this.setMessage(message, true);
            this.deps.showToast(`下载失败：${message}`);
            this.deps.setStatus(`下载失败：${message}`);
        } finally {
            this.setWorking(false);
        }
    }

    private async createFolder(): Promise<void> {
        if (!this.sessionId || this.working) {
            return;
        }
        const name = await this.openPrompt({
            title: "新建文件夹",
            subtitle: this.currentPath,
            initial: "",
            okLabel: "创建",
        });
        if (name === null) {
            return;
        }
        this.setWorking(true);
        try {
            await SFTPFileService.Mkdir(this.sessionId, this.currentPath, name);
            this.deps.showToast(`已创建文件夹 ${name}`);
            await this.loadList();
        } catch (err) {
            const message = formatError(err);
            this.setMessage(message, true);
            this.deps.showToast(`新建文件夹失败：${message}`);
        } finally {
            this.setWorking(false);
        }
    }

    private async rename(entry: SFTPEntry): Promise<void> {
        if (!this.sessionId || this.working) {
            return;
        }
        const name = await this.openPrompt({
            title: "重命名",
            subtitle: entry.path,
            initial: entry.name,
            okLabel: "保存",
        });
        if (name === null || name === entry.name) {
            return;
        }
        this.setWorking(true);
        try {
            await SFTPFileService.Rename(this.sessionId, entry.path, name);
            this.deps.showToast(`已重命名为 ${name}`);
            await this.loadList();
        } catch (err) {
            const message = formatError(err);
            this.setMessage(message, true);
            this.deps.showToast(`重命名失败：${message}`);
        } finally {
            this.setWorking(false);
        }
    }

    private async remove(entry: SFTPEntry): Promise<void> {
        if (!this.sessionId || this.working) {
            return;
        }
        const text = entry.isDir
            ? `确认删除远端空目录「${entry.name}」？\n仅支持删除空目录，目录非空时会失败；操作不可撤销。`
            : `确认删除远端文件「${entry.name}」？\n删除后无法恢复。`;
        const ok = await this.openConfirm(entry.isDir ? "删除目录" : "删除文件", entry.path, text);
        if (!ok) {
            return;
        }
        this.setWorking(true);
        try {
            await SFTPFileService.Delete(this.sessionId, entry.path);
            this.deps.showToast(`已删除 ${entry.name}`);
            await this.loadList();
        } catch (err) {
            const message = formatError(err);
            this.setMessage(message, true);
            this.deps.showToast(`删除失败：${message}`);
        } finally {
            this.setWorking(false);
        }
    }

    private setWorking(working: boolean): void {
        this.working = working;
        this.setToolbarEnabled(Boolean(this.sessionId) && this.currentPath !== "", !working);
    }

    private setToolbarEnabled(enabled: boolean, interactive = true): void {
        const usable = enabled && interactive;
        this.refreshBtn.disabled = !usable;
        this.uploadBtn.disabled = !usable;
        this.mkdirBtn.disabled = !usable;
        this.upBtn.disabled = !usable;
        this.pathInput.disabled = !usable;
    }

    private setMessage(text: string, isError = false): void {
        this.messageEl.textContent = text;
        this.messageEl.classList.toggle("error", isError && text !== "");
    }

    private bindPanelEvents(): void {
        this.refreshBtn.addEventListener("click", () => {
            if (!this.working) {
                void this.loadList();
            }
        });
        this.upBtn.addEventListener("click", () => {
            if (!this.working && this.currentPath !== "" && this.currentPath !== "/") {
                this.navigateTo(parentRemotePath(this.currentPath));
            }
        });
        this.pathInput.addEventListener("keydown", (event) => {
            if (event.key === "Enter") {
                event.preventDefault();
                if (!this.working) {
                    this.navigateTo(this.pathInput.value);
                }
            }
        });
        this.uploadBtn.addEventListener("click", () => {
            void this.upload();
        });
        this.mkdirBtn.addEventListener("click", () => {
            void this.createFolder();
        });
        this.requireEl<HTMLButtonElement>("sftp-close").addEventListener("click", () => this.close());
    }

    private bindDialogEvents(): void {
        const promptCancelButtons = ["sftp-prompt-x", "sftp-prompt-cancel"];
        for (const id of promptCancelButtons) {
            this.requireEl<HTMLButtonElement>(id).addEventListener("click", () => this.finishPrompt(null));
        }
        this.requireEl<HTMLButtonElement>("sftp-prompt-ok").addEventListener("click", () => this.submitPrompt());
        this.promptInput.addEventListener("keydown", (event) => {
            if (event.isComposing) {
                return;
            }
            if (event.key === "Enter") {
                event.preventDefault();
                this.submitPrompt();
            } else if (event.key === "Escape") {
                event.preventDefault();
                this.finishPrompt(null);
            }
        });
        this.promptInput.addEventListener("input", () => this.promptError.classList.add("hidden"));
        this.promptModal.addEventListener("mousedown", (event) => {
            if (event.target === this.promptModal) {
                this.finishPrompt(null);
            }
        });

        const confirmCancelButtons = ["sftp-confirm-x", "sftp-confirm-cancel"];
        for (const id of confirmCancelButtons) {
            this.requireEl<HTMLButtonElement>(id).addEventListener("click", () => this.finishConfirm(false));
        }
        this.confirmOk.addEventListener("click", () => this.finishConfirm(true));
        this.confirmModal.addEventListener("mousedown", (event) => {
            if (event.target === this.confirmModal) {
                this.finishConfirm(false);
            }
        });
    }

    private openPrompt(options: PromptOptions): Promise<string | null> {
        this.promptTitle.textContent = options.title;
        this.promptSub.textContent = options.subtitle;
        this.promptInput.value = options.initial;
        this.promptError.textContent = "";
        this.promptError.classList.add("hidden");
        this.requireEl<HTMLButtonElement>("sftp-prompt-ok").textContent = options.okLabel ?? "确定";
        this.promptModal.classList.remove("hidden");
        this.promptInput.focus();
        this.promptInput.select();
        return new Promise((resolve) => {
            this.promptResolver = resolve;
        });
    }

    private submitPrompt(): void {
        const value = this.promptInput.value.trim();
        const error = validateEntryName(value);
        if (error) {
            this.promptError.textContent = error;
            this.promptError.classList.remove("hidden");
            this.promptInput.focus();
            return;
        }
        this.finishPrompt(value);
    }

    private finishPrompt(value: string | null): void {
        this.promptModal.classList.add("hidden");
        const resolver = this.promptResolver;
        this.promptResolver = null;
        resolver?.(value);
    }

    private openConfirm(title: string, subtitle: string, text: string): Promise<boolean> {
        this.confirmTitle.textContent = title;
        this.confirmSub.textContent = subtitle;
        this.confirmText.textContent = text;
        this.confirmModal.classList.remove("hidden");
        this.confirmOk.focus();
        return new Promise((resolve) => {
            this.confirmResolver = resolve;
        });
    }

    private finishConfirm(value: boolean): void {
        this.confirmModal.classList.add("hidden");
        const resolver = this.confirmResolver;
        this.confirmResolver = null;
        resolver?.(value);
    }
}
