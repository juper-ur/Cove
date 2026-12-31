import { validateEntryName } from "./sftpUtils.js";

export interface SftpPromptOptions {
    title: string;
    subtitle: string;
    initial: string;
    okLabel?: string;
}

function requireEl<T extends HTMLElement>(id: string): T {
    const node = document.getElementById(id);
    if (!node) {
        throw new Error(`缺少 DOM 元素: ${id}`);
    }
    return node as T;
}

// SFTP 面板专用的输入与确认弹窗，封装 DOM 绑定与 Promise 式交互。
export class SftpDialogs {
    private readonly promptModal: HTMLDivElement;
    private readonly promptTitle: HTMLHeadingElement;
    private readonly promptSub: HTMLParagraphElement;
    private readonly promptInput: HTMLInputElement;
    private readonly promptError: HTMLParagraphElement;
    private readonly promptOk: HTMLButtonElement;
    private promptResolver: ((value: string | null) => void) | null = null;

    private readonly confirmModal: HTMLDivElement;
    private readonly confirmTitle: HTMLHeadingElement;
    private readonly confirmSub: HTMLParagraphElement;
    private readonly confirmText: HTMLParagraphElement;
    private readonly confirmOk: HTMLButtonElement;
    private confirmResolver: ((value: boolean) => void) | null = null;

    constructor() {
        this.promptModal = requireEl<HTMLDivElement>("sftp-prompt-modal");
        this.promptTitle = requireEl<HTMLHeadingElement>("sftp-prompt-title");
        this.promptSub = requireEl<HTMLParagraphElement>("sftp-prompt-sub");
        this.promptInput = requireEl<HTMLInputElement>("sftp-prompt-input");
        this.promptError = requireEl<HTMLParagraphElement>("sftp-prompt-error");
        this.promptOk = requireEl<HTMLButtonElement>("sftp-prompt-ok");

        this.confirmModal = requireEl<HTMLDivElement>("sftp-confirm-modal");
        this.confirmTitle = requireEl<HTMLHeadingElement>("sftp-confirm-title");
        this.confirmSub = requireEl<HTMLParagraphElement>("sftp-confirm-sub");
        this.confirmText = requireEl<HTMLParagraphElement>("sftp-confirm-text");
        this.confirmOk = requireEl<HTMLButtonElement>("sftp-confirm-ok");

        this.bindPromptEvents();
        this.bindConfirmEvents();
    }

    askName(options: SftpPromptOptions): Promise<string | null> {
        this.promptTitle.textContent = options.title;
        this.promptSub.textContent = options.subtitle;
        this.promptInput.value = options.initial;
        this.promptError.textContent = "";
        this.promptError.classList.add("hidden");
        this.promptOk.textContent = options.okLabel ?? "确定";
        this.promptModal.classList.remove("hidden");
        this.promptInput.focus();
        this.promptInput.select();
        return new Promise((resolve) => {
            this.promptResolver = resolve;
        });
    }

    confirm(title: string, subtitle: string, text: string): Promise<boolean> {
        this.confirmTitle.textContent = title;
        this.confirmSub.textContent = subtitle;
        this.confirmText.textContent = text;
        this.confirmModal.classList.remove("hidden");
        this.confirmOk.focus();
        return new Promise((resolve) => {
            this.confirmResolver = resolve;
        });
    }

    private bindPromptEvents(): void {
        for (const id of ["sftp-prompt-x", "sftp-prompt-cancel"]) {
            requireEl<HTMLButtonElement>(id).addEventListener("click", () => this.finishPrompt(null));
        }
        this.promptOk.addEventListener("click", () => this.submitPrompt());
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

    private bindConfirmEvents(): void {
        for (const id of ["sftp-confirm-x", "sftp-confirm-cancel"]) {
            requireEl<HTMLButtonElement>(id).addEventListener("click", () => this.finishConfirm(false));
        }
        this.confirmOk.addEventListener("click", () => this.finishConfirm(true));
        this.confirmModal.addEventListener("mousedown", (event) => {
            if (event.target === this.confirmModal) {
                this.finishConfirm(false);
            }
        });
    }

    private finishConfirm(value: boolean): void {
        this.confirmModal.classList.add("hidden");
        const resolver = this.confirmResolver;
        this.confirmResolver = null;
        resolver?.(value);
    }
}
