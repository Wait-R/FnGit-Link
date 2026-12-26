[CmdletBinding()]
param([string] $Fnpack = "$PSScriptRoot\.tools\fnpack.exe")
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location -LiteralPath $PSScriptRoot
$go = Join-Path $PSScriptRoot '.tools\go\bin\go.exe'
if (!(Test-Path -LiteralPath $go)) { $go = (Get-Command go.exe).Source }
if (!(Test-Path -LiteralPath $Fnpack)) { throw 'Use build.ps1 -Fnpack <path to official fnpack.exe>' }
$Fnpack = (Resolve-Path -LiteralPath $Fnpack).Path
$version = ((Get-Content package/manifest | Select-String '^version=').Line -split '=')[1]
$stage = Join-Path $PSScriptRoot 'build\fngitlink'
New-Item -ItemType Directory -Force -Path $stage, 'dist' | Out-Null
Copy-Item -Path package/* -Destination $stage -Recurse -Force
foreach ($step in @('install_init','install_callback','uninstall_init','uninstall_callback','upgrade_init','upgrade_callback','config_init','config_callback')) {
    Set-Content -LiteralPath "$stage\cmd\$step" -Value "#!/bin/bash`nexit 0`n" -NoNewline -Encoding utf8NoBOM
}
Get-ChildItem -Path "$stage\cmd" -File | ForEach-Object {
    $content = (Get-Content -LiteralPath $_.FullName -Raw).Replace("`r`n","`n")
    [System.IO.File]::WriteAllText($_.FullName,$content,[System.Text.UTF8Encoding]::new($false))
}
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
& $go run ./cmd/icon $stage
if ($LASTEXITCODE) { throw 'Icon build failed' }
foreach ($os in @('windows','linux')) {
    $env:GOOS=$os
    $outFile=if($os -eq 'windows'){'dist/FnGit-Link.exe'}else{'dist/fngit-link-linux-amd64'}
    & $go build -trimpath -ldflags '-s -w' -o $outFile ./cmd/helper
    if($LASTEXITCODE){ throw 'Helper build failed' }
}
& $go build -trimpath -ldflags '-s -w' -o "$stage\app\fngitlink" ./cmd/nas
if ($LASTEXITCODE){ throw 'NAS build failed' }
Push-Location -LiteralPath $stage
try {
    & $Fnpack build --nosign
    if ($LASTEXITCODE) { throw 'fnpack build failed' }
    Copy-Item -LiteralPath 'fngitlink.fpk' -Destination "$PSScriptRoot\dist\fngitlink-$version-x86.fpk" -Force
} finally { Pop-Location }
Get-ChildItem -File -Path dist | Select-Object Name, Length
