#Requires -Version 7.3
# 仅构建 Fn统一网关 Windows 客户端，不需要 fnpack，也不改动飞牛清单或生成 FPK。
[CmdletBinding()]
param(
    [string] $Version = '',
    [string] $OutDir = '',
    [string] $Engine = '',
    [string] $Icon = '',
    [switch] $NoCopyDistRoot
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location -LiteralPath $PSScriptRoot
. "$PSScriptRoot/standalone/release-checks.ps1"
$revision = if (!$Engine -and !$Icon) { Get-GatewayBuildRevision } else { '' }
if (-not $Version) { $Version = (Get-Content -LiteralPath 'standalone/windows-version.txt' -Raw).Trim() }
if ($Version -notmatch '^[0-9]{1,4}([.][0-9]{1,4}){2}(-[0-9]{1,4})?$') { throw 'Windows 客户端版本格式错误' }
$go = Join-Path $PSScriptRoot '.tools\go\bin\go.exe'
if (!(Test-Path -LiteralPath $go)) { $go = (Get-Command go.exe).Source }
# 在仓库根目录执行 Go 命令；产物先落到被忽略且可写的 .tools 暂存目录，再复制到目标位置。
$run = Join-Path $PSScriptRoot ('.tools\gw-win-build\run-' + [guid]::NewGuid().ToString('N'))
$run = [IO.Path]::GetFullPath($run)
New-Item -ItemType Directory -Force -Path $run, (Join-Path $run 'icon'), (Join-Path $run 'out'), 'dist' | Out-Null
try {
    if (-not $Icon) {
        & $go run ./cmd/icon (Join-Path $run 'icon') gateway
        if ($LASTEXITCODE -ne 0) { throw '图标生成失败' }
        $Icon = Join-Path $run 'icon\ICON_256.PNG'
    }
    if (-not $Engine) {
        $Engine = Join-Path $run 'out\engine.exe'
        & $go build -buildvcs=false -trimpath -ldflags "-s -w -X fngitlink/internal/client.gatewayRelease=$Version" -o $Engine ./cmd/helper
        if ($LASTEXITCODE -ne 0) { throw '客户端引擎构建失败' }
    }
    $desktop = Join-Path $run 'out\FnGateway.exe'
    & "$PSScriptRoot/desktop/build-windows.ps1" -Gateway -Version $Version -Engine $Engine -OutFile $desktop -Icon $Icon
    if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $desktop)) { throw 'Windows 界面构建失败' }
    $info = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($desktop)
    if ($info.CompanyName -cne 'Rain' -or $info.ProductName -cne 'Fn统一网关' -or $info.ProductVersion -cne $Version) {
        throw 'Windows 客户端署名、应用名称或版本与发布信息不符'
    }
    if (-not $OutDir) { $OutDir = Join-Path $PSScriptRoot "dist\windows\$Version" }
    New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
    $name = "FnGateway-$Version-windows-x64.exe"
    $target = Join-Path $OutDir $name
    Copy-Item -LiteralPath $desktop -Destination $target -Force
    if (-not $NoCopyDistRoot) { Copy-Item -LiteralPath $desktop -Destination (Join-Path $PSScriptRoot 'dist\FnGateway.exe') -Force }
    $item = Get-Item -LiteralPath $target
    $hash = (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash.ToLowerInvariant()
    if (!$revision -or (Get-GatewayBuildRevision) -cne $revision) { $revision = '' }
    @{ Commit=$revision; Version=$Version; SHA256=$hash } | ConvertTo-Json |
        Set-Content -LiteralPath "$target.build.json" -Encoding utf8NoBOM
    Write-Host "已构建 Windows 客户端 $Version，文件 $name，字节数 $($item.Length)"
    Write-Host "SHA-256 $hash"
    [pscustomobject]@{ Version = $Version; File = $target; Name = $name; Size = $item.Length; SHA256 = $hash }
} finally {
    Remove-Item -LiteralPath $run -Recurse -Force -ErrorAction SilentlyContinue
}
