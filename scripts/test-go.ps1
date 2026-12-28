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
$dist = Join-Path $goDir "dist"

if (-not (Test-Path -LiteralPath (Join-Path $dist "OpenShapeBridge.exe"))) {
  Write-Output "未找到 dist\OpenShapeBridge.exe，请先运行 scripts/build-go.ps1"
  exit 1
}

$env:PATH = "$dist;$mingw;$occt\bin;$env:PATH"
$env:CGO_ENABLED = "1"
# CGO 编译参数必须与 scripts/build-go.ps1 完全一致：openNURBS 的宏决定类内存布局。
$env:CGO_CXXFLAGS = "-I$occt\include\opencascade -I$openNurbsSource -DON_COMPILER_MSC -DWIN64 -DUNICODE -D_UNICODE -DNOMINMAX -std=gnu++17 -fno-strict-aliasing"
$exclude = "Draw|Test|OpenGl|IVtk|D3D|Vtk|QAD|Viewer"
$libs = (Get-ChildItem (Join-Path $occt "lib") -Filter "libTK*.dll.a" |
  Where-Object { $_.Name -notmatch $exclude } |
  ForEach-Object { $_.FullName }) -join " "
$env:CGO_LDFLAGS = "-Wl,--start-group `"$openNurbs`" $libs -Wl,--end-group -luser32 -lgdi32 -lcomdlg32 -lole32 -luuid -lwinmm -lws2_32 -lshlwapi -lrpcrt4 -ldwrite"

Push-Location $goDir
try {
  & $go test ./... @args
  exit $LASTEXITCODE
} finally {
  Pop-Location
}
