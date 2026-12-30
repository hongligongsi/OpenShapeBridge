// ---------------------------------------------------------------------------
// openNURBS 桥接层：读取 Rhino 3DM 文件，转成 OpenCascade 拓扑，再交给
// （构建说明：静态库需以 -fno-strict-aliasing 编译，见 scripts/build-opennurbs.ps1）
// occt_bridge.cpp 的 STEP 写出器生成 STEP AP214。
//
// 为什么要有这个文件：
//   3DM 是 Rhino 的原生格式，但它背后的几何库 openNURBS 是 McNeel 官方以宽松许可开源的
//   （许可全文见 licenses/opennurbs-LICENSE.txt）。把它静态链接进 Go 单二进制之后，3DM 就成了
//   OpenShapeBridge 的「内置」格式——不再需要 CrossManager，也不需要本机安装 Rhino。
//   这是本项目里唯一能用开源库读取的 CAD 原生格式；SLDPRT / X_T / SAT 没有这种条件，仍只能走授权桥接。
//
// 转换策略（细节见各函数注释）：
//   ON_Brep        → 用「参数域裁剪曲线」逐面重建 OCCT 面，再把面缝合（sewing）成壳体 / 实体
//   ON_Extrusion   → 先让 openNURBS 自己生成 B-rep，再按 ON_Brep 处理
//   ON_SubD        → 取每张四边面的极限 NURBS 曲面（真正的 NURBS，不是网格），再缝合
//   ON_Mesh        → 每个三角面建成平面 B-Rep 面，共用顶点与边，封闭时包成实体
//   ON_InstanceRef → 块实例：找到实例定义，把其中的几何复制一份、施加实例变换后递归转换
//   ON_Curve       → 作为空间曲线（边）带进 STEP；点、注释、灯光等对象不转换，只计数
//
// 与 Go 侧的约定（和 occt_bridge.cpp 一致）：
//   - 入参路径用 C 字符串；3DM 路径内部转成 UTF-16 交给 openNURBS，中文路径不会出问题。
//   - 失败时把错误码字符串写进 err 缓冲区，Go 侧翻译成面向用户的中文错误。
//   - stats 是调用方提供的 int 数组（长度 STAT_COUNT），回传各类对象的计数，
//     供前端说明「转换了什么、跳过了什么」。
//   - rc：0 成功，非 0 失败。
//
// 编译要求：openNURBS 头文件与静态库（scripts/build-opennurbs.ps1 生成），以及与库完全一致的宏
//   ON_COMPILER_MSC / WIN64 / UNICODE / _UNICODE（由 scripts/build-go.ps1 注入）。
//   这些宏会改变 openNURBS 若干类的内存布局：消费方与库的定义必须一致，否则会编译通过但运行时随机崩溃。
//
// worker 的 stdout 是 JSON 协议通道（见 worker.go）：本文件不向 stdout 打印任何东西，
// openNURBS 的错误日志也传空的 ON_TextLog 丢弃；OCCT 的日志由 occt_bridge.cpp 的静默函数关闭。
// ---------------------------------------------------------------------------
#ifndef _USE_MATH_DEFINES
#define _USE_MATH_DEFINES
#endif
// windows.h（openNURBS 与 OCCT 都会包含它）会带进 min / max 宏，破坏标准库与 OCCT 的模板，先关掉。
#ifndef NOMINMAX
#define NOMINMAX
#endif

#include <algorithm>
#include <cmath>
#include <cstdlib>
#include <cstring>
#include <map>
#include <memory>
#include <mutex>
#include <string>
#include <utility>
#include <vector>

#include <opennurbs.h>

#include <Standard_Failure.hxx>
#include <Precision.hxx>
#include <gp_Pnt.hxx>
#include <gp_Pnt2d.hxx>
#include <gp_Vec.hxx>
#include <gp_Dir.hxx>
#include <Geom_BSplineCurve.hxx>
#include <Geom_BSplineSurface.hxx>
#include <Geom_Curve.hxx>
#include <Geom_Plane.hxx>
#include <Geom_Surface.hxx>
#include <Geom2d_BSplineCurve.hxx>
#include <Geom2d_Curve.hxx>
#include <TColgp_Array1OfPnt.hxx>
#include <TColgp_Array1OfPnt2d.hxx>
#include <TColgp_Array2OfPnt.hxx>
#include <TColStd_Array1OfReal.hxx>
#include <TColStd_Array1OfInteger.hxx>
#include <TColStd_Array2OfReal.hxx>
#include <BRep_Builder.hxx>
#include <BRepLib.hxx>
#include <BRepBuilderAPI_MakeVertex.hxx>
#include <BRepBuilderAPI_MakeEdge.hxx>
#include <BRepBuilderAPI_MakeWire.hxx>
#include <BRepBuilderAPI_MakeFace.hxx>
#include <BRepBuilderAPI_MakeSolid.hxx>
#include <BRepBuilderAPI_Sewing.hxx>
#include <BRepClass3d_SolidClassifier.hxx>
#include <TopoDS.hxx>
#include <TopoDS_Compound.hxx>
#include <TopoDS_Shape.hxx>
#include <TopoDS_Iterator.hxx>
#include <TopAbs.hxx>
#include <TopAbs_Orientation.hxx>
#include <TopAbs_ShapeEnum.hxx>
#include <ShapeFix_Face.hxx>
#include <ShapeFix_Wire.hxx>
#include <ShapeFix_Edge.hxx>

// 由 occt_bridge.cpp 实现，两个桥接层共用：把 OCCT 形状写成 STEP AP214，并关闭 OCCT 的日志打印。
// 共用的原因：3DM 路径与 IGES / STEP 路径必须产出完全一致的文件结构（AP214IS、mm），
// 各写一份的话日后很容易一个改了另一个忘改。
int cx_write_step_ap214(const TopoDS_Shape& shape, const char* outPath, char* err, int errLen);
// 共享的并行网格化 + 二进制 STL 写出（预览直读通道用，避免 3DM 预览先绕道 STEP 文件）。
int cx_mesh_write_stl(const TopoDS_Shape& shape, const char* outPath, int* triangles, char* err, int errLen);
void cx_silence_occt();

