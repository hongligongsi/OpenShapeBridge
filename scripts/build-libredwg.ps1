# build-libredwg.ps1 —— 构建 GNU LibreDWG 工具链（dwg2dxf 等），供 DWG 预览外部解码使用。
#
# 背景：DWG 是二进制专有格式，唯一的合法开源解码器是 GNU LibreDWG（GPL-3.0）。
# GPL 不允许把它的代码静态链接进本项目的单二进制再分发，因此采用「外部进程调用」：
# Go 服务端 RunDwgConverter 自动探测 PATH 中的 dwg2dxf（见 internal/engine/preview.go）。
# 本脚本把 dwg2dxf 构建到仓库外的工具链目录，并将其目录加入 PATH 即可零配置启用 DWG 预览。
#
# 许可要点：
#   - LibreDWG 源码不入本仓库（GPL 隔离），下载到本机工具链目录；
#   - 自建的 DWG 测试样本 tests/fixtures/reference_block.dwg 由 dwgadd（libredwg 自带生成器）
#     按本项目自绘几何生成，产物数据版权归我们，可入库；libredwg 自带的 ODA 系样本不要拷贝。
#   - 生成的 exe 是 GPL 程序，只在本机使用、不随本项目二进制分发，即满足 GPL。
#
# 用法（PowerShell 5.1+）：
#   powershell -ExecutionPolicy Bypass -File scripts\build-libredwg.ps1
#   可选：-Version 0.14  -ToolchainRoot <目录>
#
# 产物：C:\Users\<you>\.workbuddy\binaries\libredwg\libredwg-<ver>\build-ucrt\programs\dwg2dxf.exe

param(
    [string]$Version = "0.14",
    [string]$ToolchainRoot = (Join-Path $env:USERPROFILE ".workbuddy\binaries\libredwg")
)

$ErrorActionPreference = "Stop"

# 与 build-go.ps1 相同的便携 MinGW UCRT 工具链（gcc 16.2.0）。
$MingwBin = if ($env:MINGW_BIN) { $env:MINGW_BIN } else { Join-Path $env:USERPROFILE ".workbuddy\binaries\mingw64\mingw64\bin" }
$Gcc = Join-Path $MingwBin "gcc.exe"
if (-not (Test-Path -LiteralPath $Gcc)) { throw "缺少构建依赖：$Gcc（可通过 MINGW_BIN 指定 MinGW bin 目录）" }

New-Item -ItemType Directory -Force -Path $ToolchainRoot | Out-Null

# 1) 下载 GNU 官方发行版 tarball（内含预生成的 configure，不需要 autoconf/automake）。
$tarball = Join-Path $ToolchainRoot "libredwg-$Version.tar.xz"
if (-not (Test-Path -LiteralPath $tarball)) {
    Write-Host "DOWNLOAD $tarball"
    & curl.exe -sSL -o $tarball "https://ftp.gnu.org/gnu/libredwg/libredwg-$Version.tar.xz"
    if ($LASTEXITCODE -ne 0) { throw "下载 libredwg-$Version 失败，请检查网络或手动放置 tarball" }
}

# 2) 解压（PowerShell 5.1 无 xz 支持，借助 tar 的 libarchive 或 Python 兜底）。
$srcDir = Join-Path $ToolchainRoot "libredwg-$Version"
if (-not (Test-Path -LiteralPath (Join-Path $srcDir "configure"))) {
    Write-Host "EXTRACT $tarball"
    $tarOk = $false
    try { & tar -xf $tarball -C $ToolchainRoot; if ($LASTEXITCODE -eq 0) { $tarOk = $true } } catch { }
    if (-not $tarOk) {
        # 便携环境可能没有 xz：用 Python 的 lzma 兜底解压。
        $py = (Get-Command python -ErrorAction SilentlyContinue).Source
        if (-not $py) { throw "解压失败：本机既无支持 xz 的 tar，也没有 python。" }
        & $py -c "import lzma, tarfile, sys; tarfile.open(sys.argv[1], 'r:xz').extractall(sys.argv[2])" $tarball $ToolchainRoot
    }
}

# 3) pkg-config 桩：所有可选依赖（pcre2 / pslib / iconv）都被禁用或缺失，
#    configure 只要求 pkg-config 命令存在并回报版本；用桩脚本避免真实安装。
$stubDir = Join-Path $ToolchainRoot "stub-bin"
New-Item -ItemType Directory -Force -Path $stubDir | Out-Null
$stub = Join-Path $stubDir "pkg-config.bat"
@"
@echo off
if "%~1"=="--version" ( echo 0.29 & exit /b 0 )
if "%~1"=="--atleast-pkgconfig-version" ( echo 0.29 & exit /b 0 )
exit /b 1
"@ | Out-File -FilePath $stub -Encoding ascii

# 4) configure + make（静态构建，避免运行期 DLL 依赖）。
$buildDir = Join-Path $srcDir "build-ucrt"
New-Item -ItemType Directory -Force -Path $buildDir | Out-Null

$env:PATH = "$MingwBin;$stubDir;$env:PATH"
$env:CC = "gcc"

Write-Host "CONFIGURE libredwg-$Version（静态、无绑定、无文档）"
Push-Location $buildDir
try {
    & sh ../configure --disable-shared --disable-bindings --disable-docs 2>&1 | Select-Object -Last 3
    if ($LASTEXITCODE -ne 0) { throw "configure 失败，详见 $buildDir\configure-out.log" }

    Write-Host "BUILD（约 5-10 分钟，取决于机器）"
    & make -j 8 2>&1 | Select-Object -Last 3
    if ($LASTEXITCODE -ne 0) { throw "make 失败，详见 $buildDir\make-out.log" }
} finally {
    Pop-Location
}

$dwg2dxf = Join-Path $buildDir "programs\dwg2dxf.exe"
if (-not (Test-Path -LiteralPath $dwg2dxf)) { throw "构建完成但找不到 $dwg2dxf" }

Write-Host ""
Write-Host "BUILT $dwg2dxf"
& $dwg2dxf --version
Write-Host ""
Write-Host "启用 DWG 预览：把 "$buildDir\programs" 加入 PATH，重启 OpenShapeBridge 即可被自动探测。"
Write-Host "  或显式配置环境变量：CX_DWG_CONVERTER_CMD=""$dwg2dxf"" -y -o {output} {input}"
