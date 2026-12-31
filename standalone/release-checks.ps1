function Assert-GatewayAssets([string] $Name, [string[]] $Names) {
    $expected = @($Name, 'SHA256SUMS.txt', 'update.json', 'update.json.sig')
    if ($Names.Count -ne $expected.Count -or (Compare-Object $expected $Names -CaseSensitive)) {
        throw ('远端附件清单与预期不符，先核对已创建的 Release。实际附件为 ' + ($Names -join ', '))
    }
}

function Assert-GatewayBinary([string] $File, [string] $Version, [string] $Commit, $Proof) {
    $info = [Diagnostics.FileVersionInfo]::GetVersionInfo($File)
    if ($info.CompanyName -cne 'Rain' -or $info.ProductName -cne 'Fn统一网关' -or $info.ProductVersion -cne $Version) {
        throw '客户端的开发者、产品名称或实际版本与发布参数不符'
    }
    if ($Commit -and (!$Proof -or $Proof.Commit -cne $Commit -or $Proof.Version -cne $Version -or
            $Proof.SHA256 -ne (Get-FileHash -LiteralPath $File -Algorithm SHA256).Hash)) {
        throw '安装包与本次发布提交的构建记录不符，请在干净的目标提交上重新构建并核对指纹'
    }
}

function Get-GatewayBuildRevision {
    # 允许在不含 Git 元数据的源码副本中本地构建，但这样的文件不能通过正式发布检查。
    if (!(Test-Path -LiteralPath '.git')) { return '' }
    $dirty = git status --porcelain --untracked-files=all -- . ':(exclude)AGENTS.md'
    if ($dirty) { return '' }
    return (git rev-parse HEAD).Trim()
}
