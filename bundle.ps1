#Requires -Version 7.3
[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location -LiteralPath $PSScriptRoot
$go = Join-Path $PSScriptRoot '.tools\go\bin\go.exe'
if (!(Test-Path -LiteralPath $go)) { $go = (Get-Command go.exe).Source }
$version = ((Get-Content package/manifest | Select-String '^version=').Line -split '=')[1]
$artifacts = @('dist/FnGit-Link.exe','dist/fngit-link-linux-amd64',"dist/fngitlink-$version-x86.fpk")
foreach($item in $artifacts) {
    if (!(Test-Path -LiteralPath $item -PathType Leaf)) {throw "Missing build output $item"}
}
$oldGoOS = $env:GOOS
$oldGoArch = $env:GOARCH
$oldCgo = $env:CGO_ENABLED
try {
    $env:GOARCH='amd64'
    $env:CGO_ENABLED='0'
    $modules = foreach($target in @('linux','windows')) {
        $env:GOOS=$target
        $targets = @('./cmd/helper')
        if ($target -eq 'linux') { $targets += './cmd/nas' }
        & $go list -deps -f '{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}' @targets
    }
    $goRoot = & $go env GOROOT
    $goVersion = & $go env GOVERSION
    $notices = @("FnGit Link $version", "Third-party software notices", '', "Go $goVersion", "https://go.dev/dl/", (Get-Content -Raw -LiteralPath "$goRoot/LICENSE"), (Get-Content -Raw -LiteralPath "$goRoot/PATENTS"))
    foreach($row in $modules | Sort-Object -Unique) {
        if (!$row -or $row.StartsWith('fngitlink|')) {continue}
        $mod, $v, $dir = $row.Split('|')
        $files = Get-ChildItem -LiteralPath $dir -File | Where-Object Name -Match '^(LICENSE|COPYING|NOTICE|COPYRIGHT|PATENTS)' | Sort-Object Name
        if (!$files) {throw "Missing license for $mod"}
        $notices += @('', '------------------------------------------------', "$mod $v", "https://pkg.go.dev/$mod@$v")
        if($mod -eq 'github.com/hashicorp/yamux') {
            $notices += "Unmodified MPL 2.0 source code available at https://github.com/hashicorp/yamux/tree/$v"
        }
        foreach($item in $files) { $notices += (Get-Content -LiteralPath $item.FullName -Raw) }
    }
    $notices += @('','Microsoft Edge WebView2 SDK 1.0.2903.40 (x64)','Microsoft.Web.WebView2.Core.dll, Microsoft.Web.WebView2.Wpf.dll, WebView2Loader.dll','Copyright Microsoft Corporation. All rights reserved.','https://www.nuget.org/packages/Microsoft.Web.WebView2/1.0.2903.40/license','The Microsoft Edge WebView2 Runtime is installed separately.')
    # 与仓库中的文本统一为 LF。只写入 dist，避免归档时覆盖工作区里的编辑。
    $noticeText = (($notices -join "`n") + "`n").ReplaceLineEndings("`n")
    Set-Content -NoNewline -Encoding utf8NoBOM -LiteralPath dist/THIRD-PARTY-NOTICES.txt -Value $noticeText
    if (!(Test-Path -LiteralPath THIRD-PARTY-NOTICES.txt) -or
        (Get-Content -LiteralPath THIRD-PARTY-NOTICES.txt -Raw).ReplaceLineEndings("`n") -cne $noticeText) {
        Write-Warning '第三方声明与仓库不同，请核对 dist/THIRD-PARTY-NOTICES.txt 的版本与依赖后同步仓库。'
    }
} finally {
    $env:GOOS = $oldGoOS
    $env:GOARCH = $oldGoArch
    $env:CGO_ENABLED = $oldCgo
}
$kitVersion = $version
$kit = "dist/FnGit-Link-$kitVersion.zip"
$source = "dist/FnGit-Link-$kitVersion-source.zip"
$artifacts += @('README.md','dist/THIRD-PARTY-NOTICES.txt')
$docs = @(Get-ChildItem -LiteralPath docs -Filter '*.md' -File | Sort-Object Name | ForEach-Object { "docs/$($_.Name)" })
($artifacts + $docs) | ForEach-Object {
    $hash = Get-FileHash -Algorithm SHA256 -LiteralPath $_
    $hash.Hash.ToLowerInvariant() + '  ' + ($_ -replace '^dist/', '')
} | Set-Content -LiteralPath dist/SHA256SUMS.txt -Encoding utf8NoBOM
Compress-Archive -LiteralPath ($artifacts + @('docs','dist/SHA256SUMS.txt')) -DestinationPath $kit -Force
Compress-Archive -LiteralPath @('cmd','desktop','internal','package','docs','build.ps1','bundle.ps1','go.mod','go.sum','README.md','.gitattributes','.gitignore','dist/THIRD-PARTY-NOTICES.txt') -DestinationPath $source -Force
Get-FileHash -LiteralPath $kit,$source | Format-List
