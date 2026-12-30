# 运行 Go 版全部测试（引擎单测 + HTTP 接口回归）。
# 说明：测试用子进程模式执行转换，需要 dist/OpenShapeBridge.exe 及其同目录运行期 DLL 已就绪，
# 因此本脚本会把 dist 目录临时加入 PATH（测试二进制的临时目录找不到同目录 DLL）。
$ErrorActionPreference = "Stop"
$root = Resolve-Path (Join-Path $PSScriptRoot "..")
$goDir = Join-Path $root "go-backend"

$go = if ($env:GO_EXE) { $env:GO_EXE } else { (Get-Command go -ErrorAction SilentlyContinue).Source }
if (-not $go) { $go = Join-Path $env:USERPROFILE ".workbuddy\binaries\go\go\bin\go.exe" }
$occt = if ($env:OCCT_ROOT) { $env:OCCT_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\occt-msys2\ucrt64" }
$mingw = if ($env:MINGW_BIN) { $env:MINGW_BIN } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\mingw64\mingw64\bin" }
$openNurbs = if ($env:OPENNURBS_LIB) { $env:OPENNURBS_LIB } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\opennurbs\build-mingw-ucrt\libopennurbs.a" }
$openNurbsSource = if ($env:OPENNURBS_SOURCE) { $env:OPENNURBS_SOURCE } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\opennurbs\src" }
# IfcOpenShell：库已就绪则测精确链路；否则以 stub 编译（IFC 精确测试自动 skip），不在这里自动构建。
$ifcRoot = if ($env:IFCO_ROOT) { $env:IFCO_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\ifcopenshell" }
$ifcSource = Join-Path $ifcRoot "src"
$ifcBuild = Join-Path $ifcRoot "build-mingw"
$boostRoot = if ($env:BOOST_ROOT) { $env:BOOST_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\boost_1_83_0" }
$dist = Join-Path $goDir "dist"

if (-not (Test-Path -LiteralPath (Join-Path $dist "OpenShapeBridge.exe"))) {
  Write-Output "未找到 dist\OpenShapeBridge.exe，请先运行 scripts/build-go.ps1"
  exit 1
}

# IfcOpenShell 链接开关：核心四库齐全才启用精确内核，缺一个就走 stub。
$ifcCore = @("libIfcParse.a", "libIfcGeom.a", "libIfcGeom_ifc2x3.a", "libIfcGeom_ifc4.a")
$ifcReady = -not ($ifcCore | Where-Object { -not (Test-Path -LiteralPath (Join-Path $ifcBuild $_)) })

$env:PATH = "$dist;$mingw;$occt\bin;$env:PATH"
$env:CGO_ENABLED = "1"
# CGO 编译参数必须与 scripts/build-go.ps1 完全一致：openNURBS 的宏决定类内存布局。
# 精确内核启用时还要带 IfcOpenShell 源码目录与 Boost 头目录（IfcFile.h 直接 include <boost/*>）。
# SCHEMA_SEQ / HAS_SCHEMA_* 必须与 build-ifcopenshell.ps1 的 -DSCHEMA_VERSIONS="2x3;4" 对齐。
$ifcSchemaDefines = "-DSCHEMA_SEQ=(2x3)(4) -DHAS_SCHEMA_2x3 -DHAS_SCHEMA_4"
$ifcCxx = if ($ifcReady) { "-I$ifcSource -I$boostRoot $ifcSchemaDefines" } else { "-DOSB_NO_IFCOPENSHELL" }
$env:CGO_CXXFLAGS = "-I$occt\include\opencascade -I$openNurbsSource $ifcCxx -DON_COMPILER_MSC -DWIN64 -DUNICODE -D_UNICODE -DNOMINMAX -std=gnu++17 -fno-strict-aliasing"
$exclude = "Draw|Test|OpenGl|IVtk|D3D|Vtk|QAD|Viewer"
$libs = (Get-ChildItem (Join-Path $occt "lib") -Filter "libTK*.dll.a" |
  Where-Object { $_.Name -notmatch $exclude } |
  ForEach-Object { $_.FullName }) -join " "

$ifcLink = ""
if ($ifcReady) {
  $ifcLink = (Get-ChildItem $ifcBuild -Filter "libIfc*.a" | ForEach-Object { "`"$($_.FullName)`"" }) -join " "
  $boostSimple = Join-Path $boostRoot "stage\lib\simple"
  $boostLink = (Get-ChildItem $boostSimple -Filter "libboost_*-mt-x64.a" |
    Where-Object { $_.Name -match "system|thread|program_options|regex|date_time" } |
    ForEach-Object { "`"$($_.FullName)`"" }) -join " "
  if ($boostLink) { $ifcLink = "$ifcLink $boostLink" }
  Write-Output "IFC 精确内核：已链接 IfcOpenShell 静态库"
} else {
  Write-Output "IFC 精确内核：stub 模式（未编译 IfcOpenShell，精确链路测试将跳过）"
}
$env:CGO_LDFLAGS = "-Wl,--start-group `"$openNurbs`" $libs $ifcLink -Wl,--end-group -luser32 -lgdi32 -lcomdlg32 -lole32 -luuid -lwinmm -lws2_32 -lshlwapi -lrpcrt4 -ldwrite$(if ($ifcReady) { ' -lbcrypt -lwinpthread' })"

Push-Location $goDir
try {
  & $go test ./... @args
  exit $LASTEXITCODE
} finally {
  Pop-Location
}
