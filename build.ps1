#Requires -Version 5.1
[CmdletBinding()]
param(
    [ValidateSet('amd64','arm64','386')]
    [string]$Arch = 'amd64',
    [switch]$Test,
    [switch]$Package
)

$ErrorActionPreference = 'Stop'
$previous = @{}
foreach ($name in 'GOOS','GOARCH','GOWORK','CGO_ENABLED') {
    $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

Push-Location -LiteralPath $PSScriptRoot
try {
    # 本机可能装的是 32 位 Go。只改变构建进程，不写用户的 go env 和 PATH。
    $env:GOOS = 'windows'
    $env:GOARCH = $Arch
    $env:GOWORK = 'off'
    $env:CGO_ENABLED = '0'
    if ($Test) {
        & go vet -mod=readonly ./...
        if ($LASTEXITCODE -ne 0) { throw 'go vet 失败' }
        & go test -mod=readonly -count=1 ./...
        if ($LASTEXITCODE -ne 0) { throw 'go test 失败' }
    }
    $dist = Join-Path $PSScriptRoot 'dist'
    $output = Join-Path $dist 'gwt.exe'
    & go build -mod=readonly -trimpath -o $output ./cmd/gwt
    if ($LASTEXITCODE -ne 0) { throw 'go build 失败' }
    # 安装包只包含本次构建的文件，不能把 dist 下可能存在的用户配置和日志带进去。
    $files = @($output)
    foreach ($name in 'install.cmd','install.ps1','README.md','LICENSE') {
        $target = Join-Path $dist $name
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot $name) -Destination $target -Force
        $files += $target
    }
    $example = Join-Path $dist 'config.example.json'
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'internal\config\defaults.json') -Destination $example -Force
    $files += $example
    Write-Output "已构建 windows/$Arch  $output"
    if ($Test) {
        & (Join-Path $PSScriptRoot 'tests\install.tests.ps1')
    }
    if ($Package) {
        $zip = Join-Path $dist "gwt-windows-$Arch.zip"
        Compress-Archive -LiteralPath $files -DestinationPath $zip -Force
        Write-Output "已生成安装包  $zip"
    }
} finally {
    Pop-Location
    foreach ($name in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previous[$name], 'Process')
    }
}
