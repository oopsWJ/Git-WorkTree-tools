#Requires -Version 5.1
[CmdletBinding()]
param([switch]$NoPath)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Test-GwtPathEntry([string]$PathValue, [string]$Directory) {
    foreach ($entry in $PathValue.Split(';')) {
        $expanded = [Environment]::ExpandEnvironmentVariables($entry.Trim().Trim('"'))
        if ($expanded.Replace('/', '\').TrimEnd('\') -eq $Directory.TrimEnd('\')) { return $true }
    }
    return $false
}

function Add-GwtUserPath([string]$Directory) {
    # 直接读取未展开的 PATH，保留 %USERPROFILE% 等引用和原有注册表值类型。
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
    try {
        if ($key -and (Test-GwtPathEntry ($key.GetValue('Path', '')) $Directory)) { return }
    } finally {
        if ($key) { $key.Dispose() }
    }
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    try {
        $raw = $key.GetValue('Path', $null, 'DoNotExpandEnvironmentNames')
        $kind = if ($null -eq $raw) { 'ExpandString' } else { $key.GetValueKind('Path') }
        if ($kind -notin 'String','ExpandString') { throw '用户 PATH 不是字符串，已保留原值。' }
        $newPath = if ($raw) { "$Directory;$raw" } else { $Directory }
        $key.SetValue('Path', $newPath, $kind)
    } finally {
        $key.Dispose()
    }

    # 让资源管理器启动的新终端看到更新。已打开的终端仍继承各自的环境。
    try {
        if (-not ('Gwt.EnvironmentNotice' -as [type])) {
            Add-Type -Namespace Gwt -Name EnvironmentNotice -MemberDefinition @'
[System.Runtime.InteropServices.DllImport("user32.dll", CharSet = System.Runtime.InteropServices.CharSet.Unicode)]
public static extern IntPtr SendMessageTimeout(IntPtr window, uint message, UIntPtr wParam,
    string lParam, uint flags, uint timeout, out UIntPtr result);
'@
        }
        $result = [UIntPtr]::Zero
        $sent = [Gwt.EnvironmentNotice]::SendMessageTimeout([IntPtr]0xffff, 0x1a, [UIntPtr]::Zero,
            'Environment', 2, 2000, [ref]$result)
        if ($sent -eq [IntPtr]::Zero) { Write-Warning 'PATH 已写入，若新终端未生效请注销后重新登录。' }
    } catch {
        Write-Warning "PATH 已写入，通知桌面刷新失败。$($_.Exception.Message)"
    }
}

function Install-GwtExecutable([string]$Source, [string]$Destination) {
    $exists = [IO.File]::Exists($Destination)
    if ($exists -and [Linq.Enumerable]::SequenceEqual([IO.File]::ReadAllBytes($Source), [IO.File]::ReadAllBytes($Destination))) {
        return
    }
    # 同目录替换，复制中断或旧进程占用时不截断正在使用的 gwt.exe。
    $temp = "$Destination.$([guid]::NewGuid()).tmp"
    try {
        [IO.File]::Copy($Source, $temp)
        if ($exists) {
            [IO.File]::Replace($temp, $Destination, [NullString]::Value)
        } else {
            [IO.File]::Move($temp, $Destination)
        }
    } finally {
        if ([IO.File]::Exists($temp)) { [IO.File]::Delete($temp) }
    }
}

if (-not (Get-Command git.exe -CommandType Application -ErrorAction SilentlyContinue)) {
    throw '请先安装 Git for Windows 并将 git.exe 加入 PATH。'
}
$gwtHome = Join-Path $env:USERPROFILE '.gwt'
if ($env:GWT_HOME) {
    # 相对路径会随工作区变化，导致全局命令与运行时配置指向不同位置。
    if ($env:GWT_HOME -notmatch '^(?:[A-Za-z]:[\\/]|[\\/]{2})') { throw '安装时请将 GWT_HOME 设为绝对路径。' }
    $gwtHome = [IO.Path]::GetFullPath($env:GWT_HOME)
}
if ($gwtHome.Contains(';') -or $gwtHome -eq [IO.Path]::GetPathRoot($gwtHome)) {
    throw "不支持的安装目录 $gwtHome"
}

$sourceDir = $PSScriptRoot
if (Test-Path -LiteralPath (Join-Path $PSScriptRoot 'go.mod') -PathType Leaf) {
    & (Join-Path $PSScriptRoot 'build.ps1')
    $sourceDir = Join-Path $PSScriptRoot 'dist'
}
$source = Join-Path $sourceDir 'gwt.exe'
$example = Join-Path $sourceDir 'config.example.json'
if (-not [IO.File]::Exists($source) -or -not [IO.File]::Exists($example)) {
    throw '安装文件不完整，请解压完整的安装包或在源码目录执行 install.cmd。'
}
$null = & $source help
if ($LASTEXITCODE -ne 0) { throw "无法运行 $source，请检查安装包的 CPU 架构。" }

$exe = Join-Path $gwtHome 'gwt.exe'
$config = Join-Path $gwtHome 'config.json'
[void][IO.Directory]::CreateDirectory($gwtHome)
if (-not [IO.File]::Exists($config)) {
    # 只有旧版默认配置时沿用它，避免新模板覆盖当前生效的默认值。
    $legacy = Join-Path $gwtHome 'config.defaults.json'
    if ([IO.File]::Exists($legacy)) { $example = $legacy }
    [IO.File]::Copy($example, $config)
    Write-Output "已创建配置  $config"
} else {
    Write-Output "保留原配置  $config"
}
Install-GwtExecutable $source $exe

# PowerShell 会优先匹配 .ps1，部分机器的 PATHEXT 还会优先匹配 .cmd。
foreach ($name in 'gwt.cmd','gwt.ps1') {
    $entry = Join-Path $gwtHome $name
    if (-not [IO.File]::Exists($entry)) { continue }
    $backup = "$entry.bak"
    if (Test-Path -LiteralPath $backup) { $backup = "$entry.$([guid]::NewGuid()).bak" }
    [IO.File]::Move($entry, $backup)
    Write-Output "已备份旧入口  $backup"
}

if (-not $NoPath) {
    Add-GwtUserPath $gwtHome
    if (-not (Test-GwtPathEntry $env:Path $gwtHome)) { $env:Path = "$gwtHome;$env:Path" }
    Write-Output '请在新终端运行 gwt help。'
}
Write-Output "已安装  $exe"
