#Requires -Version 5.1
# 用真实的 dist 入口完成安装和升级，所有写入都限制在临时用户目录。
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$dist = Join-Path (Split-Path -Parent $PSScriptRoot) 'dist'
$installer = Join-Path $dist 'install.cmd'
$temp = [IO.Path]::GetTempPath()
$root = Join-Path $temp ("gwt-install-" + [guid]::NewGuid())
$originalHome = $env:GWT_HOME
$originalPath = [Environment]::GetEnvironmentVariable('Path', 'User')

function Invoke-TestInstall {
    & $installer -NoPath
    if ($LASTEXITCODE -ne 0) { throw "安装失败，退出码 $LASTEXITCODE" }
}

function Assert-SameFile([string]$Left, [string]$Right) {
    if (-not [Linq.Enumerable]::SequenceEqual([IO.File]::ReadAllBytes($Left), [IO.File]::ReadAllBytes($Right))) {
        throw "文件内容不一致 $Left 和 $Right"
    }
}

[void][IO.Directory]::CreateDirectory($root)
try {
    $target = Join-Path $root '测试 [1] & user\.gwt'
    $env:GWT_HOME = $target
    $exe = Join-Path $target 'gwt.exe'
    $config = Join-Path $target 'config.json'
    Invoke-TestInstall
    Assert-SameFile $exe (Join-Path $dist 'gwt.exe')
    Assert-SameFile $config (Join-Path $dist 'config.example.json')

    $repo = Join-Path $root 'repo'
    & git init --quiet --template= $repo
    if ($LASTEXITCODE -ne 0) { throw '初始化测试仓库失败' }
    Push-Location -LiteralPath $repo
    try {
        $before = & $exe hooks --json | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or -not $before.'on-create'[0].enabled) { throw '默认 Hook 未启用' }
        $key = [IO.Path]::GetFullPath($repo).Replace('\', '/')
        $custom = "// 保留注释`n" + '{"extra":42,"projects":{"' + $key + '":{"on-create":[]}}}'
        [IO.File]::WriteAllText($config, $custom, [Text.Encoding]::UTF8)
        $after = & $exe hooks --json | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or $after.'on-create'[0].enabled) { throw '未读取修改后的外置配置' }
    } finally {
        Pop-Location
    }

    [IO.File]::WriteAllText($exe, 'old version')
    [IO.File]::WriteAllText((Join-Path $target 'gwt.ps1'), 'legacy')
    [IO.File]::WriteAllText((Join-Path $target 'gwt.cmd'), 'wrapper')
    [IO.File]::WriteAllText((Join-Path $target 'gwt.cmd.bak'), 'earlier')
    $hook = Join-Path $target 'hooks\on-create\custom.ps1'
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($hook))
    [IO.File]::WriteAllText($hook, 'custom')
    Invoke-TestInstall
    Invoke-TestInstall
    Assert-SameFile $exe (Join-Path $dist 'gwt.exe')
    if ([IO.File]::ReadAllText($config) -cne $custom -or [IO.File]::ReadAllText($hook) -cne 'custom') {
        throw '升级修改了用户配置或脚本'
    }
    if ([IO.File]::Exists((Join-Path $target 'gwt.ps1')) -or [IO.File]::Exists((Join-Path $target 'gwt.cmd')) -or
        [IO.File]::ReadAllText((Join-Path $target 'gwt.ps1.bak')) -cne 'legacy' -or
        [IO.File]::ReadAllText((Join-Path $target 'gwt.cmd.bak')) -cne 'earlier' -or
        [IO.File]::ReadAllText([IO.Directory]::GetFiles($target, 'gwt.cmd.*.bak')[0]) -cne 'wrapper') {
        throw '旧入口或备份处理错误'
    }

    $env:GWT_HOME = Join-Path $root '自定义目录'
    [void][IO.Directory]::CreateDirectory($env:GWT_HOME)
    $legacy = Join-Path $env:GWT_HOME 'config.defaults.json'
    [IO.File]::WriteAllText($legacy, '{"branchPrefix":"dev/"}')
    Invoke-TestInstall
    Assert-SameFile $legacy (Join-Path $env:GWT_HOME 'config.json')
    if ([Environment]::GetEnvironmentVariable('Path', 'User') -cne $originalPath) { throw '-NoPath 改动了用户 PATH' }
    Write-Output '已验证首次安装、外置配置生效、升级、重复安装、旧入口备份和 GWT_HOME。'
} finally {
    $env:GWT_HOME = $originalHome
    $resolved = (Resolve-Path -LiteralPath $root).ProviderPath
    if ([IO.Path]::GetDirectoryName($resolved) -eq (Resolve-Path -LiteralPath $temp).ProviderPath.TrimEnd('\') -and
        [IO.Path]::GetFileName($resolved) -eq [IO.Path]::GetFileName($root)) {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
