# Cove（Wails v3 + Go 1.26）

跨平台桌面 SSH 终端客户端（Windows / macOS / Linux，当前在 Windows 上完整验证），Go 后端使用 `golang.org/x/crypto/ssh`，前端使用 `@xterm/xterm` + Vite + TypeScript，通过 Wails v3 服务绑定与类型化事件通信。

## 目录结构

- `internal/domain`：领域模型与端口接口（`ProfileRepository`、`Connector`、`Publisher`）
- `internal/store`：主机配置 JSON 持久化（原子写入）+ `known_hosts` 路径管理 + 旧版 DPAPI 凭据迁移
- `internal/security`：凭据保险库（系统钥匙串保存 DEK + AES-256-GCM 加密 + SQLite 存储）
- `internal/windterm`：WindTerm 数据目录定位、会话解析、`autoLogin` 解密与导入器
- `internal/sshclient`：SSH 连接、known_hosts 校验、PTY 与窗口尺寸同步、输出流泵
- `internal/localterm`：本地伪终端 shell 探测与启动（Windows ConPTY、macOS/Linux PTY）
- `internal/session`：多会话状态机与事件发布
- `internal/update`：GitHub Releases 更新检查、NSIS 安装包下载、SHA256 校验与静默安装
- `internal/adapter`：Wails 事件总线与原生对话框适配器
- `internal/service`：面向前端的 `ProfileService`、`ConnectionService`、`WindowService`、`FileService`、`UpdateService`、`WindTermService`
- `main.go`：应用装配、原生菜单、系统托盘与多窗口

## 构建前准备（Windows）

Go 1.26.12 与 `wails3` v3.0.0 已安装；构建依赖 Git Bash 的 POSIX 工具与 NSIS（仅打包安装包时需要）。在 PowerShell 中设置进程级 PATH（仅当前窗口生效）：

```powershell
$env:Path = 'C:\Program Files\Git\usr\bin;' + [Environment]::GetEnvironmentVariable('Path','User') + ';' + [Environment]::GetEnvironmentVariable('Path','Machine') + ';C:\Windows\System32\WindowsPowerShell\v1.0;' + (Join-Path $env:USERPROFILE '.local\nsis-3.13\nsis-3.13\Bin');
$env:GOROOT = [Environment]::GetEnvironmentVariable('GOROOT','User');
Set-Location '<项目目录>';   # 例如 D:\CODE\Cove\Cove
```

## 构建与打包命令

```powershell
# 1. 开发模式（编译 Go 后端 + 启动 Vite + 打开桌面窗口）
wails3 dev;

# 2. 修改 Go 服务或 DTO 后重新生成 TypeScript 绑定
New-Item -ItemType Directory -Force -Path 'frontend\dist' | Out-Null;
wails3 generate bindings -clean=true -ts -i;

# 3. 前端 TypeScript 类型检查
Set-Location frontend;
npx tsc --noEmit;
Set-Location ..;

# 4. 后端单元测试与严格静态检查
go test . ./internal/...;
golangci-lint run . ./internal/...;

# 5. 修改 build/config.yml 版本号后刷新构建资产（图标、清单、NSIS 版本信息）
wails3 task common:update:build-assets;

# 6. 构建便携版可执行文件
wails3 build;

# 7. 生成 NSIS 安装包（需要 PATH 中能找到 makensis）
wails3 package;
```

产物位于 `bin/cove.exe`（构建中间产物）与 `bin/cove-amd64-installer.exe`（NSIS 安装包，内含 WebView2 bootstrapper）。安装包默认按当前用户安装到 `%LOCALAPPDATA%\Programs\Cove`，不触发 UAC，便于自动更新直接替换文件；如需机器级安装可执行 `wails3 package INSTALL_SCOPE=machine;`（更新时需要管理员权限）。

## 一键构建脚本

项目根目录的 `build.ps1` 会自动补齐 Git Bash POSIX 工具、PowerShell 与 NSIS 的 PATH，并使用用户级 `GOROOT`，按顺序执行前端类型检查、`go test`、`golangci-lint`、`wails3 build`、`wails3 package`，不修改用户或系统环境变量。

```powershell
# 完整检查 + 构建 + 打包安装包
.\build.ps1;

# 跳过检查，只构建和打包
.\build.ps1 -SkipChecks;

# 只构建可执行文件，不打包
.\build.ps1 -NoPackage;

# 构建打包后静默安装（需先退出运行中的应用）
.\build.ps1 -Install;
```

