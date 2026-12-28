param(
  [string]$SourceDir = "",
  [string]$MingwBin = "",
  [string]$OutputDir = ""
)

$ErrorActionPreference = "Stop"
$root = Resolve-Path (Join-Path $PSScriptRoot "..")
if (-not $SourceDir) { $SourceDir = Join-Path $env:USERPROFILE ".workbuddy\binaries\opennurbs\src" }
if (-not $MingwBin) { $MingwBin = Join-Path $env:USERPROFILE ".workbuddy\binaries\mingw64\mingw64\bin" }
if (-not $OutputDir) { $OutputDir = Join-Path $env:USERPROFILE ".workbuddy\binaries\opennurbs\build-mingw-ucrt" }
$source = (Resolve-Path -LiteralPath $SourceDir).Path
$gxx = Join-Path $MingwBin "g++.exe"
$gcc = Join-Path $MingwBin "gcc.exe"
$ar = Join-Path $MingwBin "ar.exe"
foreach ($path in @((Join-Path $source "opennurbs.h"), $gxx, $gcc, $ar)) {
  if (-not (Test-Path -LiteralPath $path)) { throw "Missing build file: $path" }
}

# Keep source and the one-line compatibility patch outside the repository.
$internal = Join-Path $source "opennurbs_internal_defines.h"
$content = [IO.File]::ReadAllText($internal)
$patched = $content.Replace('priv.Format(L#c L" _PRIVATE', 'priv.Format(L"" #c L" _PRIVATE')
if ($patched -eq $content -and -not $content.Contains('L"" #c')) {
}
if ($patched -ne $content) {
  [IO.File]::WriteAllText($internal, $patched, [Text.UTF8Encoding]::new($false))
}

New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null
$objectDir = Join-Path $OutputDir "obj"
New-Item -ItemType Directory -Force -Path $objectDir | Out-Null
$compat = Join-Path $root "go-backend\third_party\opennurbs\opennurbs_mingw_compat.h"
# 排除平台专属图形/字体后端；win_dwrite.cpp 必须编入，否则字体度量符号会在链接期缺失。
$sources = @(Get-ChildItem -LiteralPath $source -Filter "*.cpp" | Where-Object { $_.Name -notmatch '^(opennurbs_(gl|apple_nsfont|freetype|dll)\.cpp)$' })
if ($sources.Count -eq 0) { throw "No openNURBS source files found." }
$objects = [Collections.Generic.List[string]]::new()
$defines = @("-DON_COMPILING_OPENNURBS", "-DON_RUNTIME_WIN", "-DON_COMPILER_MSC", "-DON_CMAKE_BUILD", "-DWIN64", "-DUNICODE", "-D_UNICODE", "-DNOMINMAX", "-D_M_X64")
foreach ($file in $sources) {
  $obj = Join-Path $objectDir ($file.BaseName + ".o")
  # -fno-strict-aliasing 是必需的：openNURBS 大量使用 (ON_3dVector*)&x 这类把 double 成员
  # 当作 3D 向量 reinterpret 的类型双关写法（如 ON_PlaneEquation::Create）。MSVC 不做严格别名
  # 优化所以没问题，但 GCC 16 在 -O2 下会据此把 z 的写入优化掉，导致所有平面方程常量变成 0，
  # 进而 ON_RevSurface / ON_PlaneSurface 的 GetNurbForm 全部失败。
  & $gxx -std=gnu++17 -O2 -fno-strict-aliasing -DNDEBUG -D_CRT_SECURE_NO_WARNINGS @defines "-include" $compat "-I$source" -c $file.FullName -o $obj
  if ($LASTEXITCODE -ne 0) { throw "openNURBS compile failed: $($file.Name)" }
  $objects.Add($obj)
}

# openNURBS 自带的 zlib 以 z_ 前缀编译（Z_PREFIX），避免与 OCCT/系统 zlib 符号冲突。
$zlibDir = Join-Path $source "zlib"
$zlibSources = @(Get-ChildItem -LiteralPath $zlibDir -Filter "*.c")
foreach ($file in $zlibSources) {
  $obj = Join-Path $objectDir ("zlib_" + $file.BaseName + ".o")
  & $gcc -O2 -DNDEBUG -DZ_PREFIX -DMY_ZCALLOC "-I$zlibDir" "-I$source" -c $file.FullName -o $obj
  if ($LASTEXITCODE -ne 0) { throw "openNURBS zlib compile failed: $($file.Name)" }
  $objects.Add($obj)
}
$library = Join-Path $OutputDir "libopennurbs.a"
& $ar rcs $library $objects.ToArray()
if ($LASTEXITCODE -ne 0) { throw "Could not create openNURBS static library." }
Copy-Item -LiteralPath (Join-Path $source "LICENSE") -Destination (Join-Path $root "licenses\opennurbs-LICENSE.txt") -Force
Write-Output "BUILT $library ($($sources.Count) cpp + $($zlibSources.Count) zlib files)"











