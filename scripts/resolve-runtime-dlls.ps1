# 按 PE 导入表递归解析运行期 DLL 依赖，并把 OCCT / MinGW 侧的运行期库补齐到交付目录。
#
# 背景：CGO 静态链接的 openNURBS / IfcOpenShell 会引入额外的 OpenCascade 模块依赖
# （例如 libTKFillet.dll、libTKOffset.dll）。链接期能解析符号，但运行期 Windows
# 只认 DLL，缺一个就是 0xC0000135 (STATUS_DLL_NOT_FOUND)，表现为「双击就闪退、
# 看不到任何错误」。本脚本在每次 go build 后跑一遍，保证 dist 目录自包含。
#
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts/resolve-runtime-dlls.ps1 [-DryRun]
# 环境变量：
#   OBJDUMP   MinGW objdump.exe（默认 <MINGW_BIN>/objdump.exe）
#   OCCT_BIN  MSYS2 OpenCascade 的 ucrt64/bin
#   MINGW_BIN MinGW-w64 的 bin（提供 libgcc / libstdc++ / libwinpthread）
param(
  [string]$Exe = "",
  [string]$OutDir = "",
  [string]$OcctBin = "",
  [string]$MingwBin = "",
  [switch]$DryRun
)

$ErrorActionPreference = "Stop"
$root = Resolve-Path (Join-Path $PSScriptRoot "..")
if (-not $OutDir) { $OutDir = Join-Path $root "go-backend\dist" }
if (-not $Exe)   { $Exe = Join-Path $OutDir "OpenShapeBridge.exe" }
if (-not $MingwBin) { $MingwBin = Join-Path $env:USERPROFILE ".workbuddy\binaries\mingw64\mingw64\bin" }
if (-not $OcctBin)  { $OcctBin = Join-Path $env:USERPROFILE ".workbuddy\binaries\occt-msys2\ucrt64\bin" }

$objdump = Join-Path $MingwBin "objdump.exe"
if (-not (Test-Path -LiteralPath $objdump)) { throw "找不到 objdump.exe：$objdump" }
if (-not (Test-Path -LiteralPath $Exe)) { throw "找不到待检查的可执行文件：$Exe" }

function Get-Imports([string]$path) {
  if (-not (Test-Path -LiteralPath $path)) { return @() }
  $out = & $objdump -p $path 2>$null
  if (-not $out) { return @() }
  return @($out | Select-String "DLL Name:" | ForEach-Object { ($_ -split ':')[1].Trim() })
}

# 查找顺序：交付目录 → OCCT bin → MinGW bin。
# 系统目录（System32）只用于「判断是否存在」，绝不拷贝进交付目录。
$copySources = @($OutDir, $OcctBin, $MingwBin)
$systemDir = Join-Path $env:SystemRoot "System32"

$seen = @{}
$queue = New-Object System.Collections.Generic.Queue[string]
$queue.Enqueue($Exe)
$added = @()
$unresolved = @{}

while ($queue.Count -gt 0) {
  $cur = $queue.Dequeue()
  foreach ($dep in (Get-Imports $cur)) {
    $low = $dep.ToLower()
    # api-ms-* / ext-ms-* 是 Windows API Set，由系统解析，无需实体文件。
    if ($low.StartsWith("api-ms-") -or $low.StartsWith("ext-ms-")) { continue }
    if ($seen.ContainsKey($low)) { continue }
    $seen[$low] = $true

    $source = $null
    foreach ($d in $copySources) {
      if (-not $d) { continue }
      $p = Join-Path $d $dep
      if (Test-Path -LiteralPath $p) { $source = $p; break }
    }
    if (-not $source) {
      # 系统自带 DLL：确认存在即可，不进交付目录。
      if (Test-Path -LiteralPath (Join-Path $systemDir $dep)) { continue }
      $unresolved[$dep] = $true
      continue
    }

    $dst = Join-Path $OutDir $dep
    $needCopy = $true
    if (Test-Path -LiteralPath $dst) {
      $needCopy = (Get-Item -LiteralPath $dst).Length -ne (Get-Item -LiteralPath $source).Length
    }
    if ($needCopy) {
      $added += $dep
      if (-not $DryRun) { Copy-Item -LiteralPath $source -Destination $dst -Force }
    }
    # 继续解析该 DLL 自身的依赖（闭包）。
    $queue.Enqueue($source)
  }
}

Write-Output "RUNTIME_DLLS added=$($added.Count) unresolved=$($unresolved.Count) dryRun=$($DryRun.IsPresent)"
foreach ($d in $added) { Write-Output "  + $d" }
if ($unresolved.Count -gt 0) {
  Write-Output "  ! UNRESOLVED:"
  foreach ($d in $unresolved.Keys) { Write-Output "    $d" }
}
if ($unresolved.Count -gt 0 -and -not $DryRun) { exit 1 }
