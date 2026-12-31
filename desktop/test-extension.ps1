#Requires -Version 7.3
# 只对自检生成的临时配置启用扩展，日常客户端的 WebView2 保持原有设置。
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
$framework="$env:WINDIR\Microsoft.NET\Framework64\v4.0.30319"
$sdk=$env:FNGIT_WEBVIEW_SDK
if(!$sdk){ throw '请先设置 FNGIT_WEBVIEW_SDK' }
$managed="$sdk\lib\net462"
$run=Join-Path ([IO.Path]::GetTempPath()) ("gateway-extension-"+[guid]::NewGuid().ToString('N'))
$prior=$env:FNGATEWAY_EXTENSION_TEST_HOST
New-Item -ItemType Directory -Path $run | Out-Null
Push-Location -LiteralPath "$PSScriptRoot\.."
try {
    Copy-Item -LiteralPath "$managed\Microsoft.Web.WebView2.Core.dll","$managed\Microsoft.Web.WebView2.Wpf.dll","$sdk\runtimes\win-x64\native\WebView2Loader.dll" -Destination $run
    $refs=@("$framework\WPF\PresentationCore.dll","$framework\WPF\PresentationFramework.dll","$framework\WPF\WindowsBase.dll","$framework\System.Xaml.dll","$run\Microsoft.Web.WebView2.Core.dll","$run\Microsoft.Web.WebView2.Wpf.dll")
    $flags=$refs | ForEach-Object {"/reference:$_"}
    $env:FNGATEWAY_EXTENSION_TEST_HOST=Join-Path $run 'ExtensionHost.exe'
    & "$framework\csc.exe" /nologo /target:exe /platform:x64 /codepage:65001 "/out:$env:FNGATEWAY_EXTENSION_TEST_HOST" @flags "$PSScriptRoot\testdata\ExtensionHost.cs"
    go test -tags desktoptest ./internal/client -run '^TestUnifiedEdgeExtension$' -count=1 -v -timeout=60s
} finally {
    $env:FNGATEWAY_EXTENSION_TEST_HOST=$prior
    Pop-Location
    if((Split-Path -Leaf $run) -match '^gateway-extension-[0-9a-f]{32}$' -and [IO.Path]::GetDirectoryName($run) -eq [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetTempPath())){
        Remove-Item -LiteralPath $run -Recurse -Force
    }
}
