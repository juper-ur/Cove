// SFTP 面板使用的纯函数工具：远端 POSIX 路径处理与条目展示格式化。

export function normalizeRemotePath(input: string): string {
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

export function joinRemotePath(dir: string, name: string): string {
    const base = dir === "/" ? "" : dir.replace(/\/+$/, "");
    return `${base}/${name}`;
}

export function parentRemotePath(remotePath: string): string {
    const clean = normalizeRemotePath(remotePath);
    if (clean === "/" || clean === "") {
        return "/";
    }
    const idx = clean.lastIndexOf("/");
    return idx <= 0 ? "/" : clean.slice(0, idx);
}

export function validateEntryName(name: string): string | null {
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

export function formatSize(bytes: number): string {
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

export function formatTime(value?: string): string {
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
