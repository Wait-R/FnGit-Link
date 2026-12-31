#Requires -Version 7.3
param([string]$Engine, [string]$OutFile, [string]$Icon, [string]$WebViewDir=$env:FNGIT_WEBVIEW_SDK, [switch]$Gateway, [string]$Version)
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
$framework="$env:WINDIR\Microsoft.NET\Framework64\v4.0.30319"
if(!$WebViewDir){
    $WebViewDir=Get-ChildItem -Path "$env:ProgramFiles\Microsoft Visual Studio\2022\*\Common7\IDE\PrivateAssemblies" -Directory -ErrorAction SilentlyContinue | Where-Object {Test-Path -LiteralPath "$($_.FullName)\Microsoft.Web.WebView2.Wpf.dll"} | Select-Object -First 1 -ExpandProperty FullName
}
if(!$WebViewDir){throw 'Set FNGIT_WEBVIEW_SDK to the extracted Microsoft.Web.WebView2 x64 SDK folder.'}
$native="$WebViewDir\WebView2Loader.dll";$managed=$WebViewDir
if(Test-Path "$WebViewDir\lib\net462"){ $managed="$WebViewDir\lib\net462";$native="$WebViewDir\runtimes\win-x64\native\WebView2Loader.dll" }
$core="$managed\Microsoft.Web.WebView2.Core.dll";$wpf="$managed\Microsoft.Web.WebView2.Wpf.dll"
foreach ($item in $core,$wpf,$native){
    if(!(Test-Path -LiteralPath $item)){throw "Missing $item"}
    $sdkVersion=[System.Diagnostics.FileVersionInfo]::GetVersionInfo($item)
    if($sdkVersion.FileVersion -ne '1.0.2903.40'){throw "Expected WebView2 SDK 1.0.2903.40, got $($sdkVersion.FileVersion)"}
}
$iconFile=[io.path]::ChangeExtension($Icon,'.ico')
$png=[io.file]::ReadAllBytes($Icon)
$buf=[io.memorystream]::new();$bw=[io.binarywriter]::new($buf)
try {
    $bw.Write([byte[]](0,0,1,0,1,0,0,0,0,0,1,0,32,0))
    $bw.Write([int]$png.Length);$bw.Write([int]22);$bw.Write($png)
    [io.file]::WriteAllBytes($iconFile,$buf.ToArray())
} finally {$bw.Dispose();$buf.Dispose()}
$refs=@("$framework\WPF\PresentationCore.dll","$framework\WPF\PresentationFramework.dll","$framework\WPF\WindowsBase.dll","$framework\System.Xaml.dll",'System.Net.Http.dll','System.Web.Extensions.dll','System.Windows.Forms.dll','System.Drawing.dll',$core,$wpf)
$flags=$refs|ForEach-Object {"/reference:$_"}
$define=if($Gateway){"/define:UNIFIED"}else{"/define:FNGIT"}
$sources=@("$PSScriptRoot\RuleDetails.cs", "$PSScriptRoot\Ports.cs", "$PSScriptRoot\Program.cs", "$PSScriptRoot\Devices.cs", "$PSScriptRoot\Recovery.cs", "$PSScriptRoot\Forwards.cs", "$PSScriptRoot\Tasks.cs")
if(Test-Path -LiteralPath "$PSScriptRoot\Updates.cs"){ $sources += "$PSScriptRoot\Updates.cs" }
$genDir=$null
try {
    if($Gateway){
        if($Version -notmatch '^[0-9]{1,4}([.][0-9]{1,4}){2}(-[0-9]{1,4})?$'){ throw 'Windows 客户端版本格式错误' }
        $parts=$Version -split '-'
        $nums=$parts[0].Split('.')
        $rev=if($parts.Count -gt 1){$parts[1]}else{'0'}
        $fileVersion="$($nums[0]).$($nums[1]).$($nums[2]).$rev"
        $genDir=Join-Path $PSScriptRoot ("..\.tools\gw-win-build\gen-" + [guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Force -Path $genDir | Out-Null
        $gen=Join-Path $genDir 'Version.g.cs'
        $nl=[Environment]::NewLine
        $text = 'namespace FnGit {' + $nl + ' internal static class BuildInfo {' + $nl + '  public const string GatewayVersion = "__V__";' + $nl + '  public const string FileVersion = "__F__";' + $nl + ' }' + $nl + '}' + $nl
        $text = $text.Replace('__V__', $Version).Replace('__F__', $fileVersion)
        [IO.File]::WriteAllText($gen, $text, [Text.UTF8Encoding]::new($false))
        $sources += $gen
    }
    $outDir=[IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($OutFile))
    if($outDir -and !(Test-Path -LiteralPath $outDir)){ New-Item -ItemType Directory -Force -Path $outDir | Out-Null }
    & "$framework\csc.exe" $define /nologo /optimize+ /target:winexe /platform:x64 /codepage:65001 "/out:$OutFile" "/win32icon:$iconFile" @flags "/resource:$Icon,brand.png" "/resource:$Engine,engine.exe" "/resource:$native,WebView2Loader.dll" "/resource:$core,Microsoft.Web.WebView2.Core.dll" "/resource:$wpf,Microsoft.Web.WebView2.Wpf.dll" "/resource:$PSScriptRoot\Main.xaml,Main.xaml" "/resource:$PSScriptRoot\Ports.xaml,Ports.xaml" @sources
    if($LASTEXITCODE -ne 0){ throw 'Windows 客户端编译失败' }
} finally { if($genDir){ Remove-Item -LiteralPath $genDir -Recurse -Force -ErrorAction SilentlyContinue } }