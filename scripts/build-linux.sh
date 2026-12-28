#!/usr/bin/env bash
# 构建「OpenShapeBridge」Go 版单二进制（Linux，CGO 链接 OpenCascade + openNURBS 静态库）。
#
# 与 Windows 侧 scripts/build-go.ps1 + scripts/build-opennurbs.ps1 等价，供 Docker 镜像（docker/Dockerfile）
# 与 Linux 主机直接构建使用。产物是自带前端的单二进制，运行期只需 OCCT 动态库与 7za（压缩包导入用）。
#
# 依赖：bash、g++/gcc、make、cmake、git（首次拉取 openNURBS 源码）、go 1.24+、OCCT 开发包。
#
# 环境变量（均可选）：
#   OCCT_ROOT        OpenCascade 安装前缀（含 include/opencascade 与 lib/libTK*.so）。默认 /opt/occt
#   OPENNURBS_SRC    openNURBS 源码目录。默认 <repo>/.toolchain/opennurbs/src；不存在时按固定 tag 克隆
#   OPENNURBS_BUILD  openNURBS 构建目录。默认 <repo>/.toolchain/opennurbs/build-linux
#   OUT_FILE         二进制输出路径。默认 go-backend/dist/OpenShapeBridge
#   GO_EXE           go 可执行文件。默认 PATH 中的 go
#
# 用法：
#   bash scripts/build-linux.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OCCT_ROOT="${OCCT_ROOT:-/opt/occt}"
GO_EXE="${GO_EXE:-go}"
OUT_FILE="${OUT_FILE:-$ROOT/go-backend/dist/OpenShapeBridge}"
# openNURBS 固定 tag：与 docs/third-party-notices.md 声明的版本保持一致（McNeel 官方 tag）。
OPENNURBS_REF="v9.2.26342.13001"
OPENNURBS_SRC="${OPENNURBS_SRC:-$ROOT/.toolchain/opennurbs/src}"
OPENNURBS_BUILD="${OPENNURBS_BUILD:-$ROOT/.toolchain/opennurbs/build-linux}"

echo "==> 检查工具链"
command -v "$GO_EXE" >/dev/null || { echo "缺少 go（可用 GO_EXE 指定）"; exit 1; }
command -v g++ >/dev/null || { echo "缺少 g++"; exit 1; }
command -v cmake >/dev/null || { echo "缺少 cmake"; exit 1; }
[ -d "$OCCT_ROOT/include/opencascade" ] || { echo "缺少 OCCT 开发包：$OCCT_ROOT/include/opencascade（可用 OCCT_ROOT 指定）"; exit 1; }

# ---------------------------------------------------------------------------
# 1) openNURBS 静态库（CMake，含 vendored freetype / Z_PREFIX zlib / android_uuid）
#
# Linux 平台 opennurbs_system.h 自动定义 OPENNURBS_FREETYPE_SUPPORT，
# 字体度量走 vendored FreeType，因此必须用上游 CMake 构建（手挑源文件会漏掉 freetype263）。
# -fno-strict-aliasing 是必需的：openNURBS 大量使用把 double 成员当 3D 向量 reinterpret 的
# 类型双关写法（如 ON_PlaneEquation::Create），GCC 在 -O2 严格别名下会把写入优化掉，
# 导致所有平面方程常量变 0、旋转面/平面曲面的 GetNurbForm 全部失败（Windows 侧踩过同一坑）。
# ---------------------------------------------------------------------------
if [ ! -f "$OPENNURBS_BUILD/libOpenNURBS.a" ]; then
  if [ ! -f "$OPENNURBS_SRC/CMakeLists.txt" ]; then
    echo "==> 克隆 openNURBS $OPENNURBS_REF"
    command -v git >/dev/null || { echo "缺少 git（首次构建需要克隆 openNURBS 源码）"; exit 1; }
    mkdir -p "$(dirname "$OPENNURBS_SRC")"
    git clone --depth 1 --branch "$OPENNURBS_REF" https://github.com/mcneel/opennurbs.git "$OPENNURBS_SRC"
  fi
  echo "==> 构建 openNURBS 静态库 → $OPENNURBS_BUILD"
  cmake -S "$OPENNURBS_SRC" -B "$OPENNURBS_BUILD" \
    -DCMAKE_BUILD_TYPE=Release \
    -DOPENNURBS_BUILD_STATIC=ON \
    -DCMAKE_POSITION_INDEPENDENT_CODE=ON \
    -DCMAKE_C_FLAGS="-fno-strict-aliasing" \
    -DCMAKE_CXX_FLAGS="-fno-strict-aliasing"
  cmake --build "$OPENNURBS_BUILD" -j"$(nproc)"
