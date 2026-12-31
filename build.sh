#!/usr/bin/env bash
# Cove macOS 一键构建脚本。
# 自动执行：前端依赖安装 -> Wails 绑定生成 -> 前端类型检查/构建 -> Go 测试 -> golangci-lint -> wails3 build -> wails3 package（.app），
# 可选 --dmg 生成磁盘映像。需要 macOS + Xcode Command Line Tools。
set -euo pipefail

cd "$(dirname "$0")"

SKIP_CHECKS=0
NO_PACKAGE=0
BUILD_DMG=0

usage() {
    cat <<'EOF'
用法: ./build.sh [选项]

选项:
  --skip-checks   跳过前端类型检查、Go 测试与 golangci-lint
  --no-package    只执行 wails3 build，不生成 .app
  --dmg           打包 .app 后额外生成 .dmg 磁盘映像
  -h, --help      显示帮助

首次使用如无执行权限，请先执行: chmod +x build.sh
EOF
}

for arg in "$@"; do
    case "$arg" in
        --skip-checks) SKIP_CHECKS=1 ;;
        --no-package) NO_PACKAGE=1 ;;
        --dmg) BUILD_DMG=1 ;;
        -h|--help) usage; exit 0 ;;
        *)
            echo "未知参数: $arg" >&2
            usage
            exit 2
            ;;
    esac
done

if [ "$(uname -s)" != "Darwin" ]; then
    echo "当前系统是 $(uname -s)；macOS 原生构建（CGO + Wails）需要在 macOS 上执行。" >&2
    exit 1
fi

for tool in go wails3 npx; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        echo "缺少构建依赖: $tool" >&2
        exit 1
    fi
done

if ! xcode-select -p >/dev/null 2>&1; then
    echo "缺少 Xcode Command Line Tools，请先执行: xcode-select --install" >&2
    exit 1
fi

step() {
    local title="$1"
    shift
    echo "==> $title"
    "$@"
}

if [ "$SKIP_CHECKS" -eq 0 ]; then
    (
        cd frontend
        step "安装前端依赖（npm install）" npm install
    )
    step "生成 Wails 绑定（wails3 generate bindings）" wails3 generate bindings -clean=true -ts -i
    (
        cd frontend
        step "前端类型检查（npx tsc --noEmit）" npx tsc --noEmit
        step "构建前端资源（npm run build）" npm run build
    )
    step "后端单元测试（go test）" go test . ./internal/...
    if command -v golangci-lint >/dev/null 2>&1; then
        step "静态检查（golangci-lint）" golangci-lint run . ./internal/...
    else
        echo "警告: 未找到 golangci-lint，跳过静态检查" >&2
    fi
fi

step "构建应用（wails3 build）" wails3 build
if [ ! -f bin/cove ]; then
    echo "构建完成但未找到产物: bin/cove" >&2
    exit 1
fi
ls -lh bin/cove

if [ "$NO_PACKAGE" -eq 0 ]; then
    step "打包 .app（wails3 package）" wails3 package
    if [ ! -d bin/cove.app ]; then
        echo "打包完成但未找到 bin/cove.app" >&2
        exit 1
    fi
    du -sh bin/cove.app
fi

if [ "$BUILD_DMG" -eq 1 ]; then
    if [ "$NO_PACKAGE" -eq 1 ]; then
        echo "警告: 已指定 --dmg，但 --no-package 不会生成 .app，忽略 --dmg" >&2
    else
        step "生成 .dmg（wails3 task darwin:package:dmg）" wails3 task darwin:package:dmg
        ls -lh bin/*.dmg 2>/dev/null || echo "未找到 bin/*.dmg，请检查上方打包输出" >&2
    fi
fi

echo "全部完成。"
