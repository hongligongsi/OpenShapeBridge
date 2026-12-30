# 构建「OpenShapeBridge」Go 版单二进制（CGO 链接 OpenCascade）。
#
# 依赖（均可通过环境变量覆盖）：
#   GO_EXE      Go 1.22+ 可执行文件，默认取 PATH 中的 go
#   OCCT_ROOT   OpenCascade 开发包根目录（含 include/opencascade 与 lib/libTK*.dll.a）
#   MINGW_BIN   MinGW-w64 (UCRT) 的 bin 目录，提供 g++ 与链接器
#
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts/build-go.ps1
# 产物：
#   go-backend/dist/OpenShapeBridge.exe（前端已内嵌；运行期 DLL 见 go-backend/dist/*.dll）
param(
  [string]$OutFile = ""
)

$ErrorActionPreference = "Stop"
$root = Resolve-Path (Join-Path $PSScriptRoot "..")
$goDir = Join-Path $root "go-backend"
if (-not $OutFile) { $OutFile = Join-Path $goDir "dist\OpenShapeBridge.exe" }

$go = if ($env:GO_EXE) { $env:GO_EXE } else { (Get-Command go -ErrorAction SilentlyContinue).Source }
if (-not $go) { $go = Join-Path $env:USERPROFILE ".workbuddy\binaries\go\go\bin\go.exe" }
$occt = if ($env:OCCT_ROOT) { $env:OCCT_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\occt-msys2\ucrt64" }
$mingw = if ($env:MINGW_BIN) { $env:MINGW_BIN } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\mingw64\mingw64\bin" }
$openNurbs = if ($env:OPENNURBS_LIB) { $env:OPENNURBS_LIB } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\opennurbs\build-mingw-ucrt\libopennurbs.a" }
$openNurbsSource = if ($env:OPENNURBS_SOURCE) { $env:OPENNURBS_SOURCE } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\opennurbs\src" }
# IfcOpenShell 0.7.1（LGPL-3.0）：IFC 精确几何内核，静态链接。IFCO_ROOT 指向仓库检出根目录
# （内含 src/ 与 build-mingw/ 编译产物），缺失时自动调用 build-ifcopenshell.ps1 从零构建。
$ifcRoot = if ($env:IFCO_ROOT) { $env:IFCO_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\ifcopenshell" }
$ifcSource = Join-Path $ifcRoot "src"
$ifcBuild = Join-Path $ifcRoot "build-mingw"
$boostRoot = if ($env:BOOST_ROOT) { $env:BOOST_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\boost_1_83_0" }

foreach ($p in @($go, (Join-Path $occt "include\opencascade"), $mingw)) {
  if (-not (Test-Path -LiteralPath $p)) { throw "缺少构建依赖：$p（可通过 GO_EXE / OCCT_ROOT / MINGW_BIN 指定）" }
}

if (-not (Test-Path -LiteralPath $openNurbs)) {
  $env:OPENNURBS_LIB = $openNurbs
  $env:OPENNURBS_SOURCE = $openNurbsSource
  $env:MINGW_BIN = $mingw
  & (Join-Path $PSScriptRoot "build-opennurbs.ps1")
  if (-not (Test-Path -LiteralPath $openNurbs)) { throw "openNURBS 静态库构建失败。" }
}

# IfcOpenShell 静态库缺失时自动补建（耗时较长：全 schema 几何实现 + Boost 编译）。
$ifcLibs = @("libIfcParse.a", "libIfcGeom.a", "libIfcGeom_ifc2x3.a", "libIfcGeom_ifc4.a")
if ($ifcLibs | Where-Object { -not (Test-Path -LiteralPath (Join-Path $ifcBuild $_)) }) {
  $env:IFCO_ROOT = $ifcRoot
  $env:MINGW_BIN = $mingw
  $env:BOOST_ROOT = $boostRoot
  & (Join-Path $PSScriptRoot "build-ifcopenshell.ps1")
  if ($ifcLibs | Where-Object { -not (Test-Path -LiteralPath (Join-Path $ifcBuild $_)) }) { throw "IfcOpenShell 静态库构建失败。" }
}

# 仅供链接阶段解析符号；运行期 DLL 放在 exe 同级目录，不需要这些 PATH。
$env:PATH = "$mingw;$occt\bin;$env:PATH"
$env:CGO_ENABLED = "1"
# IfcFile.h / IfcSchema.h / Argument.h 直接 include <boost/*>，编译 bridge 需要 Boost 头目录。
# SCHEMA_SEQ 是 boost 预处理器序列（Kernel.h / IfcGeomIterator.h 按它展开 schema 头与注册表），
# 必须与 build-ifcopenshell.ps1 的 -DSCHEMA_VERSIONS="2x3;4" 严格一致；
# HAS_SCHEMA_* 与 CMake 注入的 CXX_DEFINES 对齐，保证条件编译分支一致。
$ifcSchemaDefines = "-DSCHEMA_SEQ=(2x3)(4) -DHAS_SCHEMA_2x3 -DHAS_SCHEMA_4"
$env:CGO_CXXFLAGS = "-I$occt\include\opencascade -I$openNurbsSource -I$ifcSource -I$boostRoot $ifcSchemaDefines -DON_COMPILER_MSC -DWIN64 -DUNICODE -D_UNICODE -DNOMINMAX -std=gnu++17 -fno-strict-aliasing"

# 排除可视化/测试类模块，只保留数据交换所需的 TK 库（减少链接体积与运行期依赖）
$exclude = "Draw|Test|OpenGl|IVtk|D3D|Vtk|QAD|Viewer"
$libs = (Get-ChildItem (Join-Path $occt "lib") -Filter "libTK*.dll.a" |
  Where-Object { $_.Name -notmatch $exclude } |
  ForEach-Object { $_.FullName }) -join " "

# IfcOpenShell（IfcParse / IfcGeom schema-agnostic / IfcGeom_ifcX）与 Boost 静态库
# 一并放进 --start-group：静态库符号按需拉取，组内顺序无关，
# 避免手工排列链接顺序（IfcGeom 依赖 IfcParse 依赖 Boost，互相交叠）。
# 这里用普通 foreach 收集路径，不写「管道 + 嵌套 scriptblock + 反引号引号」：
# PowerShell 5 解析器在跨行管道、括号嵌套与转义引号叠加时容易报语法错误（原第 79 行问题）。
$ifcLinkLibs = @()
foreach ($name in @("libIfcGeom.a", "libIfcGeom_ifc2x3.a", "libIfcGeom_ifc4.a", "libIfcGeom_ifc4x1.a",
    "libIfcGeom_ifc4x2.a", "libIfcGeom_ifc4x3.a", "libIfcGeom_ifc4x3_rc1.a", "libIfcGeom_ifc4x3_rc2.a",
    "libIfcGeom_ifc4x3_rc3.a", "libIfcGeom_ifc4x3_rc4.a", "libIfcGeom_ifc4x3_add1.a", "libIfcGeom_ifc4x3_add2.a",
    "libIfcParse.a")) {
  $libPath = Join-Path $ifcBuild $name
  if (Test-Path -LiteralPath $libPath) { $ifcLinkLibs += $libPath }
}
$boostSimpleDir = Join-Path $boostRoot "stage\lib\simple"
$boostLibs = @()
foreach ($name in @("libboost_system-mt-x64.a", "libboost_thread-mt-x64.a", "libboost_program_options-mt-x64.a",
    "libboost_regex-mt-x64.a", "libboost_date_time-mt-x64.a")) {
  $libPath = Join-Path $boostSimpleDir $name
  if (Test-Path -LiteralPath $libPath) { $boostLibs += $libPath }
}

# 路径可能含空格，统一加双引号（带空格的路径必须引起来，否则 ld 会拆参数）。
# 用普通 foreach + 单引号拼接引号字符，避免在字符串里嵌套 scriptblock 与转义引号。
$ifcQuotedList = @()
foreach ($libPath in $ifcLinkLibs) { $ifcQuotedList += ('"' + $libPath + '"') }
$ifcQuoted = $ifcQuotedList -join " "
$boostQuotedList = @()
foreach ($libPath in $boostLibs) { $boostQuotedList += ('"' + $libPath + '"') }
$boostQuoted = $boostQuotedList -join " "

$env:CGO_LDFLAGS = "-Wl,--start-group `"$openNurbs`" $libs $ifcQuoted $boostQuoted -Wl,--end-group -luser32 -lgdi32 -lcomdlg32 -lole32 -luuid -lwinmm -lws2_32 -lshlwapi -lrpcrt4 -ldwrite -lbcrypt -lwinpthread"

# 把最新前端构建产物镜像进 Go 的嵌入目录，避免二进制里带旧页面
$webSrc = Join-Path $root "dist"
$webDst = Join-Path $goDir "internal\server\webdist"
if (Test-Path -LiteralPath (Join-Path $webSrc "index.html")) {
  if (Test-Path -LiteralPath $webDst) { Remove-Item -LiteralPath $webDst -Recurse -Force }
  Copy-Item -LiteralPath $webSrc -Destination $webDst -Recurse -Force
  Write-Output "SYNCED webdist <- dist"
}

# 前端需先构建：npm run build；缺省时沿用仓库内已有的 webdist
Push-Location $goDir
try {
  & $go build -trimpath -ldflags="-s -w" -o $OutFile ./cmd/openshapebridge
  if ($LASTEXITCODE -ne 0) { throw "go build 失败（退出码 $LASTEXITCODE）" }
  Write-Output ("BUILT " + $OutFile + " " + [math]::Round((Get-Item $OutFile).Length / 1MB, 2) + "MB")
} finally {
  Pop-Location
}

# 收集运行期 DLL：静态链接 openNURBS / IfcOpenShell 会引入额外的 OpenCascade 模块依赖，
# 链接期能解析符号，但运行期 Windows 只认 DLL——缺一个就是 0xC0000135（STATUS_DLL_NOT_FOUND），
# 表现为「双击就闪退、控制台无任何输出」。这里按 PE 导入表递归补齐，保证 dist 自包含。
$resolveRuntime = Join-Path $PSScriptRoot "resolve-runtime-dlls.ps1"
if (Test-Path -LiteralPath $resolveRuntime) {
  & powershell -NoProfile -ExecutionPolicy Bypass -File $resolveRuntime -Exe $OutFile -OutDir (Split-Path -Parent $OutFile) `
    -OcctBin (Join-Path $occt "bin") -MingwBin $mingw
  if ($LASTEXITCODE -ne 0) { throw "运行期 DLL 收集失败：存在无法解析的依赖（退出码 $LASTEXITCODE）。" }
}