如果习惯 `cmd.exe` 或需要双击运行，可使用同目录的 `build.bat`，它会以 `-ExecutionPolicy Bypass` 原样转发参数给 `build.ps1`（在 `cmd.exe` 中直接写 `build.bat -SkipChecks` 即可，不要带 PowerShell 的分隔分号）：

```powershell
.\build.bat -SkipChecks -NoPackage;
```

macOS 使用同目录的 `build.sh`（需要 macOS + Xcode Command Line Tools，首次执行前先 `chmod +x build.sh;`）：

```bash
./build.sh;           # 完整检查 + 构建 + 打包 .app
./build.sh --dmg;     # 额外生成 .dmg
./build.sh --skip-checks;
./build.sh --no-package;
```

## 跨平台兼容说明

- 数据目录按平台隔离：Windows 为 `%APPDATA%\cove`，macOS 为 `~/Library/Application Support/cove`，Linux 为 `~/.config/cove`，各平台配置互不共享。首次以 Cove 名称启动时，若新目录不存在而旧版 `ssh-terminal` 目录存在，会自动整体重命名迁移，保留原有主机配置、`known_hosts` 与 `vault.db`。
- 凭据保险库在 macOS 使用系统 Keychain、Linux 使用 Secret Service；旧版 DPAPI 回退存储与迁移逻辑仅 Windows 可用，其他平台在保险库不可用时会直接报错提示。
- 应用内自动更新目前仅支持 Windows（NSIS 安装包）；macOS / Linux 上「检查更新」会提示前往 GitHub Releases 手动下载。
- macOS 打包需在 macOS 上执行（Xcode Command Line Tools + CGO），使用 `build/darwin` 下的 Wails 任务生成 `.app` / `.dmg`；对外分发还需要 Developer ID 签名与公证。

## 界面操作

- 顶部菜单栏集中所有菜单：「文件」（新建连接 / 本地终端 / 从 WindTerm 导入 / 设置 / 隐藏到托盘 / 退出）、「会话」（断开当前会话 / 断开全部会话）、「视图」（收起或展开侧栏 / 恢复默认侧栏宽度）、「终端主题」（8 套配色预设）、「帮助」（检查更新 / 操作说明 / 关于）。标签栏左侧 `☰` 右侧提供 `+` 按钮，可快速新建 SSH 连接或打开本地终端（WindTerm 导入保留在「文件」菜单）。窗口采用无边框外观，右侧提供最小化 / 最大化 / 关闭按钮；为避免 WebView2 拖动卡顿，窗口拖拽与边缘缩放均已禁用（左上角不会再出现双向箭头光标），标题栏空白区域仍可双击切换最大化。
- 单实例运行：重复启动应用时，新进程会把已运行的主窗口从托盘或最小化状态恢复并置前，然后自动退出，避免多个进程同时读写主机配置与凭据保险库。
- 连接过程展示在标签页：点击连接或双击主机立即新开标签页，显示「正在检查主机密钥 / 正在连接」；成功后原地变为终端，失败后保留失败标签页展示原因，并提供「重试」「编辑主机」「关闭」按钮；同一主机可同时打开多个独立会话，右击标签页可选择「复制会话」或「关闭标签页」。
- 「设置」弹窗可调整终端字号（10–24）、回滚缓冲区行数（1000–50000）与光标闪烁，保存后对当前已打开的终端立即生效，并写入配置目录的 `settings.json`。
- 终端主题：午夜蓝（默认）、One Dark、Dracula、Nord、Gruvbox、Solarized Dark、Tokyo Night、Monokai；切换时同步作用于所有已打开终端与界面配色（菜单、侧栏、弹窗），选择结果写入 `settings.json`，重启后保持。
- 左侧「已保存主机」：支持按文件夹分类（在连接弹窗「文件夹」填 `生产/Web` 这样的路径即可创建多级目录，**文件夹默认收起**、点击展开/收起，搜索时自动展开匹配项）、关键词搜索（名称/地址/用户名/分组）；主机项显示认证方式徽标，双击连接、右键弹出操作菜单（连接/编辑/删除）、单击不触发编辑，删除前弹确认框。
- 左侧栏默认宽度 240px，右缘可拖拽调整（最小 168px、最大占窗口宽度 45%，宽度自动记忆；双击手柄或聚焦后按 Enter 恢复默认 240px，方向键可微调），拖窄后终端区域自动放大并同步 PTY 尺寸；标签栏左侧 `☰` 按钮可一键收起/展开侧栏，让终端占满工作区。
- 顶部状态栏展示当前会话的连接信息（`user@host:port`）与终端行列数，标签页悬停显示同样信息。
- 已勾选「记住口令」并连接成功过的主机，双击会自动读取加密凭据直连；首次连接或未记住口令时，双击弹出预填表单并聚焦口令框，输入后回车即可连接（可勾选「记住口令」）。
- 「新建连接」弹窗中，勾选「保存主机配置」并点「连接」会在保存后立即连接；「仅保存（不连接）」只写入主机列表。

