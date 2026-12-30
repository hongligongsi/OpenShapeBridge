# 构建 IfcOpenShell 0.7.1（LGPL-3.0）静态库：libIfcParse.a / libIfcGeom.a / libIfcGeom_ifcX.a。
#
# 产物供 build-go.ps1 静态链接进 Go 单二进制，使 IFC 的参数化几何
# （IfcExtrudedAreaSolid / IfcBooleanResult 等）能在 OCCT 内核里精确求解。
#
# 依赖（均可通过环境变量覆盖）：
#   IFCO_ROOT   IfcOpenShell 检出根目录（含 src/），缺失时自动 git clone v0.7.1
#   OCCT_ROOT   OpenCascade 开发包根目录（include/opencascade 与 lib）
#   MINGW_BIN   MinGW-w64 (UCRT) 的 bin 目录
#   BOOST_ROOT  Boost 1.83 源码根目录，缺失时自动下载并编译所需 5 个静态库
#
# 注意：Boost 的 b2 引擎需要用 tools/build/src/engine/build.sh gcc 在 Git Bash 里编
# （bootstrap.bat 只认 MSVC），编译产物放 stage/lib/simple（无 toolset 标签的别名，
# 解决 IfcOpenShell 的 FindBoost 不识别 mgw16 命名的问题）。
#
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts/build-ifcopenshell.ps1
param()

