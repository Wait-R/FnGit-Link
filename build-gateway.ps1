#Requires -Version 7.3
[CmdletBinding()]
param([string] $Fnpack = "$PSScriptRoot\.tools\fnpack.exe")
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location -LiteralPath $PSScriptRoot
$go = Join-Path $PSScriptRoot '.tools\go\bin\go.exe'
if (!(Test-Path -LiteralPath $go)) { $go = (Get-Command go.exe).Source }
if (!(Test-Path -LiteralPath $Fnpack)) {
    if ($PSBoundParameters.ContainsKey('Fnpack')) { throw '请指定有效的 fnpack.exe 路径' }
    $Fnpack = (Get-Command fnpack.exe).Source
}
$Fnpack = (Resolve-Path -LiteralPath $Fnpack).Path
$version = ((Get-Content standalone/package/manifest | Select-String '^version=').Line -split '=')[1]
if ($version -notmatch '^\d+(\.\d+){2}(-\d+)?$') { throw '版本格式错误' }
# 每次用独立空目录组包，避免引入上次产物或旧应用文件。
$stage = Join-Path $PSScriptRoot ('build\fngateway-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $stage, 'dist' | Out-Null
Copy-Item -Path standalone/package/* -Destination $stage -Recurse
foreach ($step in @('install_init','install_callback','uninstall_init','uninstall_callback','upgrade_init','upgrade_callback','config_init','config_callback')) {
    if ($step -eq 'upgrade_callback') {
        Copy-Item -LiteralPath "$stage\cmd\install_callback" -Destination "$stage\cmd\upgrade_callback"
    }
    if (Test-Path -LiteralPath "$stage\cmd\$step") { continue }
    Set-Content -LiteralPath "$stage\cmd\$step" -Value "#!/bin/bash`nexit 0`n" -NoNewline -Encoding utf8NoBOM
}
Get-ChildItem -Path "$stage\cmd" -File | ForEach-Object {
    $content = (Get-Content -LiteralPath $_.FullName -Raw).Replace("`r`n","`n")
    [System.IO.File]::WriteAllText($_.FullName,$content,[System.Text.UTF8Encoding]::new($false))
}
$original = $env:GOOS,$env:GOARCH,$env:CGO_ENABLED
try {
    $env:GOOS='windows'
    $env:GOARCH='amd64'
    $env:CGO_ENABLED='0'
    & $go run ./cmd/icon $stage gateway
    $engine = Join-Path $PSScriptRoot 'build\gateway-engine.exe'
    $desktop = Join-Path $PSScriptRoot 'dist\FnGateway.exe'
    $package = Join-Path $PSScriptRoot "dist\fngateway-$version-x86.fpk"
    & $go build -buildvcs=false -trimpath -ldflags '-s -w' -o $engine ./cmd/helper
    & "$PSScriptRoot/desktop/build-windows.ps1" -Gateway -Engine $engine -OutFile $desktop -Icon "$stage/ICON_256.PNG"
    New-Item -ItemType Directory -Path "$stage\app\helpers" | Out-Null
    Copy-Item -LiteralPath $desktop -Destination "$stage\app\helpers"
    $env:GOOS='linux'
    & $go build -buildvcs=false -trimpath -ldflags "-s -w -X main.release=$version" -o "$stage\app\fngateway" ./cmd/nas
    Push-Location -LiteralPath $stage
    try {
        & $Fnpack build --nosign
        Copy-Item -LiteralPath 'fngateway.fpk' -Destination $package -Force
    } finally { Pop-Location }
} finally {
    $env:GOOS,$env:GOARCH,$env:CGO_ENABLED = $original
}
Get-FileHash -LiteralPath $desktop,$package -Algorithm SHA256 | Format-List Path,Hash