fi

# 四个静态库都在构建目录下（freetype / zlib / android_uuid 在各自子目录）。
ON_LIBS=(
  "$OPENNURBS_BUILD/libOpenNURBS.a"
  "$OPENNURBS_BUILD/freetype263/libopennurbs_public_freetype.a"
  "$OPENNURBS_BUILD/zlib/libzlib.a"
  "$OPENNURBS_BUILD/android_uuid/libandroid_uuid.a"
)
for lib in "${ON_LIBS[@]}"; do
  [ -f "$lib" ] || { echo "缺少 openNURBS 产物：$lib"; exit 1; }
done

# ---------------------------------------------------------------------------
# 2) 同步前端构建产物到 Go 嵌入目录（与 build-go.ps1 行为一致）
# ---------------------------------------------------------------------------
if [ -f "$ROOT/dist/index.html" ]; then
  rm -rf "$ROOT/go-backend/internal/server/webdist"
  cp -r "$ROOT/dist" "$ROOT/go-backend/internal/server/webdist"
  echo "==> SYNCED webdist <- dist"
fi

# ---------------------------------------------------------------------------
# 3) Go CGO 构建
# ---------------------------------------------------------------------------
export CGO_ENABLED=1
# 消费方编译标志与 openNURBS 静态库保持一致（同为 Linux/GCC 默认平台检测，不带 Windows 专有宏）。
# -fno-strict-aliasing 同样必需：桥接代码与 openNURBS 头里的内联函数共享同一套类型双关假设。
export CGO_CXXFLAGS="-I$OCCT_ROOT/include/opencascade -I$OPENNURBS_SRC -std=gnu++17 -fno-strict-aliasing"
export CGO_CFLAGS="-fno-strict-aliasing"

# 排除可视化/测试类 TK 模块，只保留数据交换所需（与 build-go.ps1 的排除规则一致）。
EXCLUDE='Draw|Test|OpenGl|IVtk|D3D|Vtk|QAD|Viewer'
OCCT_LIBS=""
for f in "$OCCT_ROOT"/lib/libTK*.so; do
  name="$(basename "$f")"
  echo "$name" | grep -Eq "$EXCLUDE" && continue
  OCCT_LIBS="$OCCT_LIBS $f"
done
[ -n "$OCCT_LIBS" ] || { echo "在 $OCCT_ROOT/lib 下找不到 libTK*.so"; exit 1; }

# -ldl：openNURBS 在 Linux 用 dladdr 定位字体目录；-lpthread / -lm 为 freetype 与 Go 运行时所需。
export CGO_LDFLAGS="-Wl,--start-group ${ON_LIBS[*]} $OCCT_LIBS -Wl,--end-group -ldl -lpthread -lm"

echo "==> go build → $OUT_FILE"
mkdir -p "$(dirname "$OUT_FILE")"
(
  cd "$ROOT/go-backend"
  "$GO_EXE" build -trimpath -ldflags="-s -w" -o "$OUT_FILE" ./cmd/openshapebridge
)
echo "BUILT $OUT_FILE ($(du -m "$OUT_FILE" | cut -f1) MB)"