## 应用设置与配置文件

界面偏好（主题、字号、回滚行数、光标闪烁、侧栏宽度与折叠状态、跳过的更新版本）统一保存在配置目录的 `settings.json`，不再散落在 WebView 的 localStorage：

- Windows：`%APPDATA%\cove\settings.json`
- macOS：`~/Library/Application Support/cove/settings.json`
- Linux：`~/.config/cove/settings.json`

首次启动会自动生成默认 `settings.json`；文件可手工编辑，加载时会补齐缺失字段并把越界数值收敛到合法范围（字号 10–24、回滚 1000–50000、侧栏宽度 168–1000）。旧版本保存在 localStorage 中的 `ssh-terminal.*` / `cove.*` 设置会在首次加载时自动迁移到 `settings.json`，迁移成功后清理旧键。该文件只保存界面偏好，不包含口令、私钥或密文（这些仍在凭据保险库 `vault.db`）。

```json
{
  "theme": "midnight",
  "fontSize": 14,
  "scrollback": 5000,
  "cursorBlink": true,
  "sidebarWidth": 240,
  "sidebarCollapsed": false
}
```

## 本地终端

入口：「文件 → 本地终端：<Shell 名称>」，与 SSH 会话共用标签页、终端主题、输入输出与断开操作，状态栏显示「本地 · <Shell 名称>」。

- Windows：自动探测 PowerShell 7（`pwsh.exe`，如已安装）、Windows PowerShell（`powershell.exe`）与命令提示符（`cmd.exe`），以 ConPTY 伪终端方式启动，从用户主目录开始；若 PATH 未包含系统目录，会回退到 `%SystemRoot%\System32\WindowsPowerShell\v1.0`、`%ProgramFiles%\PowerShell\7` 等已知路径继续探测。
- macOS / Linux：优先使用 `$SHELL`，并补充探测 `/bin/zsh`、`/bin/bash`、`/bin/sh` 与 `fish`，以登录 shell（`-l`）启动。
- 统一设置 `TERM=xterm-256color` 与 `COLORTERM=truecolor`，窗口尺寸随终端区域变化实时同步。
- 关闭标签页会结束对应 shell 进程；在 shell 中输入 `exit` 自然退出时标签自动关闭并提示已断开。本地终端不涉及 known_hosts 与凭据保险库。

## 主机密钥与凭据

- 首次连接时应用会先获取服务端主机密钥指纹并弹窗确认，用户确认后才写入 `os.UserConfigDir()` 下的 `cove\known_hosts`（Windows 为 `%APPDATA%\cove\known_hosts`）；若检测到既有密钥变更则直接拒绝连接，防止中间人攻击。
- 主机配置（名称、地址、端口、用户名、认证方式、私钥路径、文件夹、导入来源）保存在同目录 `profiles.json`，不包含口令。
- 勾选「记住口令」后，口令与私钥口令存入凭据保险库：随机数据密钥（DEK）保存在 Windows 凭据管理器（`go-keyring`，服务名 `cove-vault`），凭据用 AES-256-GCM 加密后写入同目录 `vault.db`（SQLite，纯 Go 驱动），AAD 绑定主机 ID，密文被挪用到其他条目会解密失败；打开应用时自动清零内存中的 DEK 与临时明文缓冲。升级自旧版时若新服务名下没有密钥，会自动从旧服务名 `ssh-terminal-vault` 复制 DEK（旧条目保留作备份）。
- 升级自旧版时，启动会自动把旧 `credentials.json`（DPAPI）中的条目迁移到 `vault.db`，成功后旧文件改名为 `credentials.json.migrated` 备份；旧版以 `ssh-terminal-credentials-v1:` 熵标签加密的 DPAPI 密文仍可解密；若系统钥匙串不可用则回退到旧 DPAPI 存储并在日志中告警。
- 双击已保存主机时自动从保险库读取解密并直连；删除主机配置会同步清除对应密文；未勾选「记住口令」时口令仅存在于内存，不落盘。
- 当前支持口令与本地私钥（含带口令私钥）认证、30 秒 SSH keepalive；SSH agent 转发、端口转发与跳板机留待后续迭代。

