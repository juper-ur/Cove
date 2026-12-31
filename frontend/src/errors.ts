// Wails 绑定返回的 RuntimeError 是 Error 子类，直接输出会带上 "RuntimeError: " 前缀；
// 统一提取 message，避免错误提示出现内部类名前缀。
export function formatError(err: unknown): string {
    if (err instanceof Error) {
        const message = err.message.trim();
        return message === "" ? (err.name || "未知错误") : message;
    }
    return typeof err === "string" ? err : String(err);
}