namespace {

// ---------------------------------------------------------------------------
// 统计信息。下标顺序与 Go 侧 rhino3dmStats 的读取方式一一对应，改这里必须同步改 Go。
// ---------------------------------------------------------------------------
enum StatIndex {
  STAT_BREPS = 0,        // 按 B-rep 处理的对象数（含挤出体转成的）
  STAT_EXTRUSIONS,       // 其中来自挤出体的个数
  STAT_SURFACES,         // 未裁剪的 NURBS 曲面对象数
  STAT_BREP_FACES,       // 从 B-rep 成功重建的面数
  STAT_FAILED_FACES,     // B-rep 中重建失败被丢弃的面数
  STAT_MESHES,           // 网格对象数
  STAT_MESH_TRIANGLES,   // 网格三角面总数
  STAT_SUBD_FACES,       // SubD 转出的极限曲面片数
  STAT_SUBD_SKIPPED,     // SubD 中无法转的四边面（n 边形等）数量
  STAT_CURVES,           // 作为空间曲线带出的曲线对象数
  STAT_INSTANCE_REFS,    // 块实例数
  STAT_SKIPPED,          // 无法转换的对象数（点、注释、灯光、未知类型……）
  STAT_FACES,            // 最终进入 STEP 的 OCCT 面总数（含网格三角面）
  STAT_COUNT
};

// 单个网格对象的三角面上限。超过的网格直接跳过并计入「未转换」：
// 每个三角面在 OCCT 里是一个带 3 条边的平面 B-Rep 面，STEP 体积约每面 1 KB，
// 百万级的网格会让内存与文件体积失控；这条上限是保护转换进程不至于被一个渲染网格拖垮。
constexpr long long kMaxMeshTriangles = 500000;

// 块实例的嵌套深度上限。Rhino 的块可以嵌套块，损坏或恶意构造的文件可能形成环；
// 到达上限后停止展开并把剩余对象计入「未转换」，而不是无限递归直到栈溢出。
constexpr int kMaxInstanceDepth = 16;

// openNURBS 要求在使用前调用一次 ON::Begin() 做全局初始化（内存池、锁等）。
// Go worker 是「一进程一任务」，但测试会在同一进程里连续转换多个文件，所以用 call_once
// 保证整个进程只初始化一次；刻意不调用 ON::End()——它会在 60 秒后释放静态对象，
// 之后再用 openNURBS 会拿到已失效的内存，而进程退出时操作系统会回收这些资源。
void EnsureOpenNurbsInitialized() {
  static std::once_flag once;
  std::call_once(once, []() { ON::Begin(); });
}

// 把 UTF-8 路径转成 openNURBS 期望的宽字符形式。
// 宽字符在 Windows 上是 UTF-16（MultiByteToWideChar），在 Linux/macOS 上 sizeof(wchar_t)==4，
// openNURBS 按 UTF-32 解释（见 upstream opennurbs_string.cpp 的 ON_StringLengthWideChar）。
// 不能直接使用窄字符 Read 重载：窄字符会受当前代码页 / C locale 影响，含中文的路径容易失败。
std::wstring Utf8ToWide(const char* text) {
  if (!text || !*text) return std::wstring();
#if defined(_WIN32)
  const int length = static_cast<int>(std::strlen(text));
  const int needed = MultiByteToWideChar(CP_UTF8, 0, text, length, nullptr, 0);
  if (needed <= 0) return std::wstring();
  std::wstring wide(static_cast<size_t>(needed), L'\0');
  MultiByteToWideChar(CP_UTF8, 0, text, length, &wide[0], needed);
  return wide;
#else
  // 手写 UTF-8 解码而非 std::wstring_convert：后者在 C++17 起已弃用，且在部分
  // libstdc++ 版本里对 UTF-16 转换支持不一致。非法字节统一替换为 U+FFFD，保证解码不中断。
  std::wstring wide;
  wide.reserve(std::strlen(text));
  const auto* p = reinterpret_cast<const unsigned char*>(text);
  while (*p != 0) {
    unsigned int cp = 0;
    int extra = 0;
    if (*p < 0x80) {
      cp = *p++;
    } else if ((*p & 0xE0) == 0xC0) {
      cp = *p++ & 0x1Fu; extra = 1;
    } else if ((*p & 0xF0) == 0xE0) {
      cp = *p++ & 0x0Fu; extra = 2;
    } else if ((*p & 0xF8) == 0xF0) {
      cp = *p++ & 0x07u; extra = 3;
    } else {
      ++p; cp = 0xFFFDu;
    }
    for (int i = 0; i < extra; ++i) {
      if ((*p & 0xC0) != 0x80) { cp = 0xFFFDu; break; }
      cp = (cp << 6) | (*p++ & 0x3Fu);
    }
    if (sizeof(wchar_t) >= 4) {
      wide.push_back(static_cast<wchar_t>(cp));  // Linux/macOS：UTF-32 码点
    } else if (cp <= 0xFFFFu) {
      wide.push_back(static_cast<wchar_t>(cp));
    } else {
      // 仅在 wchar_t 为 2 字节的平台上需要 UTF-16 代理对。
      cp -= 0x10000u;
      wide.push_back(static_cast<wchar_t>(0xD800u + (cp >> 10)));
      wide.push_back(static_cast<wchar_t>(0xDC00u + (cp & 0x3FFu)));
    }
  }
  return wide;
#endif
}

void SetError(char* err, int errLen, const char* message) {
  if (!err || errLen <= 0 || !message) return;
  std::strncpy(err, message, static_cast<size_t>(errLen - 1));
  err[errLen - 1] = '\0';
}

// ON_UUID 是 16 字节的 POD 结构，没有定义比较运算；直接按字节做成字符串当 map 的键。
// 同一进程内的结构布局一致，所以字节比较等价于 UUID 相等。
std::string UuidKey(const ON_UUID& id) {
  return std::string(reinterpret_cast<const char*>(&id), sizeof(ON_UUID));
}

// ---------------------------------------------------------------------------
// NURBS → OCCT
//
// 两边对控制点、阶数的定义一致，差别只在节点向量的编码：
//   openNURBS：m_knot 长度为 cv_count + degree - 1，首末节点各隐含一次重复（夹紧时首末重数 = degree），
//              内部重节点按重复值写；KnotMultiplicity(i) 返回该重复段的总重数。
//   OCCT    ：要求「互不相同的节点」+「每个节点的重数」两个数组，且 Σ重数 = cv_count + degree + 1。
// 因此这里先按 openNURBS 的总和（cv_count + degree - 1）自检，再把首尾重数各补 1 交给 OCCT；
// 对夹紧（clamped）曲线首尾重数补齐后正好变成 degree + 1，几何与参数域都不变。
// ---------------------------------------------------------------------------
struct KnotVector {
  std::vector<double> knots;
  std::vector<int> mults;
};

template <typename KnotAt, typename MultAt>
bool CollectKnots(int knotCount, KnotAt knotAt, MultAt multAt, int expectedSum, KnotVector& out) {
  out.knots.clear();
  out.mults.clear();
  for (int i = 0; i < knotCount; ++i) {
    const double knot = knotAt(i);
    if (!out.knots.empty() && knot == out.knots.back()) {
      // 重复写入的内部重节点：它的总重数已经计入前一个条目（KnotMultiplicity 返回整段重复的个数）。
      continue;
    }
    if (!out.knots.empty() && !(knot > out.knots.back())) return false;  // 节点必须严格递增
    out.knots.push_back(knot);
    out.mults.push_back(multAt(i));
  }
  if (out.knots.size() < 2) return false;
  long long sum = 0;
  for (int m : out.mults) {
    if (m <= 0) return false;
    sum += m;
  }
  if (sum != expectedSum) return false;
  // 补上 openNURBS 隐含的首尾各一次重复，使 Σ重数 满足 OCCT 的 cv_count + degree + 1。
  out.mults.front() += 1;
  out.mults.back() += 1;
  return true;
}

// ON 的曲线 / 曲面如果是「周期」形式（例如整圆柱的参数绕一圈首尾相接），节点向量不是夹紧形式，
// 而 OCCT 的周期构造函数对节点另有严格要求。统一先把两端夹紧：几何完全不变，只是把接缝变成
// 参数不同的两条边界（u_min 与 u_max）——这正好对应 Rhino 文件里接缝两侧裁剪曲线的存放方式。
void ClampPeriodic(ON_NurbsCurve& curve) {
  if (curve.IsPeriodic()) {
    curve.ClampEnd(0);
    curve.ClampEnd(1);
  }
}

void ClampPeriodic(ON_NurbsSurface& surface) {
  if (surface.IsPeriodic(0)) surface.ClampEnd(0, 2);
  if (surface.IsPeriodic(1)) surface.ClampEnd(1, 2);
}

// 取出 NURBS 形式。绝大多数对象本身就是 ON_NurbsCurve / ON_NurbsSurface，
// 其余（平面、旋转面、复合曲线……）由 openNURBS 自己做精确的 NURBS 转换。
bool NurbsForm(const ON_Curve& curve, ON_NurbsCurve& nurbs) {
  if (const ON_NurbsCurve* native = ON_NurbsCurve::Cast(&curve)) {
    nurbs = *native;
    return true;
  }
  // 先要求精确 NURBS；极少数解析曲线在默认 0 容差下无法表示时，放宽到 1e-6 mm 再试一次。
  if (curve.GetNurbForm(nurbs)) return true;
  return curve.GetNurbForm(nurbs, 1e-6) != 0;
}

bool NurbsForm(const ON_Surface& surface, ON_NurbsSurface& nurbs) {
  if (const ON_NurbsSurface* native = ON_NurbsSurface::Cast(&surface)) {
    nurbs = *native;
    return true;
  }
  // 先要求精确 NURBS；极少数解析曲面在默认 0 容差下无法表示时，放宽到 1e-6 mm 再试一次。
  if (surface.GetNurbForm(nurbs)) return true;
  return surface.GetNurbForm(nurbs, 1e-6) != 0;
}

// 3D NURBS 曲线 → Geom_BSplineCurve。数据不合法时返回空句柄。
Handle(Geom_BSplineCurve) ToBsplineCurve(const ON_NurbsCurve& source) {
  ON_NurbsCurve curve(source);
  ClampPeriodic(curve);
  const int degree = curve.Order() - 1;
  const int cvCount = curve.CVCount();
  if (degree < 1 || cvCount <= degree || curve.Dimension() != 3) return nullptr;

  KnotVector knots;
  if (!CollectKnots(curve.KnotCount(), [&](int i) { return curve.Knot(i); },
                    [&](int i) { return curve.KnotMultiplicity(i); }, cvCount + degree - 1, knots)) {
    return nullptr;
  }

  TColgp_Array1OfPnt poles(1, cvCount);
  for (int i = 0; i < cvCount; ++i) {
    ON_3dPoint point;
    if (!curve.GetCV(i, point)) return nullptr;
    poles.SetValue(i + 1, gp_Pnt(point.x, point.y, point.z));
  }

  // 有理判定：只有权重确实互不相同才用有理形式；全是同一个值（通常为 1）时用非有理形式，更稳也更小。
  bool rational = false;
  if (curve.IsRational()) {
    double firstWeight = 0.0;
    for (int i = 0; i < cvCount; ++i) {
      const double weight = curve.Weight(i);
      if (!(weight > 0.0)) return nullptr;  // OCCT 要求权因子为正
      if (i == 0) firstWeight = weight;
      else if (weight != firstWeight) rational = true;
    }
  }

  TColStd_Array1OfReal occtKnots(1, static_cast<int>(knots.knots.size()));
  TColStd_Array1OfInteger occtMults(1, static_cast<int>(knots.mults.size()));
  for (size_t i = 0; i < knots.knots.size(); ++i) {
    occtKnots.SetValue(static_cast<int>(i) + 1, knots.knots[i]);
    occtMults.SetValue(static_cast<int>(i) + 1, knots.mults[i]);
  }

  if (rational) {
    TColStd_Array1OfReal weights(1, cvCount);
    for (int i = 0; i < cvCount; ++i) weights.SetValue(i + 1, curve.Weight(i));
    return new Geom_BSplineCurve(poles, weights, occtKnots, occtMults, degree, Standard_False);
  }
  return new Geom_BSplineCurve(poles, occtKnots, occtMults, degree, Standard_False);
}

// 2D NURBS 曲线 → Geom2d_BSplineCurve（裁剪曲线在曲面参数域里的表示）。逻辑与 3D 版本相同。
Handle(Geom2d_BSplineCurve) ToBsplineCurve2d(const ON_NurbsCurve& source) {
  ON_NurbsCurve curve(source);
  ClampPeriodic(curve);
  const int degree = curve.Order() - 1;
  const int cvCount = curve.CVCount();
  if (degree < 1 || cvCount <= degree || curve.Dimension() != 2) return nullptr;

  KnotVector knots;
  if (!CollectKnots(curve.KnotCount(), [&](int i) { return curve.Knot(i); },
                    [&](int i) { return curve.KnotMultiplicity(i); }, cvCount + degree - 1, knots)) {
    return nullptr;
  }

  TColgp_Array1OfPnt2d poles(1, cvCount);
  for (int i = 0; i < cvCount; ++i) {
    // 当前 openNURBS 的 GetCV 只接受 3D / 4D 点引用；二维控制点先取 3D 再投影到 (x, y)。
    ON_3dPoint point;
    if (!curve.GetCV(i, point)) return nullptr;
    poles.SetValue(i + 1, gp_Pnt2d(point.x, point.y));
  }

  bool rational = false;
  if (curve.IsRational()) {
    double firstWeight = 0.0;
    for (int i = 0; i < cvCount; ++i) {
      const double weight = curve.Weight(i);
      if (!(weight > 0.0)) return nullptr;
      if (i == 0) firstWeight = weight;
      else if (weight != firstWeight) rational = true;
    }
  }

  TColStd_Array1OfReal occtKnots(1, static_cast<int>(knots.knots.size()));
  TColStd_Array1OfInteger occtMults(1, static_cast<int>(knots.mults.size()));
  for (size_t i = 0; i < knots.knots.size(); ++i) {
    occtKnots.SetValue(static_cast<int>(i) + 1, knots.knots[i]);
    occtMults.SetValue(static_cast<int>(i) + 1, knots.mults[i]);
  }

  if (rational) {
    TColStd_Array1OfReal weights(1, cvCount);
    for (int i = 0; i < cvCount; ++i) weights.SetValue(i + 1, curve.Weight(i));
    return new Geom2d_BSplineCurve(poles, weights, occtKnots, occtMults, degree, Standard_False);
  }
  return new Geom2d_BSplineCurve(poles, occtKnots, occtMults, degree, Standard_False);
}

// NURBS 曲面 → Geom_BSplineSurface。两个参数方向各自做节点翻译与自检。
Handle(Geom_Surface) ToBsplineSurface(const ON_NurbsSurface& source) {
  ON_NurbsSurface surface(source);
  ClampPeriodic(surface);
  const int uDegree = surface.Order(0) - 1;
  const int vDegree = surface.Order(1) - 1;
  const int uCount = surface.CVCount(0);
  const int vCount = surface.CVCount(1);
  if (uDegree < 1 || vDegree < 1 || uCount <= uDegree || vCount <= vDegree) return nullptr;

  KnotVector uKnots;
  KnotVector vKnots;
  if (!CollectKnots(surface.KnotCount(0), [&](int i) { return surface.Knot(0, i); },
                    [&](int i) { return surface.KnotMultiplicity(0, i); }, uCount + uDegree - 1, uKnots)) {
    return nullptr;
  }
  if (!CollectKnots(surface.KnotCount(1), [&](int i) { return surface.Knot(1, i); },
                    [&](int i) { return surface.KnotMultiplicity(1, i); }, vCount + vDegree - 1, vKnots)) {
    return nullptr;
  }

  TColgp_Array2OfPnt poles(1, uCount, 1, vCount);
  for (int i = 0; i < uCount; ++i) {
    for (int j = 0; j < vCount; ++j) {
      ON_3dPoint point;
      if (!surface.GetCV(i, j, point)) return nullptr;
      poles.SetValue(i + 1, j + 1, gp_Pnt(point.x, point.y, point.z));
    }
  }

  bool rational = false;
  if (surface.IsRational()) {
    double firstWeight = 0.0;
    for (int i = 0; i < uCount && !rational; ++i) {
      for (int j = 0; j < vCount; ++j) {
        const double weight = surface.Weight(i, j);
        if (!(weight > 0.0)) return nullptr;
        if (i == 0 && j == 0) firstWeight = weight;
        else if (weight != firstWeight) { rational = true; break; }
      }
    }
  }

  TColStd_Array1OfReal occtUKnots(1, static_cast<int>(uKnots.knots.size()));
  TColStd_Array1OfInteger occtUMults(1, static_cast<int>(uKnots.mults.size()));
  for (size_t i = 0; i < uKnots.knots.size(); ++i) {
    occtUKnots.SetValue(static_cast<int>(i) + 1, uKnots.knots[i]);
    occtUMults.SetValue(static_cast<int>(i) + 1, uKnots.mults[i]);
  }
  TColStd_Array1OfReal occtVKnots(1, static_cast<int>(vKnots.knots.size()));
  TColStd_Array1OfInteger occtVMults(1, static_cast<int>(vKnots.mults.size()));
  for (size_t j = 0; j < vKnots.knots.size(); ++j) {
    occtVKnots.SetValue(static_cast<int>(j) + 1, vKnots.knots[j]);
    occtVMults.SetValue(static_cast<int>(j) + 1, vKnots.mults[j]);
  }

  if (rational) {
    TColStd_Array2OfReal weights(1, uCount, 1, vCount);
    for (int i = 0; i < uCount; ++i)
      for (int j = 0; j < vCount; ++j) weights.SetValue(i + 1, j + 1, surface.Weight(i, j));
    return new Geom_BSplineSurface(poles, weights, occtUKnots, occtVKnots, occtUMults, occtVMults,
                                   uDegree, vDegree, Standard_False, Standard_False);
  }
  return new Geom_BSplineSurface(poles, occtUKnots, occtVKnots, occtUMults, occtVMults,
                                 uDegree, vDegree, Standard_False, Standard_False);
}

// ---------------------------------------------------------------------------
// 转换上下文：单位换算、公差、统计与块定义查找表。一个 3DM 文件对应一个上下文。
// ---------------------------------------------------------------------------
struct ConversionContext {
  double scale = 1.0;      // 模型单位 → 毫米的缩放系数
  double tolerance = 1e-6; // 模型的绝对公差，已换算为毫米；用作缝合容差与顶点容差
  int stats[STAT_COUNT] = {0};
  std::map<std::string, const ON_InstanceDefinition*> definitions;          // 实例定义 uuid → 定义
  std::map<std::string, const ON_ModelGeometryComponent*> definitionGeometry;  // 几何 uuid → 属于某个定义的几何
  BRep_Builder builder;
};

// 取裁剪段（trim）的 2D 曲线，方向沿裁剪段、参数域等于它所在边的参数域。
//
// 为什么用 DuplicateCurve 而不是直接读 m_C2[]：裁剪段只是一个「代理」，真实曲线可能是整条曲线的
// 一部分、甚至方向相反；ON_CurveProxy::DuplicateCurve 会按代理的设置把真实曲线裁到正确区间、
// 按需反向，再把参数域设成代理自己的参数域。openNURBS 规定合法 B-rep 中裁剪段的参数域必须等于
// 其所在边的参数域，所以同一条边（包括接缝边两侧的两个裁剪段）得到的曲线参数范围天然一致，
// 后面处理接缝时不需要再做参数重映射。
Handle(Geom2d_BSplineCurve) TrimCurve(const ON_BrepTrim& trim) {
  ON_Curve* duplicate = trim.DuplicateCurve();
  if (!duplicate) return nullptr;
  std::unique_ptr<ON_Curve> owner(duplicate);
  ON_NurbsCurve nurbs;
  if (!NurbsForm(*duplicate, nurbs)) return nullptr;
  return ToBsplineCurve2d(nurbs);
}

// 在曲面上由 pcurve 建边。带上顶点的版本会让 OCCT 校验「曲线端点是否落在顶点容差内」，
// 校验不过（模型比较粗糙）时退回不带顶点的版本——相邻边之间就不再共享顶点，交给后面的
// ShapeFix_Wire::FixConnected 把小缝隙接上，总比整张面转换失败好。
bool MakeEdgeOnSurface(const Handle(Geom2d_Curve)& pcurve, const Handle(Geom_Surface)& surface,
                       const TopoDS_Vertex& start, const TopoDS_Vertex& end, TopoDS_Edge& edge) {
  const double first = pcurve->FirstParameter();
  const double last = pcurve->LastParameter();
  if (!(last - first > 1e-12)) return false;
  BRepBuilderAPI_MakeEdge maker;
  bool done = false;
  if (!start.IsNull() && !end.IsNull()) {
    maker = BRepBuilderAPI_MakeEdge(pcurve, surface, start, end, first, last);
    done = maker.IsDone();
  }
  if (!done) {
    maker = BRepBuilderAPI_MakeEdge(pcurve, surface, first, last);
    done = maker.IsDone();
  }
  if (!done) return false;
  edge = maker.Edge();
  return true;
}

// ---------------------------------------------------------------------------
// 把一张 ON_BrepFace 重建成 OCCT 面。这是整个转换最核心也最容易出错的一步，逐条说明：
//
// 面的组成：一张 NURBS 曲面 + 若干环（loop）。每个环由若干裁剪段（trim）首尾相连；
// 每个裁剪段对应曲面参数域里的一条 2D 曲线，以及 B-rep 里的一条边。
//
// 方向约定（两边不一样，必须换算）：
//   ON ：外环逆时针（相对曲面法向），内环顺时针。
//   OCCT：环在面里的朝向决定材料在哪一侧——外环必须是 FORWARD，内环必须是 REVERSED，
//         且环的「自然方向」都要求是逆时针。所以内环的每条边要反着放、整个环再整体取反。
//
// 三类特殊裁剪段：
//   singular（退化边）：曲面在这一侧收敛成一点（球极点、圆锥顶点）。OCCT 里要建成「退化边」：
//       只挂一个顶点、没有 3D 曲线、但带着 2D 曲线。没有它，缝合时这类面无法闭合。
//   seam（接缝边）：整圆柱这类封闭曲面上，同一条边在同一个面的同一个环里出现两次。
//       OCCT 的做法是：一条边、两条 pcurve，第二条以 REVERSED 标记挂在边上，环里第二次出现时取反。
//   其它：普通的边界边，直接由 pcurve 建边。
//
// 顶点共享：同一个环里相邻的边必须共享顶点，否则环是断开的。按 ON 的顶点索引在「本面内」
// 建一张查找表；面与面之间不共享（各自的边是独立建的），靠后面的缝合按几何重合合并。
// ---------------------------------------------------------------------------
bool BuildFace(const ON_Brep& brep, const ON_BrepFace& brepFace, ConversionContext& ctx, TopoDS_Face& result) {
  const int surfaceIndex = brepFace.m_si;
  if (surfaceIndex < 0 || surfaceIndex >= brep.m_S.Count()) return false;
  ON_NurbsSurface nurbs;
  if (!NurbsForm(*brep.m_S[surfaceIndex], nurbs)) return false;
  Handle(Geom_Surface) surface = ToBsplineSurface(nurbs);
  if (surface.IsNull()) return false;

  BRep_Builder& builder = ctx.builder;
  TopoDS_Face face;
  builder.MakeFace(face, surface, Precision::Confusion());

  std::map<int, TopoDS_Vertex> vertices;  // ON 顶点索引 → 本面内的 OCCT 顶点
  // 取（或建）顶点。index < 0 表示 ON 没有给这个端点登记顶点（常见于退化边），只能用 fallback 点新建。
  auto vertexFor = [&](int index, const gp_Pnt& fallback) -> TopoDS_Vertex {
    if (index >= 0) {
      auto found = vertices.find(index);
      if (found != vertices.end()) return found->second;
    }
    gp_Pnt location = fallback;
    if (index >= 0 && index < brep.m_V.Count()) {
      const ON_3dPoint& point = brep.m_V[index].point;
      location = gp_Pnt(point.x, point.y, point.z);
    }
    TopoDS_Vertex vertex = BRepBuilderAPI_MakeVertex(location).Vertex();
    // 顶点容差取模型公差：pcurve 端点算出的空间位置与 ON 登记的顶点坐标可能差一点点，
    // 容差太小会让 MakeEdge 的端点校验失败。
    builder.UpdateVertex(vertex, ctx.tolerance);
    if (index >= 0) vertices[index] = vertex;
    return vertex;
  };

  struct SeamRecord {
    TopoDS_Edge edge;
    bool reversed3d;   // 建这条接缝边的那个裁剪段的 m_bRev3d
    double first, last;
  };
  std::map<int, SeamRecord> seams;  // 边索引 → 已建好的接缝边

  const int loopCount = brepFace.m_li.Count();
  for (int li = 0; li < loopCount; ++li) {
    const int loopIndex = brepFace.m_li[li];
    if (loopIndex < 0 || loopIndex >= brep.m_L.Count()) return false;
    const ON_BrepLoop& loop = brep.m_L[loopIndex];
    // crvonsrf / ptonsrf 是「贴在面上的曲线 / 点」，不参与定义边界，跳过。
    if (loop.m_type != ON_BrepLoop::outer && loop.m_type != ON_BrepLoop::inner &&
        loop.m_type != ON_BrepLoop::slit) {
      continue;
    }
    const bool isOuter = (loop.m_type == ON_BrepLoop::outer);

    TopoDS_Wire wire;
    builder.MakeWire(wire);
    for (int ti = 0; ti < loop.m_ti.Count(); ++ti) {
      const int trimIndex = loop.m_ti[ti];
      if (trimIndex < 0 || trimIndex >= brep.m_T.Count()) return false;
      const ON_BrepTrim& trim = brep.m_T[trimIndex];
      if (trim.m_ei < 0 || trim.m_ei >= brep.m_E.Count()) return false;  // 不挂在边上的裁剪段：边界不完整
      Handle(Geom2d_BSplineCurve) pcurve = TrimCurve(trim);
      if (pcurve.IsNull()) return false;

      TopoDS_Edge edge;
      bool sameAsEdge = true;  // 本裁剪段的方向是否与「边的正向」一致（决定它在环里要不要取反）
      auto seam = seams.find(trim.m_ei);
      if (seam != seams.end()) {
        // 接缝边的第二次出现：复用已建的边，把第二条 pcurve 沿边的正向挂上。
        edge = seam->second.edge;
        sameAsEdge = (trim.m_bRev3d == seam->second.reversed3d);
        if (!sameAsEdge) pcurve->Reverse();
        const double eps = 1e-9 * (1.0 + std::fabs(seam->second.last));
        if (std::fabs(pcurve->FirstParameter() - seam->second.first) <= eps &&
            std::fabs(pcurve->LastParameter() - seam->second.last) <= eps) {
          // OCCT 7.9 的 UpdateEdge 不接收 orientation：接缝第二条 pcurve 的方向已在上方按
          // sameAsEdge 翻转对齐，边在环里的朝向由下方 builder.Add(wire, ...) 控制。
          builder.UpdateEdge(edge, pcurve, face, Precision::Confusion());
        } else {
          // 参数范围对不上（极少数非标准 B-rep）：让 OCCT 把接缝另一侧的 pcurve 投影出来。
          ShapeFix_Edge fixEdge;
          fixEdge.FixAddPCurve(edge, face, Standard_True, ctx.tolerance);
        }
      } else if (trim.m_type == ON_BrepTrim::singular) {
        // 退化边：曲面在这一侧收敛成一点。
        const double middle = 0.5 * (pcurve->FirstParameter() + pcurve->LastParameter());
        gp_Pnt2d uv;
        pcurve->D0(middle, uv);
        gp_Pnt apex;
        surface->D0(uv.X(), uv.Y(), apex);
        const int apexIndex = trim.m_vi[0] >= 0 ? trim.m_vi[0] : trim.m_vi[1];
        TopoDS_Vertex apexVertex = vertexFor(apexIndex, apex);
        builder.MakeEdge(edge);
        builder.Add(edge, apexVertex);
        builder.Degenerated(edge, Standard_True);
        builder.UpdateEdge(edge, pcurve, face, Precision::Confusion());
        builder.Range(edge, face, pcurve->FirstParameter(), pcurve->LastParameter());
      } else {
        // 普通边：由 pcurve 与曲面建边，OCCT 会顺带算出它的 3D 曲线。
        gp_Pnt2d uvStart, uvEnd;
        gp_Pnt pStart, pEnd;
        pcurve->D0(pcurve->FirstParameter(), uvStart);
        pcurve->D0(pcurve->LastParameter(), uvEnd);
        surface->D0(uvStart.X(), uvStart.Y(), pStart);
        surface->D0(uvEnd.X(), uvEnd.Y(), pEnd);
        const bool hasStart = trim.m_vi[0] >= 0;
        const bool hasEnd = trim.m_vi[1] >= 0;
        const TopoDS_Vertex startVertex = hasStart ? vertexFor(trim.m_vi[0], pStart) : TopoDS_Vertex();
        const TopoDS_Vertex endVertex = hasEnd ? vertexFor(trim.m_vi[1], pEnd) : TopoDS_Vertex();
        if (!MakeEdgeOnSurface(pcurve, surface, startVertex, endVertex, edge)) return false;
        if (trim.m_type == ON_BrepTrim::seam) {
          seams[trim.m_ei] = SeamRecord{edge, trim.m_bRev3d, pcurve->FirstParameter(), pcurve->LastParameter()};
        }
      }
      // 环里的方向：外环沿裁剪段方向；内环反过来（见函数开头的方向约定）。
      const bool forwardInWire = isOuter ? sameAsEdge : !sameAsEdge;
      builder.Add(wire, forwardInWire ? edge : TopoDS::Edge(edge.Reversed()));
    }

    // 把环里相邻边之间的小缝隙接上、补齐遗漏的退化边。模型粗糙时 pcurve 的端点与 ON 顶点
    // 坐标未必严格重合，没有这一步环可能是断开的。
    ShapeFix_Wire fixWire(wire, face, Precision::Confusion());
    fixWire.FixConnected();
    fixWire.FixDegenerated();
    TopoDS_Wire fixedWire = fixWire.Wire();
    if (fixedWire.IsNull()) fixedWire = wire;
    builder.Add(face, isOuter ? fixedWire : TopoDS::Wire(fixedWire.Reversed()));
  }

  // 兜底修正环的朝向：按面积分类重新判断哪个是外环，防止方向约定换算有误时整张面「内外颠倒」。
  ShapeFix_Face fixFace(face);
  fixFace.FixOrientation();
  result = fixFace.Face();
  if (result.IsNull()) result = face;
  BRepLib::BuildCurves3d(result, Precision::Confusion());
  return true;
}

// 把一组面缝合起来，封闭的壳包成实体（并保证朝外），不封闭的保留为壳体，零散的面原样保留。
// 返回一个复合体；一个面都没有时返回空形状。
TopoDS_Shape SewFaces(const std::vector<TopoDS_Face>& faces, double tolerance) {
  BRep_Builder builder;
  TopoDS_Compound compound;
  builder.MakeCompound(compound);
  if (faces.empty()) return TopoDS_Shape();
  if (faces.size() == 1) {
    builder.Add(compound, faces[0]);
    return compound;
  }

  BRepBuilderAPI_Sewing sewing(tolerance, Standard_True, Standard_True, Standard_False, Standard_False);
  for (const TopoDS_Face& face : faces) sewing.Add(face);
  sewing.Perform();
  TopoDS_Shape sewn = sewing.SewedShape();
  if (sewn.IsNull()) {
    for (const TopoDS_Face& face : faces) builder.Add(compound, face);
    return compound;
  }

  // 容差取模型自己的绝对公差：Rhino 里本该相连的边，最大缝隙就是这个量级。
  auto addShell = [&](const TopoDS_Shell& shell) {
    bool added = false;
    try {
      BRepBuilderAPI_MakeSolid solidMaker(shell);
      if (solidMaker.IsDone()) {
        TopoDS_Solid solid = solidMaker.Solid();
        BRepClass3d_SolidClassifier classifier(solid);
        classifier.PerformInfinitePoint(tolerance);
        if (classifier.State() == TopAbs_IN) {
          // 封闭但朝内：翻过来。STEP 里实体的面朝向决定体积的正负，朝内会被目标软件读成「负体积」。
          BRepLib::OrientClosedSolid(solid);
          classifier.PerformInfinitePoint(tolerance);
        }
        if (classifier.State() == TopAbs_OUT) {
          builder.Add(compound, solid);
          added = true;
        }
      }
    } catch (const Standard_Failure&) {
      added = false;
    }
    if (!added) builder.Add(compound, shell);
  };

  if (sewn.ShapeType() == TopAbs_COMPOUND) {
    for (TopoDS_Iterator it(sewn); it.More(); it.Next()) {
      TopoDS_Shape shape = it.Value();
      if (shape.ShapeType() == TopAbs_SHELL) addShell(TopoDS::Shell(shape));
      else builder.Add(compound, shape);
    }
  } else if (sewn.ShapeType() == TopAbs_SHELL) {
    addShell(TopoDS::Shell(sewn));
  } else {
    builder.Add(compound, sewn);
  }
  return compound;
}

// 数一数形状里有几张 OCCT 面（统计用；网格的每个三角面也算一张面）。
int CountFaces(const TopoDS_Shape& shape) {
  int count = 0;
  for (TopExp_Explorer exp(shape, TopAbs_FACE); exp.More(); exp.Next()) ++count;
  return count;
}

// ON_Brep → OCCT。逐面重建，失败的面跳过并计数，不让一张坏面拖垮整个对象。
TopoDS_Shape ConvertBrep(const ON_Brep& brep, ConversionContext& ctx) {
  std::vector<TopoDS_Face> faces;
  const int faceCount = brep.m_F.Count();
  faces.reserve(static_cast<size_t>(faceCount));
  for (int fi = 0; fi < faceCount; ++fi) {
    TopoDS_Face face;
    bool ok = false;
    try {
      ok = BuildFace(brep, brep.m_F[fi], ctx, face);
    } catch (const Standard_Failure&) {
      ok = false;
    }
    if (!ok) {
      ++ctx.stats[STAT_FAILED_FACES];
      continue;
    }
    ++ctx.stats[STAT_BREP_FACES];
    // ON 用 m_bRev 标记「这张面的朝向与曲面法向相反」；对应 OCCT 里把面取反。
    faces.push_back(brep.m_F[fi].m_bRev ? TopoDS::Face(face.Reversed()) : face);
  }
  TopoDS_Shape result = SewFaces(faces, ctx.tolerance);
  if (!result.IsNull()) ctx.stats[STAT_FACES] += CountFaces(result);
  return result;
}

// ON_Mesh → 平面 B-Rep 壳体。三角面之间共用顶点与边（按顶点索引对缓存），
// 这样封闭网格自然得到一个封闭壳，可以包成实体；每张面的法向沿用网格的顶点顺序。
TopoDS_Shape ConvertMesh(const ON_Mesh& mesh, ConversionContext& ctx) {
  const int vertexCount = mesh.m_V.Count();
  const int faceCount = mesh.m_F.Count();
  if (vertexCount < 3 || faceCount <= 0) return TopoDS_Shape();

  long long triangleTotal = 0;
  for (int fi = 0; fi < faceCount; ++fi) triangleTotal += (mesh.m_F[fi].vi[3] == mesh.m_F[fi].vi[2]) ? 1 : 2;
  if (triangleTotal > kMaxMeshTriangles) return TopoDS_Shape();

  std::vector<gp_Pnt> points(static_cast<size_t>(vertexCount));
  std::vector<TopoDS_Vertex> vertices(static_cast<size_t>(vertexCount));
  for (int i = 0; i < vertexCount; ++i) {
    const ON_3dPoint& point = mesh.m_V[i];
    points[static_cast<size_t>(i)] = gp_Pnt(point.x, point.y, point.z);
    vertices[static_cast<size_t>(i)] = BRepBuilderAPI_MakeVertex(points[static_cast<size_t>(i)]).Vertex();
  }

  BRep_Builder& builder = ctx.builder;
  TopoDS_Shell shell;
  builder.MakeShell(shell);
  std::map<std::pair<int, int>, TopoDS_Edge> edgeCache;
  auto edgeBetween = [&](int a, int b) -> TopoDS_Edge {
    const int low = std::min(a, b);
    const int high = std::max(a, b);
    TopoDS_Edge edge;
    auto found = edgeCache.find({low, high});
    if (found == edgeCache.end()) {
      edge = BRepBuilderAPI_MakeEdge(vertices[static_cast<size_t>(low)], vertices[static_cast<size_t>(high)]).Edge();
      edgeCache[{low, high}] = edge;
    } else {
      edge = found->second;
    }
    return (a < b) ? edge : TopoDS::Edge(edge.Reversed());
  };

  long long triangles = 0;
  for (int fi = 0; fi < faceCount; ++fi) {
    const ON_MeshFace& mf = mesh.m_F[fi];
    const bool quad = (mf.vi[3] != mf.vi[2]);
    const int indices[6] = {mf.vi[0], mf.vi[1], mf.vi[2], mf.vi[0], mf.vi[2], mf.vi[3]};
    const int triangleCount = quad ? 2 : 1;
    for (int t = 0; t < triangleCount; ++t) {
      const int a = indices[t * 3], b = indices[t * 3 + 1], c = indices[t * 3 + 2];
      if (a == b || b == c || a == c) continue;
      if (a < 0 || b < 0 || c < 0 || a >= vertexCount || b >= vertexCount || c >= vertexCount) continue;
      const gp_Vec ab(points[static_cast<size_t>(b)], points[static_cast<size_t>(c)]);
      const gp_Vec ac(points[static_cast<size_t>(a)], points[static_cast<size_t>(c)]);
      const gp_Vec normal = gp_Vec(points[static_cast<size_t>(a)], points[static_cast<size_t>(b)]).Crossed(ac);
      if (normal.Magnitude() <= 1e-12) continue;  // 面积为零的退化三角面
      BRepBuilderAPI_MakeWire wireMaker(edgeBetween(a, b), edgeBetween(b, c), edgeBetween(c, a));
      if (!wireMaker.IsDone()) continue;
      Handle(Geom_Plane) plane = new Geom_Plane(points[static_cast<size_t>(a)], gp_Dir(normal));
      TopoDS_Face face;
      builder.MakeFace(face, plane, Precision::Confusion());
      builder.Add(face, wireMaker.Wire());
      builder.Add(shell, face);
      ++triangles;
    }
  }
  if (triangles == 0) return TopoDS_Shape();
  ctx.stats[STAT_MESH_TRIANGLES] += static_cast<int>(triangles);
  ctx.stats[STAT_FACES] += static_cast<int>(triangles);

  // 封闭网格 → 实体（朝外）；否则保留壳体。单独一个网格的面共享顶点，直接成壳，不需要再缝合。
  try {
    BRepBuilderAPI_MakeSolid solidMaker(shell);
    if (solidMaker.IsDone()) {
      TopoDS_Solid solid = solidMaker.Solid();
      BRepClass3d_SolidClassifier classifier(solid);
      classifier.PerformInfinitePoint(Precision::Confusion());
      if (classifier.State() == TopAbs_IN) {
        BRepLib::OrientClosedSolid(solid);
        classifier.PerformInfinitePoint(Precision::Confusion());
      }
      if (classifier.State() == TopAbs_OUT) return solid;
    }
  } catch (const Standard_Failure&) {
    // 分类失败就按壳体返回
  }
  return shell;
}

// ON_SubD → NURBS。openNURBS 能给出每张四边面的极限曲面（双三次 B 样条），相邻面的边界
// 是同一条三次曲线，所以缝合后能还原成和 Rhino 里「ToNURBS」一致的平滑壳体。
// n 边形（非四边）面没有对应的极限曲面公式，只能跳过并计数。
TopoDS_Shape ConvertSubD(const ON_SubD& subd, ConversionContext& ctx) {
  std::vector<TopoDS_Face> faces;
  ON_SubDFaceIterator iterator = subd.FaceIterator();
  for (const ON_SubDFace* face = iterator.FirstFace(); face; face = iterator.NextFace()) {
    if (face->EdgeCount() != 4) {
      ++ctx.stats[STAT_SUBD_SKIPPED];
      continue;
    }
    ON_NurbsSurface nurbs;
    if (!face->GetQuadSurface(nurbs)) {
      ++ctx.stats[STAT_SUBD_SKIPPED];
      continue;
    }
    Handle(Geom_Surface) surface = ToBsplineSurface(nurbs);
    if (surface.IsNull()) {
      ++ctx.stats[STAT_SUBD_SKIPPED];
      continue;
    }
    faces.push_back(BRepBuilderAPI_MakeFace(surface, Precision::Confusion()).Face());
    ++ctx.stats[STAT_SUBD_FACES];
  }
  TopoDS_Shape result = SewFaces(faces, ctx.tolerance);
  if (!result.IsNull()) ctx.stats[STAT_FACES] += CountFaces(result);
  return result;
}

// ---------------------------------------------------------------------------
// 单个几何对象的转换入口。placement 是「单位换算 × 实例位置」的合成变换，
// 作用在几何的副本上——模型里的原对象属于 openNURBS 的读取结果，不能改。
// depth 是块实例的嵌套深度，防止环形定义导致无限递归。
// ---------------------------------------------------------------------------
void ConvertObject(const ON_Geometry& geometry, const ON_Xform& placement, ConversionContext& ctx,
                   TopoDS_Compound& output, int depth) {
  if (depth > kMaxInstanceDepth) {
    ++ctx.stats[STAT_SKIPPED];
    return;
  }

  // 块实例本身不是几何：找到定义，把里面的对象各复制一份、乘上实例变换后递归转换。
  if (const ON_InstanceRef* reference = ON_InstanceRef::Cast(&geometry)) {
    auto definition = ctx.definitions.find(UuidKey(reference->m_instance_definition_uuid));
    if (definition == ctx.definitions.end()) {
      ++ctx.stats[STAT_SKIPPED];  // 引用了不存在的定义（文件损坏或被精简过）
      return;
    }
    ++ctx.stats[STAT_INSTANCE_REFS];
    // 先乘子变换再乘父变换：与矩阵作用顺序一致。
    ON_Xform combined = placement * reference->m_xform;
    const ON_SimpleArray<ON_UUID>& members = definition->second->InstanceGeometryIdList();
    for (int i = 0; i < members.Count(); ++i) {
      auto member = ctx.definitionGeometry.find(UuidKey(members[i]));
      if (member == ctx.definitionGeometry.end()) continue;
      const ON_Geometry* memberGeometry = ON_Geometry::Cast(member->second->Geometry(nullptr));
      if (memberGeometry) ConvertObject(*memberGeometry, combined, ctx, output, depth + 1);
    }
    return;
  }

  ON_Geometry* copy = ON_Geometry::Cast(geometry.Duplicate());
  if (!copy) {
    ++ctx.stats[STAT_SKIPPED];
    return;
  }
  std::unique_ptr<ON_Geometry> owner(copy);
  if (!copy->Transform(placement)) {
    ++ctx.stats[STAT_SKIPPED];
    return;
  }

  TopoDS_Shape shape;
  // 注意判断顺序：ON_Brep 与 ON_Extrusion 本身也是 ON_Surface，必须先于「未裁剪曲面」判断。
  if (const ON_Brep* brep = ON_Brep::Cast(copy)) {
    ++ctx.stats[STAT_BREPS];
    shape = ConvertBrep(*brep, ctx);
  } else if (const ON_Extrusion* extrusion = ON_Extrusion::Cast(copy)) {
    // 挤出体让 openNURBS 自己生成 B-rep（侧壁按挤出路径精确成面），再走 B-rep 流程。
    ON_Brep* brep = extrusion->BrepForm();
    if (brep) {
      ++ctx.stats[STAT_BREPS];
      ++ctx.stats[STAT_EXTRUSIONS];
      shape = ConvertBrep(*brep, ctx);
      delete brep;
    }
  } else if (const ON_SubD* subd = ON_SubD::Cast(copy)) {
    shape = ConvertSubD(*subd, ctx);
  } else if (const ON_Mesh* mesh = ON_Mesh::Cast(copy)) {
    shape = ConvertMesh(*mesh, ctx);
    if (!shape.IsNull()) ++ctx.stats[STAT_MESHES];
  } else if (const ON_Surface* surface = ON_Surface::Cast(copy)) {
    // 未裁剪的曲面：整张曲面的参数域就是面的边界。
    ON_NurbsSurface nurbs;
    if (NurbsForm(*surface, nurbs)) {
      Handle(Geom_Surface) occtSurface = ToBsplineSurface(nurbs);
      if (!occtSurface.IsNull()) {
        TopoDS_Face face = BRepBuilderAPI_MakeFace(occtSurface, Precision::Confusion()).Face();
        shape = face;
        ++ctx.stats[STAT_SURFACES];
        ++ctx.stats[STAT_FACES];
      }
    }
  } else if (const ON_Curve* curve = ON_Curve::Cast(copy)) {
    // 曲线作为空间边带出。STEP 用几何曲线集表达它们；若整个文件只有曲线，Go 侧会给出明确提示。
    ON_NurbsCurve nurbs;
    if (NurbsForm(*curve, nurbs)) {
      Handle(Geom_BSplineCurve) occtCurve = ToBsplineCurve(nurbs);
      if (!occtCurve.IsNull()) {
        BRepBuilderAPI_MakeEdge maker(occtCurve);
        if (maker.IsDone()) {
          shape = maker.Edge();
          ++ctx.stats[STAT_CURVES];
        }
      }
    }
  }

  if (shape.IsNull()) {
    // 没有可转换的几何（点、注释、灯光、尺寸标注、未知类型……），或者转换失败。
    ++ctx.stats[STAT_SKIPPED];
    return;
  }
  ctx.builder.Add(output, shape);
}

}  // namespace

