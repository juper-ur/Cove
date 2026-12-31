#Requires -Version 5.1
<#
.SYNOPSIS
    SSH Terminal 一键构建脚本（Windows）。

.DESCRIPTION
    为当前进程补齐 Git POSIX 工具、PowerShell 与 NSIS 的 PATH，然后依次执行：
    前端类型检查、Go 测试、golangci-lint、wails3 build、wails3 package。
    不会修改用户或系统环境变量。

.PARAMETER SkipChecks
    跳过前端类型检查、Go 测试与 golangci-lint，仅执行构建与打包。

.PARAMETER NoPackage
    只执行 wails3 build，不生成 NSIS 安装包。

.PARAMETER Install
    打包完成后静默安装新版本（要求应用当前未运行）。

.EXAMPLE
    .\build.ps1

.EXAMPLE
    .\build.ps1 -SkipChecks

.EXAMPLE
    .\build.ps1 -Install
#>
[CmdletBinding()]
param(
    [switch]$SkipChecks,
    [switch]$NoPackage,
    [switch]$Install
)

$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot

function Test-CommandExists {
    param([string]$Name)
    return $null -ne (Get-Command $Name -ErrorAction SilentlyContinue)
}

function Invoke-NativeStep {
    param(
        [string]$Name,
        [scriptblock]$Action
    )
    Write-Host "==> $Name" -ForegroundColor Cyan
    $global:LASTEXITCODE = 0
    & $Action
    if ($LASTEXITCODE -ne 0) {
        throw "$Name 失败（退出码 $LASTEXITCODE）"
    }
}

# 与手工构建一致：Git Bash 的 POSIX 工具优先，其后是用户/系统 PATH、PowerShell 与 NSIS。
$pathParts = New-Object System.Collections.Generic.List[string]
$gitUsrBin = 'C:\Program Files\Git\usr\bin'
if (Test-Path -LiteralPath $gitUsrBin) {
    $pathParts.Add($gitUsrBin)
}
foreach ($scope in @('User', 'Machine')) {
    $scopePath = [Environment]::GetEnvironmentVariable('Path', $scope)
    if ($scopePath) {
        $pathParts.Add($scopePath)
    }
}
$psDir = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0'
if (Test-Path -LiteralPath $psDir) {
    $pathParts.Add($psDir)
}
$nsisBin = Join-Path $env:USERPROFILE '.local\nsis-3.13\nsis-3.13\Bin'
if (Test-Path -LiteralPath $nsisBin) {
    $pathParts.Add($nsisBin)
}
$env:Path = $pathParts -join ';'

# GOROOT 以用户级变量为准，避免继承到旧版本 Go。
$userGoroot = [Environment]::GetEnvironmentVariable('GOROOT', 'User')
if ($userGoroot) {
    $env:GOROOT = $userGoroot
}

$required = @('go', 'wails3', 'npx')
if (-not $NoPackage) {
    $required += 'makensis'
}
$missing = @($required | Where-Object { -not (Test-CommandExists $_) })
if ($missing.Count -gt 0) {
    throw "缺少构建依赖：$($missing -join ', ')，请检查 PATH 或安装对应工具"
}

if (-not $SkipChecks) {
    Push-Location -LiteralPath 'frontend'
    try {
        Invoke-NativeStep '前端类型检查（npx tsc --noEmit）' { npx tsc --noEmit }
    } finally {
        Pop-Location
    }
    Invoke-NativeStep '后端单元测试（go test ./...）' { go test ./... }
    if (Test-CommandExists 'golangci-lint') {
        Invoke-NativeStep '静态检查（golangci-lint）' { golangci-lint run ./... }
    } else {
        Write-Warning '未找到 golangci-lint，跳过静态检查'
    }
}

$exePath = Join-Path $PSScriptRoot 'bin\ssh-terminal.exe'
$installerPath = Join-Path $PSScriptRoot 'bin\ssh-terminal-amd64-installer.exe'

Invoke-NativeStep '构建应用（wails3 build）' { wails3 build }
if (-not (Test-Path -LiteralPath $exePath)) {
    throw "构建完成但未找到产物：$exePath"
}
$exeItem = Get-Item -LiteralPath $exePath
Write-Host "构建产物：$($exeItem.FullName)（$([math]::Round($exeItem.Length / 1MB, 2)) MB）" -ForegroundColor Green

if (-not $NoPackage) {
    Invoke-NativeStep '打包安装包（wails3 package）' { wails3 package }
    if (-not (Test-Path -LiteralPath $installerPath)) {
        throw "打包完成但未找到安装包：$installerPath"
    }
    $installerItem = Get-Item -LiteralPath $installerPath
    Write-Host "安装包：$($installerItem.FullName)（$([math]::Round($installerItem.Length / 1MB, 2)) MB，$($installerItem.LastWriteTime)）" -ForegroundColor Green
}

if ($Install) {
    if ($NoPackage) {
        Write-Warning '指定了 -Install，但 -NoPackage 不会生成安装包，跳过安装'
    } else {
        $running = @(Get-Process -Name 'ssh-terminal' -ErrorAction SilentlyContinue)
        if ($running.Count -gt 0) {
            Write-Warning "检测到 ssh-terminal 正在运行（PID: $($running.Id -join ', ')），无法覆盖已安装文件，请先退出应用后重新执行 -Install"
        } else {
            Write-Host '==> 静默安装新版本' -ForegroundColor Cyan
            $installProc = Start-Process -FilePath $installerPath -ArgumentList '/S' -Wait -PassThru
            if ($installProc.ExitCode -ne 0) {
                throw "安装失败（退出码 $($installProc.ExitCode)）"
            }
            $installDir = Join-Path $env:LOCALAPPDATA 'Programs\SSH Terminal'
            $installedExe = Join-Path $installDir 'ssh-terminal.exe'
            if (-not (Test-Path -LiteralPath $installedExe)) {
                throw "安装完成但未找到已安装程序：$installedExe"
            }
            $hashMatch = (Get-FileHash -LiteralPath $exePath -Algorithm SHA256).Hash -eq (Get-FileHash -LiteralPath $installedExe -Algorithm SHA256).Hash
            if (-not $hashMatch) {
                throw '安装后的 ssh-terminal.exe 与构建产物哈希不一致'
            }
            Write-Host "安装成功：$installedExe（SHA256 与构建产物一致）" -ForegroundColor Green
        }
    }
}

Write-Host '全部完成。' -ForegroundColor Green