$ErrorActionPreference = "Stop"
$ifcRoot = if ($env:IFCO_ROOT) { $env:IFCO_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\ifcopenshell" }
$occt = if ($env:OCCT_ROOT) { $env:OCCT_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\occt-msys2\ucrt64" }
$mingw = if ($env:MINGW_BIN) { $env:MINGW_BIN } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\mingw64\mingw64\bin" }
$boostRoot = if ($env:BOOST_ROOT) { $env:BOOST_ROOT } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\boost_1_83_0" }
$cmake = Join-Path $env:USERPROFILE ".workbuddy\binaries\cmake-portable\bin\cmake.exe"

foreach ($p in @($mingw, (Join-Path $occt "include\opencascade"))) {
  if (-not (Test-Path -LiteralPath $p)) { throw "缺少构建依赖：$p" }
}

# ---------- 1. 源码 ----------
if (-not (Test-Path -LiteralPath (Join-Path $ifcRoot "src\ifcparse"))) {
  Write-Output "CLONE IfcOpenShell v0.7.1 -> $ifcRoot"
  New-Item -ItemType Directory -Force -Path (Split-Path $ifcRoot) | Out-Null
  git clone --branch v0.7.1 --depth 1 https://github.com/IfcOpenShell/IfcOpenShell.git $ifcRoot
  if ($LASTEXITCODE -ne 0) { throw "git clone 失败。" }
}

# ---------- 2. Boost 静态库 ----------
$boostAlias = Join-Path $boostRoot "stage\lib\simple"
$boostNeed = @("libboost_system", "libboost_thread", "libboost_program_options", "libboost_regex", "libboost_date_time")
if (-not ($boostNeed | Where-Object { Test-Path -LiteralPath (Join-Path $boostAlias "$_-mt-x64.a") })) {
  Write-Output "BUILD Boost 1.83 -> $boostRoot"
  if (-not (Test-Path -LiteralPath $boostRoot)) {
    New-Item -ItemType Directory -Force -Path (Split-Path $boostRoot) | Out-Null
    $boostZip = Join-Path (Split-Path $boostRoot) "boost_1_83_0.zip"
    $boostUrl = "https://archives.boost.io/release/1.83.0/source/boost_1_83_0.zip"
    & (Join-Path $mingw "curl.exe") -L -o $boostZip $boostUrl
    tar -xf $boostZip -C (Split-Path $boostRoot)
    if (-not (Test-Path -LiteralPath $boostRoot)) { throw "Boost 下载 / 解压失败。" }
  }
  Push-Location $boostRoot
  try {
    $env:PATH = "$mingw;$env:PATH"
    # b2 引擎用 Git Bash 的 build.sh 编译（bootstrap.bat 不支持 gcc 工具链）
    if (-not (Test-Path -LiteralPath (Join-Path $boostRoot "b2.exe"))) {
      & "C:\Program Files\Git\bin\bash.exe" -lc "cd /c/Users/hongliwang/.workbuddy/binaries/boost_1_83_0/tools/build/src/engine && ./build.sh gcc"
      if (-not (Test-Path -LiteralPath (Join-Path $boostRoot "tools\build\src\engine\b2.exe"))) { throw "b2 引擎编译失败。" }
      Copy-Item (Join-Path $boostRoot "tools\build\src\engine\b2.exe") (Join-Path $boostRoot "b2.exe")
      Copy-Item (Join-Path $boostRoot "tools\build\src\engine\jam_src\b2.exe") (Join-Path $boostRoot "b2.exe") -ErrorAction SilentlyContinue
    }
    & (Join-Path $boostRoot "b2.exe") toolset=gcc variant=release link=static threading=multi `
      --with-system --with-thread --with-program_options --with-regex --with-date_time `
      stage
    if ($LASTEXITCODE -ne 0) { throw "Boost stage 编译失败。" }
  } finally { Pop-Location }
  # FindBoost 按 "-mt[-x64][-1_83]" 后缀搜索，MinGW 产物带 -mgw16 标签不识别；
  # 造一套简单命名的别名（libboost_x-mt.a 等四种）供 FindBoost 精确匹配。
  New-Item -ItemType Directory -Force -Path $boostAlias | Out-Null
  Get-ChildItem (Join-Path $boostRoot "stage\lib") -Filter "libboost_*-mt*.a" | ForEach-Object {
    $base = $_.Name -replace "-mt-x64-1_83\.a$", "-mt.a" -replace "-mt-1_83\.a$", "-mt.a"
    Copy-Item $_.FullName (Join-Path $boostAlias $base) -Force
    $plain = $base -replace "-mt\.a$", ".a"
    Copy-Item $_.FullName (Join-Path $boostAlias $plain) -Force
    $full = $_.Name
    Copy-Item $_.FullName (Join-Path $boostAlias $full) -Force
  }
}

# ---------- 2. MinGW strtod_l 补丁（正确性 + 性能） ----------
# 上游 0.7.1 的 MinGW 分支用 stringstream 自实现 strtod_l，有两个问题：
#   1) 完全消费数字串时 eofbit 置位使 tellg() 返回 -1，*end 落到字符串前的野字节，
#      ParseFloat 对任何 REAL 恒失败，所有小数被归为 KEYWORD（报 Entity with name
#      '0.00001' not found、属性错位、几何全灭）；
#   2) 每个 REAL 都构造一次 stringstream + locale，大 IFC 文件解析很慢。
# 这里幂等地把该实现替换为 C++17 std::from_chars 版本：失败时 *end 指回起始，
# 成功时 *end 指向解析末尾，并兼容 strtod 接受、from_chars 不接受的前导 '+'。
$ifcParseCpp = Join-Path $ifcRoot "src\ifcparse\IfcParse.cpp"
$newShim = @'
double strtod_l(const char* start, char** end, locale_t loc) {
	(void)loc;
	if (!start) {
		if (end) *end = nullptr;
		return 0;
	}
	const char* first = start;
	if (*first == '+') ++first; // strtod 接受前导 +，from_chars 不接受
	const char* last = first + std::strlen(first);
	double d = 0;
	auto res = std::from_chars(first, last, d);
	if (res.ec != std::errc()) {
		// 解析失败（如 IFCWALL 等关键字或非法数字）：end 指回起始处，调用方按 *pEnd != 0 拒绝。
		if (end) *end = const_cast<char*>(start);
		return 0;
	}
	if (end) *end = const_cast<char*>(res.ptr);
	return d;
}
'@
$patchMarker = "std::from_chars(first, last, d)"
$cppText = Get-Content -LiteralPath $ifcParseCpp -Raw -Encoding UTF8
if ($cppText.Contains($patchMarker)) {
  Write-Output "PATCH IfcParse.cpp strtod_l 已是 from_chars 版本，跳过"
} else {
  $shimPattern = '(?s)double strtod_l\(const char\* start, char\*\* end, locale_t loc\) \{.*?\r?\n\}'
  $found = [regex]::Matches($cppText, $shimPattern)
  if ($found.Count -ne 1) {
    throw "IfcParse.cpp 的 MinGW strtod_l 实现与预期不符（匹配 $($found.Count) 处），补丁未应用（上游可能已改版）。"
  }
  $cppText = [regex]::Replace($cppText, $shimPattern, { param($m) $newShim.TrimEnd() })
  if (-not $cppText.Contains("#include <charconv>")) {
    $cppText = $cppText -replace "(#if defined\(__MINGW64__\) \|\| defined\(__MINGW32__\)\r?\n)", "`$1#include <charconv>`n"
  }
  # UTF8 无 BOM 写回，避免 PS5 的 Set-Content 加 BOM 干扰 g++
  [System.IO.File]::WriteAllText($ifcParseCpp, $cppText, (New-Object System.Text.UTF8Encoding($false)))
  Write-Output "PATCH IfcParse.cpp strtod_l 已替换为 from_chars 版本"
}

# ---------- 3. CMake 配置 + 编译 ----------
$buildDir = Join-Path $ifcRoot "build-mingw"
New-Item -ItemType Directory -Force -Path $buildDir | Out-Null
$env:PATH = "$mingw;$env:PATH"
$ifcSrc = Join-Path $ifcRoot "cmake"

# 注意：PowerShell 在 -DNAME=$var 这种「参数名位置」不插值变量（会传字面 $var），
# 带变量/子表达式的 -D 参数必须先拼成完整字符串再传。
& $cmake -S $ifcSrc -B $buildDir -G "MinGW Makefiles" `
  "-DCMAKE_BUILD_TYPE=Release" `
  "-DBOOST_ROOT=$boostRoot" "-DBOOST_LIBRARYDIR=$boostAlias" `
  "-DOCC_INCLUDE_DIR=$(Join-Path $occt 'include\opencascade')" "-DOCC_LIBRARY_DIR=$(Join-Path $occt 'lib')" `
  "-DMINIMAL_BUILD=ON" "-DBUILD_SHARED_LIBS=OFF" `
  "-DBUILD_IFCPYTHON=OFF" "-DBUILD_CONVERT=OFF" "-DBUILD_EXAMPLES=OFF" `
  "-DSCHEMA_VERSIONS=2x3;4"
if ($LASTEXITCODE -ne 0) { throw "CMake 配置失败。" }

# 只编 IFC2x3 / IFC4 两个 schema（覆盖工程实践绝大多数文件）。默认的全 12 schema 会把
# 同一份巨型模板代码编译 12 遍，MinGW g++ 并行编译时单文件可占数 GB 内存，-j8 极易
# 进程被杀（0x40010004）。-j2 保持低并行度，编译时间换稳定性；不支持 IFC4x 系列时
# Go 侧会收到 E_IFC_SCHEMA 并回退轻量解析器。
& $cmake --build $buildDir -j2
if ($LASTEXITCODE -ne 0) { throw "CMake 编译失败。" }

Write-Output "BUILT $buildDir\libIfcParse.a libIfcGeom.a libIfcGeom_ifc*.a"
