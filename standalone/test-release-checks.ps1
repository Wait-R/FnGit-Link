#Requires -Version 7.3
# 只检查本地文件和模拟的附件列表，不签名、不创建标签、不联系 GitHub。
param([string] $Exe = (Join-Path $PSScriptRoot '../dist/FnGateway.exe'))
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/release-checks.ps1"
function Assert-ReleaseRejected([scriptblock] $Check) {
    try { & $Check } catch { return }
    throw '未拒绝无效发布输入'
}
$file = (Resolve-Path -LiteralPath $Exe).Path
$version = [Diagnostics.FileVersionInfo]::GetVersionInfo($file).ProductVersion
$name = "FnGateway-$version-windows-x64.exe"
$names = @('update.json.sig', $name, 'update.json', 'SHA256SUMS.txt')
Assert-GatewayAssets $name $names
Assert-ReleaseRejected { Assert-GatewayAssets $name $names[1..3] }
Assert-ReleaseRejected { Assert-GatewayAssets $name ($names + 'extra') }
Assert-ReleaseRejected { Assert-GatewayAssets $name ($names + $name) }
Assert-ReleaseRejected { Assert-GatewayAssets $name.ToUpperInvariant() $names }
$hash = (Get-FileHash -LiteralPath $file).Hash
$proof = @{Commit='abc'; Version=$version; SHA256=$hash}
Assert-GatewayBinary $file $version 'abc' $proof
Assert-ReleaseRejected { Assert-GatewayBinary $file '99.99.99' 'abc' $proof }
Assert-ReleaseRejected { Assert-GatewayBinary $file $version 'def' $proof }
Assert-ReleaseRejected { Assert-GatewayBinary $file $version 'abc' $null }
$proof.SHA256 = '0' * 64
Assert-ReleaseRejected { Assert-GatewayBinary $file $version 'abc' $proof }
Assert-ReleaseRejected { Assert-GatewayBinary "$env:WINDIR/System32/cmd.exe" $version }
Write-Host '发布预检通过，已覆盖附件集合、程序身份、版本、提交和摘要。'
