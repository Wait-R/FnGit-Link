#Requires -Version 7.3
# 独立测试 Windows 客户端替换/回退器：-update-apply <plan>。
# 仅在 %TEMP% 下的唯一目录内操作编译出的 stub，不访问网络，不触碰真实 %LOCALAPPDATA%\FnGateway 或真实程序。
[CmdletBinding()]
param(
    [string] $Updater = '',
    [switch] $KeepTemp
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location -LiteralPath $PSScriptRoot
$root = Split-Path -Parent $PSScriptRoot
if (-not $Updater) { $Updater = Join-Path $root 'dist\FnGateway.exe' }
if (-not (Test-Path -LiteralPath $Updater)) { throw "找不到 updater：$Updater。请先运行 build-windows-gateway.ps1。" }
$Updater = [IO.Path]::GetFullPath($Updater)
$framework = "$env:WINDIR\Microsoft.NET\Framework64\v4.0.30319"
$csc = Join-Path $framework 'csc.exe'
if (-not (Test-Path -LiteralPath $csc)) { throw "缺少 csc.exe：$csc" }
$tempRoot = Join-Path ([IO.Path]::GetTempPath()) ('fngateway-update-test-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $tempRoot | Out-Null

$stubSource = @'
using System;
using System.Diagnostics;
using System.IO;
using System.Text;
using System.Threading;

static class Stub {
 static int Main(string[] args){
  string mode = "__MODE__";
  string log = Environment.GetEnvironmentVariable("STUB_LOG");
  string token = Environment.GetEnvironmentVariable("FNGATEWAY_UPDATE_TOKEN");
  string ready = Environment.GetEnvironmentVariable("FNGATEWAY_UPDATE_READY");
  try{
   if(!String.IsNullOrEmpty(log)){
    string[] raw = Environment.GetCommandLineArgs();
    StringBuilder sb = new StringBuilder();
    sb.Append("START\n");
    sb.Append("PID ").Append(Process.GetCurrentProcess().Id).Append("\n");
    sb.Append("EXE ").Append(Convert.ToBase64String(Encoding.UTF8.GetBytes(raw[0]))).Append("\n");
    sb.Append("COUNT ").Append(args.Length).Append("\n");
    foreach(string a in args) sb.Append("ARG ").Append(Convert.ToBase64String(Encoding.UTF8.GetBytes(a))).Append("\n");
    sb.Append("END\n");
    File.AppendAllText(log, sb.ToString(), new UTF8Encoding(false));
   }
  }catch{}
  if(mode == "old"){
   string mark = Environment.GetEnvironmentVariable("STUB_OLD_MARK");
   if(!String.IsNullOrEmpty(mark)){ try{ File.AppendAllText(mark, "restarted\n", new UTF8Encoding(false)); }catch{} }
   return 0;
  }
  if(mode == "ok" || mode == "readyCrash"){
   if(!String.IsNullOrEmpty(token) && !String.IsNullOrEmpty(ready)){
    try{
     string dir = Path.GetDirectoryName(ready);
     if(!String.IsNullOrEmpty(dir)) Directory.CreateDirectory(dir);
     string temp = ready + "." + Guid.NewGuid().ToString("N") + ".tmp";
     File.WriteAllText(temp, token, new UTF8Encoding(false));
     if(File.Exists(ready)) File.Delete(ready);
     File.Move(temp, ready);
     if(mode == "readyCrash") return 8;
     Thread.Sleep(1300);
    }catch(Exception ex){
     try{ File.AppendAllText(log, "READYERR " + ex.Message + "\n", new UTF8Encoding(false)); }catch{}
     return 7;
    }
   }
   return 0;
  }
  if(mode == "crash") return 3;
  if(mode == "hang"){ Thread.Sleep(Timeout.Infinite); return 0; }
  return 0;
 }
}
'@

function Assert-True([bool]$Condition, [string]$Message){
    if (-not $Condition) { throw "断言失败：$Message" }
}
function Get-Sha256([string]$Path){
    $sha = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($Path)
    try { return ([BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-', '').ToLowerInvariant()) }
    finally { $stream.Dispose(); $sha.Dispose() }
}
function Assert-FileHash([string]$Actual, [string]$Expected, [string]$Message){
    Assert-True ((Get-Sha256 $Actual) -ceq (Get-Sha256 $Expected)) $Message
}
function New-Stub([string]$Name, [string]$Mode){
    $dir = Join-Path $tempRoot ('stub-' + $Name)
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $src = Join-Path $dir 'Stub.cs'
    $exe = Join-Path $dir ($Name + '.exe')
    [IO.File]::WriteAllText($src, $stubSource.Replace('__MODE__', $Mode), [Text.UTF8Encoding]::new($false))
    $output = & $csc /nologo /optimize+ /target:winexe /platform:x64 /codepage:65001 "/out:$exe" $src 2>&1
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $exe)) { throw "stub 编译失败（$Name）：$($output -join ' ')" }
    return $exe
}
function New-Case([string]$Name, [string]$StagedSource){
    $dir = Join-Path $tempRoot $Name
    $app = Join-Path $dir 'app'
    $stagedDir = Join-Path $dir 'staged'
    $updates = Join-Path $dir 'updates'
    $logs = Join-Path $dir 'logs'
    New-Item -ItemType Directory -Force -Path $app,$stagedDir,$updates,(Join-Path $updates 'plans'),(Join-Path $updates 'rollback'),(Join-Path $updates 'ready'),$logs,(Join-Path $dir 'config') | Out-Null
    $target = Join-Path $app 'FnGateway.exe'
    Copy-Item -LiteralPath $oldStub -Destination $target -Force
    $staged = Join-Path $stagedDir 'FnGateway.exe'
    if ($StagedSource) { Copy-Item -LiteralPath $StagedSource -Destination $staged -Force }
    $config = Join-Path $dir 'config\settings.json'
    [IO.File]::WriteAllText($config, '{"sentinel":"keep-me","port":19560,"forwards":["keep"]}', [Text.UTF8Encoding]::new($false))
    return [pscustomobject]@{
        Dir = $dir; Target = $target; Staged = $staged; Updates = $updates; Logs = $logs; Config = $config;
        Log = (Join-Path $logs 'start.log'); OldMark = (Join-Path $logs 'old-mark.log');
        Result = (Join-Path $updates 'result.json'); ReadyDir = (Join-Path $updates 'ready');
        RollbackDir = (Join-Path $updates 'rollback'); PlansDir = (Join-Path $updates 'plans')
    }
}
function Write-Plan($Case, [hashtable]$Overrides){
    $token = [guid]::NewGuid().ToString('N')
    $planPath = Join-Path $Case.PlansDir ('apply-' + $token + '.json')
    $backup = Join-Path $Case.RollbackDir ('FnGateway-0.1.0-' + $token + '.exe')
    $ready = Join-Path $Case.ReadyDir ($token + '.json')
    $hash = ''
    $size = 0
    if (Test-Path -LiteralPath $Case.Staged) {
        $hash = Get-Sha256 $Case.Staged
        $size = (Get-Item -LiteralPath $Case.Staged).Length
    }
    $argsList = @('-port', '19561', '-autostart', '-tray', '--name', 'value with spaces', '--quote', 'say "hi"', '--end', 'C:\path with space\', '', '--tail', 'end')
    $plan = [ordered]@{
        Token = $token
        OldPID = 0
        OldSHA256 = Get-Sha256 $Case.Target
        OldVersion = '0.1.0'
        NewVersion = '0.2.0'
        TargetPath = $Case.Target
        StagedPath = $Case.Staged
        ExpectedSHA256 = $hash
        ExpectedSize = $size
        Args = $argsList
        BackupPath = $backup
        ReadyFile = $ready
        ResultFile = $Case.Result
        WaitMS = 8000
        RestartOnRollback = $true
    }
    if ($Overrides) { foreach ($key in $Overrides.Keys) { $plan[$key] = $Overrides[$key] } }
    [IO.File]::WriteAllText($planPath, ($plan | ConvertTo-Json -Depth 5), [Text.UTF8Encoding]::new($false))
    return [pscustomobject]@{ Path = $planPath; Token = $token; Backup = $backup; Ready = $ready; Args = @($argsList); Plan = $plan }
}
function Invoke-Updater([string]$PlanPath, [int]$TimeoutMs = 60000){
    $psi = [Diagnostics.ProcessStartInfo]::new()
    $psi.FileName = $updaterExe
    $psi.Arguments = '-update-apply "' + $PlanPath + '"'
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.WorkingDirectory = $updaterDir
    $process = [Diagnostics.Process]::Start($psi)
    if ($null -eq $process) { throw '无法启动 updater' }
    if (-not $process.WaitForExit($TimeoutMs)) { try { $process.Kill() } catch {}; throw "updater 超时未退出：$PlanPath" }
    $code = $process.ExitCode
    $process.Dispose()
    return $code
}
function Read-StartLog([string]$Path){
    $entries = [System.Collections.Generic.List[object]]::new()
    if (-not (Test-Path -LiteralPath $Path)) { return $entries.ToArray() }
    $pidValue = 0; $exe = $null; $argList = $null; $inside = $false
    foreach ($line in [IO.File]::ReadAllLines($Path, [Text.UTF8Encoding]::new($false))) {
        if ($line -eq 'START') { $pidValue = 0; $exe = $null; $argList = [System.Collections.Generic.List[string]]::new(); $inside = $true }
        elseif ($line -eq 'END' -and $inside) { $entries.Add([pscustomobject]@{ PID = $pidValue; Exe = $exe; Args = $argList.ToArray() }); $inside = $false }
        elseif ($inside -and $line.StartsWith('PID ')) { $pidValue = [int]$line.Substring(4) }
        elseif ($inside -and $line.StartsWith('EXE ')) { $exe = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($line.Substring(4))) }
        elseif ($inside -and $line.StartsWith('ARG ')) { $argList.Add([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($line.Substring(4)))) }
    }
    return $entries.ToArray()
}
function Assert-ArgsEqual([string[]]$Actual, [string[]]$Expected, [string]$Message){
    Assert-True ($Actual.Count -eq $Expected.Count) ("$Message：参数数量不一致 actual=$($Actual.Count) expected=$($Expected.Count)")
    for ($i = 0; $i -lt $Expected.Count; $i++) {
        Assert-True ($Actual[$i] -ceq $Expected[$i]) ("$Message：第 $i 个参数不一致 actual=[$($Actual[$i])] expected=[$($Expected[$i])]")
    }
}
function Read-Result($Case){
    Assert-True (Test-Path -LiteralPath $Case.Result) '缺少 result.json'
    $raw = [IO.File]::ReadAllText($Case.Result, [Text.UTF8Encoding]::new($false))
    Assert-True ($raw -cmatch '"version"\s*:') 'result.json 缺少小写 version 键'
    Assert-True ($raw -cmatch '"ok"\s*:') 'result.json 缺少小写 ok 键'
    Assert-True ($raw -cmatch '"rolledBack"\s*:') 'result.json 缺少小写 rolledBack 键'
    Assert-True ($raw -cmatch '"message"\s*:') 'result.json 缺少小写 message 键'
    Assert-True ($raw -cmatch '"time"\s*:') 'result.json 缺少小写 time 键'
    Assert-True ($raw -cnotmatch '"Ok"\s*:|"RolledBack"\s*:|"Version"\s*:|"Message"\s*:|"Time"\s*:') 'result.json 含大写键'
    return [pscustomobject]@{ Raw = $raw; Obj = ($raw | ConvertFrom-Json) }
}
function Assert-ConfigUnchanged($Case, [string]$Before){
    Assert-True (Test-Path -LiteralPath $Case.Config) '哨兵配置文件丢失'
    $after = [IO.File]::ReadAllText($Case.Config, [Text.UTF8Encoding]::new($false))
    Assert-True ($after -ceq $Before) '哨兵配置文件被改动'
}
function Wait-File([string]$Path, [int]$TimeoutMs = 5000){
    $deadline = [DateTime]::UtcNow.AddMilliseconds($TimeoutMs)
    while ([DateTime]::UtcNow -lt $deadline) {
        if (Test-Path -LiteralPath $Path) { return $true }
        Start-Sleep -Milliseconds 100
    }
    return (Test-Path -LiteralPath $Path)
}
function Wait-ProcessGone([int]$ProcessId, [int]$TimeoutMs = 5000){
    $deadline = [DateTime]::UtcNow.AddMilliseconds($TimeoutMs)
    while ([DateTime]::UtcNow -lt $deadline) {
        $p = Get-Process -Id $ProcessId -ErrorAction SilentlyContinue
        if (-not $p) { return $true }
        Start-Sleep -Milliseconds 100
    }
    return $false
}
function Assert-NoStaleFiles($Case, $Plan){
    Assert-True (-not (Test-Path -Path "$($case.Target).update-*")) '遗留 .update-new 临时文件'
    Assert-True (-not (Test-Path -LiteralPath $Plan.Backup)) '遗留备份文件'
    Assert-True (-not (Test-Path -LiteralPath $Plan.Path)) '遗留更新计划'
}

$oldStub = New-Stub 'old' 'old'
$okStub = New-Stub 'new-ok' 'ok'
$earlyStub = New-Stub 'new-early' 'readyCrash'
$crashStub = New-Stub 'new-crash' 'crash'
$hangStub = New-Stub 'new-hang' 'hang'
$updaterDir = Join-Path $tempRoot 'updater'
New-Item -ItemType Directory -Force -Path $updaterDir | Out-Null
$updaterExe = Join-Path $updaterDir 'FnGateway.exe'
Copy-Item -LiteralPath $Updater -Destination $updaterExe -Force
Remove-Item Env:FNGATEWAY_UPDATE_TOKEN -ErrorAction SilentlyContinue
Remove-Item Env:FNGATEWAY_UPDATE_READY -ErrorAction SilentlyContinue
$results = [System.Collections.Generic.List[string]]::new()
$oldBytesHash = Get-Sha256 $oldStub
try {
    # 1) 替换成功：目标字节变为新文件，Args 完整保留，配置哨兵不变。
    $case = New-Case 'case1-success' $okStub
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case $null
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -eq 0) "成功场景退出码应为 0，实际 $code"
    Assert-FileHash $case.Target $okStub '目标文件未替换为新版本'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $true) '成功场景 result.ok 应为 true'
    Assert-True ($result.Obj.rolledBack -eq $false) '成功场景 result.rolledBack 应为 false'
    Assert-True ($result.Obj.version -eq '0.2.0') '成功场景 result.version 异常'
    Assert-True ($result.Obj.message -eq '') '成功场景 result.message 应为空'
    Assert-True ($result.Obj.time -gt 1700000000) '成功场景 result.time 异常'
    Assert-NoStaleFiles $case $plan
    Assert-True (-not (Test-Path -LiteralPath $plan.Ready)) '成功后应清理就绪文件'
    $entries = @(Read-StartLog $case.Log)
    Assert-True ($entries.Count -eq 1) "成功场景应启动一次新版本，实际 $($entries.Count)"
    Assert-True (Wait-ProcessGone $entries[0].PID 5000) '成功测试子进程尚未退出'
    Assert-ArgsEqual $entries[0].Args $plan.Args '成功场景参数未完整保留'
    Assert-True ($entries[0].Exe -ieq $case.Target) '新版本启动路径不是目标程序'
    Assert-ConfigUnchanged $case $sentinel
    $results.Add('1) 替换成功：通过')

    # 2) 启动失败回退：新版本立即非零退出，恢复旧文件并重启旧版（收到原 Args）。
    $case = New-Case 'case2-crash' $crashStub
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case $null
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -eq 0) "回退场景退出码应为 0（已处理），实际 $code"
    Assert-True (Wait-File $case.OldMark 5000) '旧版本未被重新启动（缺少回退启动标记）'
    Assert-True ((Get-Sha256 $case.Target) -ceq $oldBytesHash) '目标文件未恢复为旧版本字节'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $false) '回退场景 result.ok 应为 false'
    Assert-True ($result.Obj.rolledBack -eq $true) '回退场景 result.rolledBack 应为 true'
    Assert-True ($result.Obj.version -eq '0.2.0') '回退场景 result.version 异常'
    Assert-True ($result.Obj.message -and $result.Obj.message.Contains('立即退出')) '回退场景 message 未说明原因'
    Assert-NoStaleFiles $case $plan
    $entries = @(Read-StartLog $case.Log)
    Assert-True ($entries.Count -eq 2) "回退场景应记录新版本与重启旧版，实际 $($entries.Count) 条"
    Assert-ArgsEqual $entries[0].Args $plan.Args '回退场景新版本参数异常'
    Assert-ArgsEqual $entries[1].Args $plan.Args '回退重启旧版本未收到原 Args'
    Assert-True ($entries[1].Exe -ieq $case.Target) '重启旧版本路径不是目标程序'
    Assert-ConfigUnchanged $case $sentinel
    $results.Add('2) 启动失败回退：通过')

    # 3) 超时回退：新版本不写就绪且保持运行，updater 杀掉它、恢复旧文件并重启旧版。
    $case = New-Case 'case3-timeout' $hangStub
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case @{ WaitMS = 1500 }
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -eq 0) "超时回退场景退出码应为 0（已处理），实际 $code"
    Assert-True (Wait-File $case.OldMark 5000) '超时回退后旧版本未被重新启动'
    Assert-True ((Get-Sha256 $case.Target) -ceq $oldBytesHash) '超时回退后目标文件未恢复为旧版本字节'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $false) '超时回退场景 result.ok 应为 false'
    Assert-True ($result.Obj.rolledBack -eq $true) '超时回退场景 result.rolledBack 应为 true'
    Assert-True ($result.Obj.message -and $result.Obj.message.Contains('限定时间')) '超时回退场景 message 未说明超时'
    Assert-NoStaleFiles $case $plan
    $entries = @(Read-StartLog $case.Log)
    Assert-True ($entries.Count -eq 2) "超时场景应记录新版本与重启旧版，实际 $($entries.Count) 条"
    Assert-True ($entries[0].PID -gt 0) '新版本 PID 记录异常'
    Assert-True (Wait-ProcessGone $entries[0].PID 5000) '超时未就绪的新版本进程未被结束'
    Assert-ArgsEqual $entries[1].Args $plan.Args '超时回退重启旧版本未收到原 Args'
    Assert-ConfigUnchanged $case $sentinel
    $results.Add('3) 超时回退：通过')

    # 4a) 目标被占用（FileShare.None）：拒绝替换，原目标保持，result ok:false，退出码非 0。
    $case = New-Case 'case4-locked' $okStub
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case $null
    $lock = [IO.File]::Open($case.Target, [IO.FileMode]::Open, [IO.FileAccess]::ReadWrite, [IO.FileShare]::None)
    try { $code = Invoke-Updater $plan.Path 30000 } finally { $lock.Dispose() }
    Assert-True ($code -ne 0) '目标被占用时退出码应非 0'
    Assert-True ((Get-Sha256 $case.Target) -ceq $oldBytesHash) '目标被占用时原目标内容被破坏'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $false) '目标被占用时 result.ok 应为 false'
    Assert-True (-not (Test-Path -Path "$($case.Target).update-*")) '目标被占用时遗留临时文件'
    Assert-True (-not (Test-Path -LiteralPath $plan.Backup)) '目标被占用时遗留备份'
    Assert-True (-not (Test-Path -LiteralPath $case.OldMark)) '目标被占用时不应重启旧版本'
    Assert-ConfigUnchanged $case $sentinel
    $results.Add('4a) 目标被占用拒绝替换：通过')

    # 4b) 目标只读：替换失败，原目标保持，清理临时文件，退出码非 0。
    $case = New-Case 'case4-readonly' $okStub
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case $null
    [IO.File]::SetAttributes($case.Target, [IO.FileAttributes]::ReadOnly)
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -ne 0) '目标只读时退出码应非 0'
    $stillReadOnly = ([IO.File]::GetAttributes($case.Target) -band [IO.FileAttributes]::ReadOnly) -ne 0
    Assert-True $stillReadOnly '目标只读属性被意外修改'
    [IO.File]::SetAttributes($case.Target, [IO.FileAttributes]::Normal)
    Assert-True ((Get-Sha256 $case.Target) -ceq $oldBytesHash) '目标只读时原目标内容被破坏'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $false) '目标只读时 result.ok 应为 false'
    Assert-True (-not (Test-Path -Path "$($case.Target).update-*")) '目标只读时遗留临时文件'
    Assert-True (-not (Test-Path -LiteralPath $plan.Backup)) '目标只读时遗留备份'
    Assert-True (Wait-File $case.OldMark 5000) '目标只读时应重启已核对的旧版本'
    Assert-ConfigUnchanged $case $sentinel
    $results.Add('4b) 目标只读拒绝替换：通过')

    # 5a) SHA 不符：拒绝替换，原目标不变，退出码非 0。
    $case = New-Case 'case5-sha' $okStub
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case @{ ExpectedSHA256 = ('0' * 64) }
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -ne 0) 'SHA 不符时退出码应非 0'
    Assert-True ((Get-Sha256 $case.Target) -ceq $oldBytesHash) 'SHA 不符时原目标被破坏'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $false) 'SHA 不符时 result.ok 应为 false'
    Assert-True (-not (Test-Path -LiteralPath $plan.Backup)) 'SHA 不符时不应生成备份'
    Assert-True (Wait-File $case.OldMark 5000) 'SHA 不符时应重启已核对的旧版本'
    Assert-ConfigUnchanged $case $sentinel
    $results.Add('5a) SHA 不符拒绝替换：通过')

    # 5b) 缺失 staged：拒绝替换，原目标不变，退出码非 0。
    $case = New-Case 'case5-missing' $null
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $missing = Join-Path $case.Dir 'staged\missing.exe'
    $plan = Write-Plan $case @{ StagedPath = $missing; ExpectedSHA256 = ('a' * 64); ExpectedSize = 123 }
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -ne 0) '缺失 staged 时退出码应非 0'
    Assert-True ((Get-Sha256 $case.Target) -ceq $oldBytesHash) '缺失 staged 时原目标被破坏'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $false) '缺失 staged 时 result.ok 应为 false'
    Assert-True (-not (Test-Path -LiteralPath $plan.Backup)) '缺失 staged 时不应生成备份'
    Assert-True (Wait-File $case.OldMark 5000) '缺失 staged 时应重启已核对的旧版本'
    Assert-ConfigUnchanged $case $sentinel
    $results.Add('5b) 缺失 staged 拒绝替换：通过')

    # 5c) 大小不符：拒绝替换，原目标不变。
    $case = New-Case 'case5-size' $okStub
    $sentinel = [IO.File]::ReadAllText($case.Config, [Text.UTF8Encoding]::new($false))
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $size = (Get-Item -LiteralPath $case.Staged).Length
    $plan = Write-Plan $case @{ ExpectedSize = ($size + 1) }
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -ne 0) '大小不符时退出码应非 0'
    Assert-True ((Get-Sha256 $case.Target) -ceq $oldBytesHash) '大小不符时原目标被破坏'
    $result = Read-Result $case
    Assert-True ($result.Obj.ok -eq $false) '大小不符时 result.ok 应为 false'
    Assert-ConfigUnchanged $case $sentinel
    Assert-True (Wait-File $case.OldMark 5000) '大小不符时应重启已核对的旧版本'
    $results.Add('5c) 大小不符拒绝替换：通过')

    $case = New-Case 'case6-early' $earlyStub
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case $null
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -eq 0 -and (Wait-File $case.OldMark 5000)) '写就绪后立即退出应回退'
    Assert-True ((Read-Result $case).Obj.rolledBack -eq $true) '早退被误报为成功'
    Assert-FileHash $case.Target $oldStub '早退后目标文件未恢复'
    Assert-NoStaleFiles $case $plan
    $results.Add('6) 刚写入就绪即退出时回退并重启原程序：通过')

    $case = New-Case 'case7-changed' $okStub
    $env:STUB_LOG = $case.Log; $env:STUB_OLD_MARK = $case.OldMark
    $plan = Write-Plan $case @{ OldSHA256 = ('0' * 64) }
    $code = Invoke-Updater $plan.Path 30000
    Assert-True ($code -ne 0 -and !(Test-Path -LiteralPath $case.Log)) '旧版本摘要变化后不得替换或启动'
    Assert-FileHash $case.Target $oldStub '旧版错误时修改了原目标'
    $results.Add('7) 原程序身份变化时中止：通过')

    Write-Host ''
    Write-Host ("Windows 客户端替换/回退测试通过（updater：$Updater）：")
    foreach ($line in $results) { Write-Host "  $line" }
} finally {
    Remove-Item Env:STUB_LOG -ErrorAction SilentlyContinue
    Remove-Item Env:STUB_OLD_MARK -ErrorAction SilentlyContinue
    if (-not $KeepTemp) {
        $resolvedTemp = (Resolve-Path -LiteralPath $tempRoot).Path
        $expectedParent = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\')
        if ((Split-Path -Parent $resolvedTemp) -ne $expectedParent -or (Split-Path -Leaf $resolvedTemp) -notmatch '^fngateway-update-test-[0-9a-f]{32}$' -or (Get-Item -LiteralPath $resolvedTemp).LinkType) { throw '临时目录路径异常，停止清理' }
        for ($try = 0; $try -lt 5; $try++) {
            try { Remove-Item -LiteralPath $tempRoot -Recurse -Force -ErrorAction SilentlyContinue; break }
            catch { Start-Sleep -Milliseconds 200 }
        }
    } else {
        Write-Host "保留临时目录：$tempRoot"
    }
}
