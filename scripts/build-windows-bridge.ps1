$ErrorActionPreference = "Stop"
# Run from a Visual Studio x64 Developer PowerShell with the Windows SDK.
$root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$dir = Join-Path $root "internal/media/winbridge"
$tmp = Join-Path $root ".build/windows-bridge"
New-Item -ItemType Directory -Force $dir, $tmp | Out-Null
Push-Location $tmp
try {
  $sdkVersion = $env:WindowsSDKVersion.TrimEnd([char]92)
  $sdk = Join-Path $env:WindowsSdkDir "Include\$sdkVersion\cppwinrt"
  & cl.exe "/I$sdk" /nologo /std:c++17 /EHsc /LD /MT (Join-Path $root "native/windows/capture.cpp") /link "/OUT:$dir/capture.dll" windowsapp.lib d3d11.lib dxgi.lib runtimeobject.lib
  if ($LASTEXITCODE -ne 0) { throw "Windows capture bridge compilation failed" }
} finally { Pop-Location }
