# upagt Windows 安装脚本
#   irm https://raw.githubusercontent.com/fengzhi09/upagt/main/install.ps1 | iex
$ErrorActionPreference = "Stop"

$repo = if ($env:UPAGT_REPO) { $env:UPAGT_REPO } else { "fengzhi09/upagt" }
$giteeRepo = if ($env:UPAGT_GITEE_REPO) { $env:UPAGT_GITEE_REPO } else { "fengzhi09/upagt" }
$installDir = if ($env:INSTALL_DIR) { $env:INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "upagt\bin" }
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }

$version = $env:UPAGT_VERSION
if (-not $version) {
  try {
    $version = (Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest").tag_name
  } catch {
    $version = (Invoke-RestMethod "https://gitee.com/api/v5/repos/$giteeRepo/releases/latest").tag_name
  }
}
$version = $version.TrimStart("v")

$asset = "upagt_$($version)_windows_$($arch).zip"
$base = if ($env:UPAGT_BASE) { $env:UPAGT_BASE } else { "https://github.com/$repo/releases/download/v$version" }

$tmp = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  Invoke-WebRequest "$base/$asset" -OutFile (Join-Path $tmp $asset)
  Invoke-WebRequest "$base/checksums.txt" -OutFile (Join-Path $tmp "checksums.txt")
} catch {
  if ($env:UPAGT_BASE) { throw }
  $base = "https://gitee.com/$giteeRepo/releases/download/v$version"
  Invoke-WebRequest "$base/$asset" -OutFile (Join-Path $tmp $asset)
  Invoke-WebRequest "$base/checksums.txt" -OutFile (Join-Path $tmp "checksums.txt")
}

$line = (Get-Content (Join-Path $tmp "checksums.txt") | Where-Object { ($_.Split()[-1] -replace '^\./','') -eq $asset } | Select-Object -First 1)
if (-not $line) { throw "校验文件里没有 $asset" }
$expected = ($line.Split()[0]).ToLower()
$actual = (Get-FileHash (Join-Path $tmp $asset) -Algorithm SHA256).Hash.ToLower()
if ($expected -ne $actual) { throw "sha256 不一致" }

Expand-Archive (Join-Path $tmp $asset) -DestinationPath $tmp -Force
New-Item -ItemType Directory -Force -Path $installDir | Out-Null
Copy-Item (Join-Path $tmp "upagt.exe") (Join-Path $installDir "upagt.exe") -Force
Write-Host "已安装 upagt $version 到 $installDir\upagt.exe"
