#Requires -Version 7.3
[CmdletBinding()]
param(
    [string] $Fnpack = "$PSScriptRoot\.tools\fnpack.exe",
    [switch] $Sign,
    [string] $BuiltinExe = ''
)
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
if ($version -notmatch '^[0-9]{1,4}([.][0-9]{1,4}){2}(-[0-9]{1,4})?$') { throw '飞牛端版本格式错误' }
$winVersion = (Get-Content -LiteralPath 'standalone/windows-version.txt' -Raw).Trim()
if ($winVersion -notmatch '^[0-9]{1,4}([.][0-9]{1,4}){2}(-[0-9]{1,4})?$') { throw 'Windows 客户端版本格式错误' }
# 每次用独立暂存目录组包，避免引入上次产物或旧应用文件。Go 在部分工作树中不能直接向仓库目录写入，
# 因此暂存放在被忽略的 .tools 下，打包完成后只复制最终产物到 dist。
$stage = Join-Path $PSScriptRoot ('.tools\gw-stage\' + [guid]::NewGuid().ToString('N'))
$stage = [IO.Path]::GetFullPath($stage)
New-Item -ItemType Directory -Force -Path $stage, 'dist' | Out-Null
Copy-Item -Path standalone/package/* -Destination $stage -Recurse
foreach ($step in @('install_init','install_callback','uninstall_init','uninstall_callback','upgrade_init','upgrade_callback','config_init','config_callback')) {
    if ($step -eq 'upgrade_callback') {
        Copy-Item -LiteralPath "$stage\cmd\install_callback" -Destination "$stage\cmd\upgrade_callback"
    }
    if (Test-Path -LiteralPath "$stage\cmd\$step") { continue }
    Set-Content -LiteralPath "$stage\cmd\$step" -Value "#!/bin/bash
exit 0
" -NoNewline -Encoding utf8NoBOM
}
Get-ChildItem -Path "$stage\cmd" -File | ForEach-Object {
    $content = (Get-Content -LiteralPath $_.FullName -Raw).Replace("`r`n","`n")
    [System.IO.File]::WriteAllText($_.FullName,$content,[System.Text.UTF8Encoding]::new($false))
}
$original = $env:GOOS,$env:GOARCH,$env:CGO_ENABLED
try {
    $env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
    & $go run ./cmd/icon $stage gateway
    if ($LASTEXITCODE -ne 0) { throw '图标生成失败' }
    $package = Join-Path $PSScriptRoot "dist\fngateway-$version-x86.fpk"
    New-Item -ItemType Directory -Path "$stage\app\helpers" | Out-Null
    $stagedDesktop = Join-Path $stage 'app\helpers\FnGateway.exe'
    if ($BuiltinExe) {
        if (!(Test-Path -LiteralPath $BuiltinExe)) { throw '找不到指定的内置客户端' }
        $BuiltinExe = (Resolve-Path -LiteralPath $BuiltinExe).Path
        $info = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($BuiltinExe)
        if ($info.CompanyName -cne 'Rain' -or $info.ProductName -cne 'Fn统一网关' -or $info.ProductVersion -cne $winVersion) {
            throw '指定内置客户端的署名、应用名称或版本与 standalone/windows-version.txt 不符'
        }
        Copy-Item -LiteralPath $BuiltinExe -Destination $stagedDesktop -Force
        $builtinSource = $BuiltinExe
        $distRoot = Join-Path $PSScriptRoot 'dist\FnGateway.exe'
        Copy-Item -LiteralPath $BuiltinExe -Destination $distRoot -Force
    } else {
        $engine = Join-Path $stage 'engine.exe'
        & $go build -buildvcs=false -trimpath -ldflags "-s -w -X fngitlink/internal/client.gatewayRelease=$winVersion" -o $engine ./cmd/helper
        if ($LASTEXITCODE -ne 0) { throw '客户端引擎构建失败' }
        $win = & "$PSScriptRoot/build-windows-gateway.ps1" -Version $winVersion -Engine $engine -OutDir (Join-Path $PSScriptRoot "dist\windows\$winVersion")
        if ($LASTEXITCODE -ne 0 -or !$win -or !(Test-Path -LiteralPath $win.File)) { throw 'Windows 客户端构建失败' }
        Copy-Item -LiteralPath $win.File -Destination $stagedDesktop -Force
        $builtinSource = (Resolve-Path -LiteralPath $win.File).Path
        $distRoot = Join-Path $PSScriptRoot 'dist\FnGateway.exe'
        Copy-Item -LiteralPath $win.File -Destination $distRoot -Force
    }
    $env:GOOS='linux'
    & $go build -buildvcs=false -trimpath -ldflags "-s -w -X main.release=$version -X fngitlink/internal/gateway.BuiltinClientRelease=$winVersion" -o "$stage\app\fngateway" ./cmd/nas
    if ($LASTEXITCODE -ne 0) { throw '飞牛端构建失败' }
    Push-Location -LiteralPath $stage
    try {
        # 只使用 fnpack 已配置的证书。要求签名时，失败就停止，不降级为未签名包。
        if ($Sign) { & $Fnpack build } else { & $Fnpack build --nosign }
        if ($LASTEXITCODE -ne 0) { throw 'fnpack 打包失败' }
        Copy-Item -LiteralPath 'fngateway.fpk' -Destination $package -Force
    } finally { Pop-Location }
    $builtinHash = (Get-FileHash -LiteralPath $stagedDesktop -Algorithm SHA256).Hash.ToLowerInvariant()
    $meta = [pscustomobject]@{
        fnosVersion = $version
        builtinClientVersion = $winVersion
        builtinClientName = "FnGateway-$winVersion-windows-x64.exe"
        builtinClientSHA256 = $builtinHash
        builtinClientSize = (Get-Item -LiteralPath $stagedDesktop).Length
        builtinClientSource = $builtinSource
    }
    $metaPath = Join-Path $PSScriptRoot "dist\fngateway-$version-x86.build.json"
    $meta | ConvertTo-Json | Set-Content -LiteralPath $metaPath -Encoding utf8NoBOM
    Write-Host "飞牛端 $version（内置 Windows 客户端 $winVersion）"
    Get-FileHash -LiteralPath $distRoot,$package -Algorithm SHA256 | Format-List Path,Hash | Out-String | Write-Host
} finally {
    $env:GOOS,$env:GOARCH,$env:CGO_ENABLED = $original
    Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
}
