#Requires -Version 7.3
# Fn统一网关 Windows 独立发布脚本。
# 默认只构建/生成并经生产公钥验证本地发布目录，不上传、不创建标签。
# 正式公开发布前必须由发布者确认发布范围与签名安排，只有明确传入 -Publish 才会创建 GitHub Release。
[CmdletBinding()]
param(
    [string] $Version = '',
    [string] $MinFnOS = '0.3.0',
    [string] $NotesFile = '',
    [string] $KeyFile = '',
    [string] $Exe = '',
    [string] $Commit = '',
    [switch] $Build,
    [switch] $Publish
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location -LiteralPath $PSScriptRoot
. "$PSScriptRoot/standalone/release-checks.ps1"
$repo = 'Wait-R/FnGit-Link'
$branch = 'fn-gateway'
if (-not $Version) { $Version = (Get-Content -LiteralPath 'standalone/windows-version.txt' -Raw).Trim() }
if ($Version -notmatch '^[0-9]{1,4}([.][0-9]{1,4}){2}(-[0-9]{1,4})?$') { throw 'Windows 客户端版本格式错误' }
if ($MinFnOS -notmatch '^[0-9]{1,4}([.][0-9]{1,4}){2}(-[0-9]{1,4})?$') { throw '最低飞牛版本格式错误' }
$tag = "gateway-windows-v$Version"
if (-not $NotesFile) { throw '请用 -NotesFile 指定中文更新说明文本文件' }
if (!(Test-Path -LiteralPath $NotesFile)) { throw '找不到更新说明文件' }
$NotesFile = (Resolve-Path -LiteralPath $NotesFile).Path
if (-not $KeyFile) { $KeyFile = Join-Path $PSScriptRoot '.tools\release-key\ed25519.key' }
if (!(Test-Path -LiteralPath $KeyFile)) {
    throw "找不到发布签名私钥。请由发布者在仓库外生成并妥善保管：go run ./cmd/release keygen -private <仓库外路径> -public internal/release/trusted_ed25519.pub（更换公钥需双端同步升级）。"
}
$KeyFile = (Resolve-Path -LiteralPath $KeyFile).Path
$go = Join-Path $PSScriptRoot '.tools\go\bin\go.exe'
if (!(Test-Path -LiteralPath $go)) { $go = (Get-Command go.exe).Source }
$remote = git remote get-url origin
if ($remote -notmatch '^(https://github\.com/|git@github\.com:)Wait-R/FnGit-Link(\.git)?$') { throw '远端不是目标仓库 Wait-R/FnGit-Link' }
$current = (git rev-parse --abbrev-ref HEAD).Trim()
if ($current -ne $branch) { throw "只能在 $branch 分支准备 Windows 发布，当前为 $current" }
$dirty = git status --porcelain --untracked-files=no
if ($dirty) {
    throw '工作区有已跟踪文件的未提交修改，请先完成提交'
}
$head = (git rev-parse HEAD).Trim()
if (-not $Commit) { $Commit = $head }
$Commit = (git rev-parse --verify --end-of-options "$Commit^{commit}").Trim()
if ($Commit -cne $head) { throw '发布提交必须与当前检出的源码一致' }
# 核对提交确实在远端开发分支历史中。
$refspec = 'refs/heads/' + $branch + ':refs/remotes/origin/' + $branch
git fetch origin $refspec | Out-Null
if ($LASTEXITCODE -ne 0) { throw '无法核对远端开发分支' }
$PSNativeCommandUseErrorActionPreference = $false
git merge-base --is-ancestor $Commit "refs/remotes/origin/$branch"
$ancestor = $LASTEXITCODE
$PSNativeCommandUseErrorActionPreference = $true
if ($ancestor -ne 0) { throw '指定的提交尚未推送到远端开发分支' }
if (-not $Exe) {
    if (-not $Build -and !(Test-Path -LiteralPath "dist\windows\$Version\FnGateway-$Version-windows-x64.exe")) {
        $Build = $true
    }
    if ($Build) {
        if (-not $env:FNGIT_WEBVIEW_SDK -and (Test-Path -LiteralPath '.tools\Microsoft.Web.WebView2.1.0.2903.40')) {
            $env:FNGIT_WEBVIEW_SDK = (Resolve-Path -LiteralPath '.tools\Microsoft.Web.WebView2.1.0.2903.40').Path
        }
        $built = & "$PSScriptRoot/build-windows-gateway.ps1" -Version $Version
        if ($LASTEXITCODE -ne 0 -or !$built -or !(Test-Path -LiteralPath $built.File)) { throw 'Windows 客户端构建失败' }
        $Exe = $built.File
    } else {
        $Exe = Join-Path $PSScriptRoot "dist\windows\$Version\FnGateway-$Version-windows-x64.exe"
    }
}
if (!(Test-Path -LiteralPath $Exe)) { throw '找不到 Windows 安装包' }
$Exe = (Resolve-Path -LiteralPath $Exe).Path
$proof = $null
$requiredCommit = ''
if ($Publish) {
    if ((Get-GatewayBuildRevision) -cne $Commit) { throw '当前源码尚未完整提交' }
    $requiredCommit = $Commit
    $proof = Get-Content -LiteralPath "$Exe.build.json" -Raw | ConvertFrom-Json
}
Assert-GatewayBinary $Exe $Version $requiredCommit $proof
$out = Join-Path $PSScriptRoot "dist\windows\$Version"
New-Item -ItemType Directory -Force -Path $out | Out-Null
# 签名工具先在被忽略的 .tools 暂存目录生成清单（部分受限工作树中 Go 程序无法直接在其中创建新文件），
# 校验通过后再复制到 dist 发布目录。
$stage = Join-Path $PSScriptRoot ('.tools\release-stage\' + $Version + '-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $stage | Out-Null
$name = "FnGateway-$Version-windows-x64.exe"
$stageExe = Join-Path $stage $name
Copy-Item -LiteralPath $Exe -Destination $stageExe -Force
Assert-GatewayBinary $stageExe $Version $requiredCommit $proof
& $go run ./cmd/release manifest -exe $stageExe -version $Version -min-fnos $MinFnOS -notes-file $NotesFile -out $stage -key $KeyFile
if ($LASTEXITCODE -ne 0) { throw '生成签名清单失败' }
& $go run ./cmd/release verify -dir $stage -version $Version
if ($LASTEXITCODE -ne 0) { throw '本地发布清单与生产公钥验证不一致' }
foreach ($item in $name,'update.json','update.json.sig','SHA256SUMS.txt') {
    Copy-Item -LiteralPath (Join-Path $stage $item) -Destination (Join-Path $out $item) -Force
}
Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
$Exe = Join-Path $out $name
$assets = @($Exe, (Join-Path $out 'update.json'), (Join-Path $out 'update.json.sig'), (Join-Path $out 'SHA256SUMS.txt'))
Write-Host "本地发布目录已生成：$out"
Write-Host "版本 $Version  标签 $tag  提交 $Commit  最低飞牛端 $MinFnOS"
if (-not $Publish) {
    Write-Host '未上传任何内容。确认发布范围、签名安排和附件指纹后，再显式使用 -Publish 创建 GitHub Release。'
    exit 0
}
if (!(Get-Command gh -ErrorAction SilentlyContinue)) { throw '未找到 GitHub CLI（gh），无法上传' }
$remoteTag = git ls-remote --tags origin "refs/tags/$tag"
if ($LASTEXITCODE -ne 0) { throw '无法核对远端标签' }
if ($remoteTag) { throw "远端已存在标签 $tag，拒绝覆盖已发布版本" }
$PSNativeCommandUseErrorActionPreference = $false
$existing = gh release view $tag --repo $repo 2>$null
$existsCode = $LASTEXITCODE
$PSNativeCommandUseErrorActionPreference = $true
if ($existsCode -eq 0) { throw "GitHub 已存在发布 $tag，拒绝覆盖" }
Assert-GatewayBinary $Exe $Version $Commit $proof
gh release create $tag --repo $repo --target $Commit --title "Fn统一网关 Windows $Version" --notes-file $NotesFile --latest=false @assets
if ($LASTEXITCODE -ne 0) { throw '创建 GitHub Release 失败' }
$view = gh release view $tag --repo $repo --json tagName,isDraft,isPrerelease,assets | ConvertFrom-Json
if ($view.tagName -ne $tag -or $view.isDraft -or $view.isPrerelease) { throw '远端发布状态与预期不符' }
$names = @($view.assets | ForEach-Object { $_.name } | Sort-Object)
Assert-GatewayAssets $name $names
Write-Host "已创建 GitHub Release：https://github.com/$repo/releases/tag/$tag"