extern "C" {

// 读取 3DM 并在内存中转换为 OCCT compound（含单位换算、缝合容差、块实例展开）。
// 成功返回 0 并填充 result，stats 写入统计；2 = 读不了文件；3 = 无可转换几何（err 写错误码）；
// 其它非零 = 转换异常（err 里是错误码或异常文本）。
// 抽成共享入口的原因：on_3dm_to_step（写出 STEP）与 on_3dm_preview_stl（直读预览）
// 必须走完全相同的转换逻辑，否则预览与转换结果会出现不易察觉的偏差。
static int Build3dmCompound(const char* inPath, TopoDS_Compound& result, int* stats, char* err, int errLen) {
  ConversionContext ctx;
  try {
    const std::wstring widePath = Utf8ToWide(inPath);
    ONX_Model model;
    ON_TextLog discardedLog(nullptr);  // 不把 openNURBS 的解析日志混进 stdout 的 JSON 协议
    if (widePath.empty() || !model.Read(widePath.c_str(), &discardedLog)) {
      SetError(err, errLen, "E_3DM_READ");
      return 2;
    }

    // 单位：Rhino 文件自己记录了单位制（毫米 / 米 / 英寸……），这里算出换算到毫米的系数，
    // 与本项目「输出统一为 mm」的约定一致。Scale(mm) 是「毫米 → 模型单位」的系数，取倒数即可。
    const auto& units = model.m_settings.m_ModelUnitsAndTolerances;
    const double perMillimeter = units.Scale(ON::LengthUnitSystem::Millimeters);
    if (perMillimeter > 0.0) ctx.scale = 1.0 / perMillimeter;
    // 模型公差：Rhino 建模时的绝对公差，换算成毫米后作为缝合容差；文件没写时用 1e-6 兜底。
    double tolerance = units.AbsoluteTolerance() * ctx.scale;
    if (!(tolerance > 1e-7)) tolerance = 1e-6;
    if (tolerance > 1.0) tolerance = 1.0;  // 公差大于 1 mm 基本是脏数据，不让它把小特征缝到一起
    ctx.tolerance = tolerance;
    const ON_Xform unitScale = ON_Xform::ScaleTransformation(ON_3dPoint::Origin, ctx.scale);

    // 第一遍：收集块定义，以及「属于某个定义」的几何。它们不是顶层对象，只通过实例引用出现。
    ONX_ModelComponentIterator definitionIterator(model, ON_ModelComponent::Type::InstanceDefinition);
    for (const ON_ModelComponent* component = definitionIterator.FirstComponent(); component;
         component = definitionIterator.NextComponent()) {
      if (const ON_InstanceDefinition* definition = ON_InstanceDefinition::Cast(component)) {
        ctx.definitions[UuidKey(definition->Id())] = definition;
      }
    }
    std::vector<const ON_ModelGeometryComponent*> topLevel;
    ONX_ModelComponentIterator geometryIterator(model, ON_ModelComponent::Type::ModelGeometry);
    for (const ON_ModelComponent* component = geometryIterator.FirstComponent(); component;
         component = geometryIterator.NextComponent()) {
      const ON_ModelGeometryComponent* modelGeometry = ON_ModelGeometryComponent::Cast(component);
      if (!modelGeometry || modelGeometry->IsEmpty()) continue;
      if (modelGeometry->IsInstanceDefinitionGeometry()) {
        ctx.definitionGeometry[UuidKey(modelGeometry->Id())] = modelGeometry;
      } else {
        topLevel.push_back(modelGeometry);
      }
    }

    // 第二遍：逐个转换顶层对象。
    ctx.builder.MakeCompound(result);
    for (const ON_ModelGeometryComponent* modelGeometry : topLevel) {
      const ON_Geometry* geometry = ON_Geometry::Cast(modelGeometry->Geometry(nullptr));
      if (geometry) ConvertObject(*geometry, unitScale, ctx, result, 0);
    }

    if (stats) {
      for (int i = 0; i < STAT_COUNT; ++i) stats[i] = ctx.stats[i];
    }

    // 一张面都没有：只有曲线、点、注释，或全部转换失败。不能交付一个没有实体的「空」STEP。
    if (ctx.stats[STAT_FACES] == 0) {
      SetError(err, errLen, ctx.stats[STAT_CURVES] > 0 ? "E_3DM_NO_SURFACE" : "E_3DM_TRANSFER");
      return 3;
    }
    return 0;
  } catch (const Standard_Failure& failure) {
    SetError(err, errLen, failure.GetMessageString());
    return 1;
  } catch (const std::exception& failure) {
    SetError(err, errLen, failure.what());
    return 1;
  } catch (...) {
    SetError(err, errLen, "unknown exception");
    return 1;
  }
}

// 读取 3DM 并写出 STEP AP214。返回 0 成功；2 = 读不了文件；3 = 读到了但没有可转换的几何；
// 其它值 = 转换或写出异常（err 里是错误码或异常文本）。
// 注意：3DM 的预览链路（preview.go buildOcctPreview）刻意不提供「内存直读网格化」通道——
// 预览必须经中间 STEP 走一遍 OCCT 的 ShapeFix 修复（补 pcurves、缝合检查），
// 否则部分面网格化失败导致预览漏面（实测 wheel 样本包围盒 447 vs 714 mm）。
int on_3dm_to_step(const char* inPath, const char* outPath, int* stats, char* err, int errLen) {
  EnsureOpenNurbsInitialized();
  cx_silence_occt();
  try {
    TopoDS_Compound result;
    int rc = Build3dmCompound(inPath, result, stats, err, errLen);
    if (rc != 0) return rc;
    return cx_write_step_ap214(result, outPath, err, errLen);
  } catch (const Standard_Failure& failure) {
    SetError(err, errLen, failure.GetMessageString());
    return 1;
  } catch (const std::exception& failure) {
    SetError(err, errLen, failure.what());
    return 1;
  } catch (...) {
    SetError(err, errLen, "unknown exception");
    return 1;
  }
}

}  // extern "C"