## 从 WindTerm 导入

入口：「文件 → 从 WindTerm 导入...」打开向导。

1. **选择目录**：用系统对话框选择 WindTerm 数据目录（可选 `.wind`、安装目录或 `%APPDATA%` 等任意一层）；应用会在所选目录及最多 3 级父目录中依次探测 `profiles/default.v10/terminal/user.sessions` 与 `.wind/profiles/default.v10/terminal/user.sessions`，并用 `profiles/*/terminal/user.sessions` 兼容其他版本目录。
2. **预览勾选**：解析 WindTerm 实际使用的扁平点号键数组格式（`session.protocol=SSH`、`session.target=user@host`、`session.label`、`session.port`、`session.group`、`session.uuid`、`session.autoLogin`、`ssh.identityFilePath.windows` 等），Shell/Telnet 等非 SSH 会话自动跳过，同时保留旧嵌套格式兼容；预览列出会话的名称、`user@host:port`、分组、私钥文件是否存在、是否有已保存密码。解析失败的条目与缺失私钥只作为警告展示，不阻断其余会话，预览不包含任何密文或口令。
3. **凭据选项**：可勾选「读取已保存的密码」并输入 WindTerm 主密码（未设置主密码留空）。解密算法：PBKDF2-HMAC-SHA3-512（100,000 轮）派生 48 字节，前 32 字节为 AES-256-CBC 密钥、后 16 字节为 IV，盐取 `user.config` 的 `application.fingerprint`；解密后的明文 JSON 按键名大小写不敏感提取 `Password` / `session.user`，并尊重 `PasswordEnabled`（为 false 时不启用保存的密码）。明文仅在内存中解析并立即写入本地保险库，不落盘、不回显、不进入日志或前端事件。缺少指纹、主密码错误或数据格式不兼容时该会话标记「解密失败」，主机配置仍会导入并提示需重录凭据。
4. **导入报告**：汇总「导入成功（含凭据）」「导入成功（需重录）」「已跳过」「解密失败」「解析失败」并逐条列出原因；主密码输入框在任何关闭路径都会清空。

导入规则：

- 会话以 WindTerm UUID 记录到 `HostProfile.ImportOrigin`，重复导入同一目录时已存在条目自动跳过（幂等）。
- 分组映射：`session.group` 存在则原样作为分组名（反斜杠转为 `/`）；字段缺失时归入默认分组「未分组」。
- 同组内按 `host+port+username` 去重：已有同组同地址主机默认跳过；勾选「覆盖已存在的同分组同地址主机配置」后更新原主机记录（保留原 ID）而不是新增。不同分组中的相同地址允许并存。名称冲突时追加 ` (imported)` / ` (imported N)` 后缀。
- 有可用私钥的会话按私钥认证导入（若解密出口令则存入私钥口令）；仅有密码的按口令认证并把密码写入保险库；无密码且无私钥的标记「需重录凭据」。
- **实测说明**：已用本机真实 WindTerm 数据验证（90 条 SSH 会话全部解析成功、84 条 `autoLogin` 在空主密码下全部解密成功、81 条解析出密码）；WindTerm 官方未承诺数据格式稳定，升级 WindTerm 后如出现解析失败或解密失败，请核对导入报告。

## 安装包与自动更新

