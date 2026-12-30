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
#   IFCO_ROOT        IfcOpenShell 0.7.1 根目录（含 src/ 与 build-mingw/build-linux 编译产物）。
#                    可选：提供时静态链接 IfcOpenShell 精确 IFC 内核（LGPL-3.0，需另行构建，
#                    见 scripts/build-ifcopenshell.ps1 的同等配方）；缺省时编译 OSB_NO_IFCOPENSHELL
#                    stub，IFC 转换自动回退轻量面片解析器（见 ifcopenshell_bridge.cpp 顶部说明）。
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
  # openNURBS v9.2.26342.13001 上游笔误：opennurbs_archive.cpp:17215 写成「0 == m_chunk」，
  # 把整数与 ON_SimpleArray 对象直接比较；GCC 12+（Debian bookworm）报 ambiguous overload
  # 而中止编译。同文件其余 20+ 处判断空数组均用 m_chunk.Count()，这里只匹配整行
  # 「    && 0 == m_chunk」补上 .Count()：不能用宽泛的 /0 == m_chunk/ 整行替换，
  # 否则会误伤 7608 行原本正确的「if (0 == m_chunk.Count())」；替换侧 \&\& 防止 sed
  # 把 & 展开为整段匹配串。幂等，重复执行无副作用。
  sed -i 's/^    \&\& 0 == m_chunk$/    \&\& 0 == m_chunk.Count()/' "$OPENNURBS_SRC/opennurbs_archive.cpp"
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
# 3) IfcOpenShell 精确 IFC 内核（可选：IFCO_ROOT 提供已编译静态库时启用）
# ---------------------------------------------------------------------------
IFCO_DEFINES=""
IFCO_INCS=""
IFCO_LIBS=""
if [ -n "${IFCO_ROOT:-}" ] && [ -d "$IFCO_ROOT/src/ifcparse" ]; then
  IFCO_BUILD="${IFCO_BUILD:-$IFCO_ROOT/build-linux}"
  if [ "$(ls "$IFCO_BUILD"/libIfcGeom*.a "$IFCO_BUILD"/libIfcParse.a 2>/dev/null | wc -l)" -lt 2 ]; then
    echo "IFCO_ROOT 指定的目录里缺少 IfcOpenShell 静态库产物：$IFCO_BUILD"; exit 1
  fi
  # 编译 bridge 需要两套头文件：IfcOpenShell（src/ 相对包含）与 Boost（IFC 头里用 shared_ptr/function）。
  [ -d "${BOOST_ROOT:-/nonexistent}/boost" ] || { echo "启用 IfcOpenShell 需要 BOOST_ROOT 指向 Boost 源码根（含 boost/ 头目录）"; exit 1; }
  IFCO_INCS="-I$IFCO_ROOT/src -I$BOOST_ROOT"
  # 消费方必须带 SCHEMA_SEQ（boost 预处理器序列）与 HAS_SCHEMA_* 宏，与 IfcOpenShell 库的
  # CMake 构建配置对齐；顺序与 CMakeLists.txt 的 SCHEMA_VERSIONS 展开顺序一致。
  IFCO_DEFINES=""
  IFCO_SCHEMA_SEQ=""
  for s in 2x3 4 4x1 4x2 4x3_rc1 4x3_rc2 4x3_rc3 4x3_rc4 4x3 4x3_tc1 4x3_add1 4x3_add2; do
    if [ -f "$IFCO_BUILD/libIfcGeom_ifc${s}.a" ]; then
      IFCO_DEFINES="$IFCO_DEFINES -DHAS_SCHEMA_${s}"
      IFCO_SCHEMA_SEQ="${IFCO_SCHEMA_SEQ}(${s})"
    fi
  done
  [ -n "$IFCO_SCHEMA_SEQ" ] || { echo "IfcOpenShell 构建目录缺少 libIfcGeom_ifc*.a（schema 静态库）"; exit 1; }
  IFCO_DEFINES="$IFCO_DEFINES -DSCHEMA_SEQ=${IFCO_SCHEMA_SEQ}"
  IFCO_LIBS="$(ls "$IFCO_BUILD"/libIfcParse.a "$IFCO_BUILD"/libIfcGeom*.a)"
  # Boost 静态库：链接时按 IfcOpenShell 依赖放入组内；缺失时仅告警——部分符号可能已由
  # IfcOpenShell 内联化，真正缺符号会在链接期报错，再按报错补库即可。
  IFCO_BOOST=""
  for b in system thread program_options regex date_time; do
    f="$IFCO_BUILD/libboost_$b.a"
    [ -f "$f" ] && IFCO_BOOST="$IFCO_BOOST $f"
  done
  echo "==> IfcOpenShell 精确 IFC 内核：已启用"
else
  IFCO_INCS=""
  IFCO_DEFINES="-DOSB_NO_IFCOPENSHELL"
  IFCO_LIBS=""
  IFCO_BOOST=""
  echo "==> IfcOpenShell 精确 IFC 内核：未提供（IFC 走轻量面片回退）"
fi

# ---------------------------------------------------------------------------
# 4) Go CGO 构建
# ---------------------------------------------------------------------------
export CGO_ENABLED=1
# 消费方编译标志与 openNURBS 静态库保持一致（同为 Linux/GCC 默认平台检测，不带 Windows 专有宏）。
# -fno-strict-aliasing 同样必需：桥接代码与 openNURBS 头里的内联函数共享同一套类型双关假设。
export CGO_CXXFLAGS="-I$OCCT_ROOT/include/opencascade -I$OPENNURBS_SRC $IFCO_INCS $IFCO_DEFINES -std=gnu++17 -fno-strict-aliasing"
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
# IfcOpenShell 与 Boost 静态库一并放进 --start-group（符号按需拉取，顺序无关）。
export CGO_LDFLAGS="-Wl,--start-group ${ON_LIBS[*]} $OCCT_LIBS $IFCO_LIBS $IFCO_BOOST -Wl,--end-group -ldl -lpthread -lm"

echo "==> go build → $OUT_FILE"
mkdir -p "$(dirname "$OUT_FILE")"
(
  cd "$ROOT/go-backend"
  "$GO_EXE" build -trimpath -ldflags="-s -w" -o "$OUT_FILE" ./cmd/openshapebridge
)
echo "BUILT $OUT_FILE ($(du -m "$OUT_FILE" | cut -f1) MB)"