- 更新只使用 NSIS 安装包（不依赖便携版）：`internal/update` 通过 GitHub Releases API 检查 `juper-ur/Cove` 的最新正式发布，仅匹配 `build/config.yml` 版本号对应的新版本。
- 启动 3 秒后会自动检查更新（也可在「帮助 → 检查更新」手动触发）；发现新版本时弹窗展示版本、安装包大小与更新说明，点「稍后提醒」会记住该版本不再自动提示。
- 点击「立即更新」后：下载选中的 `*-Setup-*.exe` / `*installer*.exe` 附件到 `%TEMP%\cove-update`，用 Release 中的 `SHA256SUMS` 校验 SHA256，校验通过后以 `/S` 静默运行安装包覆盖当前安装目录（`/D` 指向当前 exe 所在目录），随后自动重新启动应用。
- 版本号需同时修改两处并保持一致：`build/config.yml` 的 `info.version` 与 `internal/update/version.go` 的 `Version`。
- 发布新版本流程：
  1. 修改上述版本号，执行 `wails3 task common:update:build-assets;` 后 `wails3 package;`。
  2. 将 `bin\cove-amd64-installer.exe` 复制为 `Cove-Setup-<版本号>.exe`（含 `Setup` 或 `installer` 的 `.exe` 才会被识别）。
  3. 生成校验文件：`Get-FileHash -Algorithm SHA256 'Cove-Setup-0.2.0.exe' | ForEach-Object { "{0}  Cove-Setup-0.2.0.exe" -f $_.Hash.ToLower() } | Set-Content -Encoding ascii SHA256SUMS;`（与安装包同一目录）。
  4. 推送 tag（如 `v0.2.0`）并在 GitHub 创建正式 Release（不要勾选 Draft 或 Pre-release），上传 `Cove-Setup-x.y.z.exe` 与 `SHA256SUMS` 两个附件。
- 发布缺少 `SHA256SUMS` 或安装包内找不到对应校验记录时，更新会直接取消并提示原因，不会安装未校验的包。

## SFTP 文件传输

入口：「视图 → SFTP 文件传输」在右侧打开文件面板，面板跟随当前激活的 SSH 会话；切换到本地终端标签页时面板显示占位提示。

- 直接复用当前终端会话的底层 SSH 连接打开 SFTP 子系统通道，不重复认证；标签页关闭或会话断开时通道随之释放。
- 打开时显示远端登录用户的工作目录，支持双击进入文件夹、`↑` 返回上级、在路径框输入路径回车跳转、刷新目录。
- 上传：点击「上传文件」弹出系统多选对话框，将所选文件上传到当前远端目录，同名文件覆盖。
- 下载：点击文件行内「下载」或双击文件，弹出系统保存对话框，保存到所选本地路径。
- 管理：新建文件夹、重命名、删除；删除支持普通文件、符号链接与**空目录**，非空目录会被拒绝并提示先清空（不做递归删除，避免误删整棵目录树）。
- 前提：远端启用 SFTP 子系统（OpenSSH 默认启用 `sftp-server`）；已知限制：暂不支持目录上传/下载、断点续传与传输进度条。

## 文件传输（ZMODEM：rz / sz）

- 终端输出改为 base64 原始字节通道，前端经 `zmodem.js` 的 `Sentry` 分流：普通文本交给 xterm.js（UTF-8 流式解码），ZMODEM 协议字节交给会话处理，回包通过 `ConnectionService.SendInputBytes` 按会话串行写入远端 PTY，保证二进制帧不被破坏且严格保序。
- `zmodem.js` 的 Sentry 只识别 ZRQINIT（`sz` 下载），不识别 `rz` 发出的 ZRINIT；前端会自行扫描 `**\x18B1` 并调用 `Session.parse` 创建发送会话，同时仅当最近 1 分钟内提交过 `rz`/`sz` 命令时才接受 ZMODEM 握手，防止 `cat` 等输出伪造帧头。
- 远端执行 `rz`（上传到服务器）：弹出系统文件选择对话框（支持多选），选好后分片发送，状态栏显示进度；完成后自动向远端发送一次回车恢复 shell 提示符，不弹完成提示。
- 远端执行 `sz <文件>`（从服务器下载）：逐个文件弹出系统保存对话框，接收完成后写入所选路径。
- 同名文件覆盖由远端 `rz` 决定：需覆盖请执行 `rz -y`（或 `rz -bye`），否则 `lrzsz` 会把新文件重命名为 `文件名.0` 而不覆盖；也可在服务器 `~/.bashrc` 中加 `alias rz='rz -y'` 一劳永逸。客户端始终按原始文件名发送，远端跳过时前端会提示「远端跳过了 <文件名>」。
- 前提：远端 Linux 需安装 `lrzsz`（`yum install -y lrzsz;` 或 `apt install -y lrzsz;`）；`lrzsz` 不支持 tmux，请在普通 SSH 会话中执行；若远端使用 `rz -e` 等变体仍兼容。
- 已知限制：下载文件先完整缓存在内存再写盘，超大文件建议改用 SFTP 文件面板。
