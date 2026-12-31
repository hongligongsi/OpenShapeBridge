# Go 后端说明（默认入口）

从 v1.0 起，OpenShapeBridge 的默认后端是 **`go-backend/` 下的纯 Go 单二进制**：
HTTP 服务、串行队列、SSE、STL/STEP 转换内核、压缩包导入、历史与清理全部在同一个
`OpenShapeBridge.exe` 中；IGES/STEP 读写通过 CGO 直接调用 OpenCascade（OCCT 7.9）动态库。
前端构建产物（`internal/server/webdist`）在编译期内嵌，运行期不再需要 Node.js。

旧 Node.js 后端（`server/`）完整保留，用于对照与回退（`npm run start:node`）。

> 体积说明：Node 回退版 IGES 依赖的 `server/engine/vendor/opencascade.wasm.wasm`（约 63 MB）
> 已在 `.gitignore` 中排除，不随 Git 仓库分发（本地工作区与发布包中仍保留）。
> 克隆仓库后若需运行 `npm run start:node` 的 IGES 转换，需从 `opencascade.js@1.1.1`
> 取回同一份 WASM 放回该路径；默认 Go 版不依赖它。

---

## 1. 目录与职责

```text
go-backend/
├── cmd/openshapebridge/
│   ├── main.go        入口：默认启动 HTTP 服务；--worker 进入单任务子进程模式；启动横幅按内核状态如实输出
│   └── console*.go    控制台输出适配：Windows 走 WriteConsoleW（不依赖代码页，中文不重复/乱码），其余平台直写
├── internal/config/             上限常量、环境变量与数据目录（与 server/config.mjs 对齐）
├── internal/engine/
│   ├── stl.go                   ASCII / 二进制 STL 解析与单位换算
│   ├── ply.go                   内置 PLY 解析（ASCII / binary_little_endian / binary_big_endian）
│   ├── mesh_step.go             网格类格式（STL / OBJ / PLY / GLB / GLTF）→ STEP 公共写出与校验
│   ├── split.go                 装配体拆分：STEP 结构树（XCAF）→ 零件 .stp；3MF/OBJ/STL 连通壳体 → 零件 .stl；每件包围盒/质心/体积/面积
│   ├── split_assembly.go        整体联动网格：`OSBPART1` 写出（按零件分组的三角面）与超限降级
│   ├── printrisk.go             打印风险分析：BVH 射线壁厚检测、低/中/高风险分级、薄壁区域聚类、薄壁检测结果（可配置三档区间 + OSBTHK01 壁厚快照）、OSBRISK1 风险网格
│   ├── cnc.go                   CNC 制造分析：19 项检查（尺寸/R角/深腔槽孔/圆角/窄槽/薄壁/尖角边/倒扣/螺纹/Logo/STL网格/相同特征/内部结构）与 OSBRISK1 着色
│   ├── cnc_rules.go             CNC 特征组合：面级 B-Rep → 孔/圆角/槽/薄壁/螺纹/Logo/倒扣
│   ├── three_mf.go              内置 3MF 几何解析（ZIP + XML、组件/实例变换、单位换算）
│   ├── stepwriter.go            焊点量化、边拓扑、封闭判定、流式 STEP AP214 写出
│   ├── stepverify.go            STEP 结构回读校验与 SHA-256
│   ├── units.go                 毫米 / 厘米 / 米 / 英寸换算
│   ├── formats.go               格式矩阵（与前端约定一致）
│   ├── bridge.go                原生 CAD 外部桥接命令（CX_BRIDGE_CMD / CrossManager）
│   ├── kernels.go               内核实况探测（ResolveKernels）：OCCT / openNURBS / IfcOpenShell / LibreDWG / 桥接引擎，供启动横幅与 /api/capabilities 共用
│   ├── worker.go                子进程任务协议（stdin JSON 作业 → stdout JSON 进度/结果）
│   ├── occt.go + occt_bridge.cpp  CGO 封装：IGES/STEP 转换、OBJ/GLB/GLTF 网格读取、STEP 回读校验、CNC B-Rep 特征提取
│   └── *_test.go                引擎单测（含真实 OCCT 校验）
├── internal/server/
│   ├── app.go                   路由、CSP、Host 白名单、流式上传、下载、定位、SSE
│   ├── manager.go               串行队列、子进程调度与超时强杀、取消、历史持久化、过期清理
│   ├── archive.go               ZIP / RAR / 7Z 导入（ZIP 用标准库，RAR/7Z 调 7za）
│   ├── security.go              隐私姿态与 ISO/IEC 控制域映射
│   ├── webassets.go             内嵌前端资源（webdist）
│   └── api_test.go              HTTP 接口回归（全链路走真实子进程转换）
└── dist/                        产物目录：OpenShapeBridge.exe + OpenCascade 运行库 DLL（同目录即可运行）
```

## 2. 关键设计

- **一进程一任务**：主服务把作业写成一行 JSON 通过 stdin 交给 `OpenShapeBridge.exe --worker`，
  子进程按行输出进度与结果；超时或取消直接 `Kill` 子进程，崩溃不会波及队列。
- **OCCT 日志静默**：worker 的 stdout 是协议通道，进入 CGO 前先清空 OCCT 默认消息打印器
  （`Message::DefaultMessenger()->ChangePrinters().Clear()`），避免内核统计文字污染协议。
- **原生桥接**：未配置 `CX_BRIDGE_CMD` / `CX_CROSSMANAGER_CMD` 时，原生 CAD 格式立即返回
  `E_BRIDGE_REQUIRED` 与接入指引，不启动子进程、不伪造输出。
- **薄壁统计快照**：打印风险分析完成后，除 `riskmesh.bin` 外额外写出 `thinwall.bin`（`OSBTHK01`），
  保存每面壁厚、面积与邻接对；用户在「薄壁区间设置」保存新的三档边界/颜色或面积阈值时，
  `POST /api/print-risk/{id}/thin-wall` 直接基于快照重算「薄壁检测结果」并写回 `meta.json` 与 HTML 报告，
  无需重跑 BVH 射线检测。
- **前端内嵌**：`internal/server/webdist` 由 `scripts/build-go.ps1` 在编译前从根目录 `dist/`
  镜像而来；开发态若磁盘上存在 `dist/index.html` 则优先读取磁盘版本。

## 3. 构建

```powershell
npm run build      # 先构建前端（生成根目录 dist/）
npm run build:go   # 镜像 webdist 并编译 go-backend\dist\OpenShapeBridge.exe
```

`scripts/build-go.ps1` 需要的工具链（可用环境变量覆盖路径）：

| 依赖 | 环境变量 | 说明 |
| --- | --- | --- |
| Go 1.22+ | `GO_EXE` | 默认取 PATH 中的 `go` |
| OpenCascade 7.9 开发包 | `OCCT_ROOT` | 需含 `include/opencascade` 与 `lib/libTK*.dll.a`（MSYS2 UCRT 包 `mingw-w64-ucrt-x86_64-opencascade`） |
| MinGW-w64 (UCRT) | `MINGW_BIN` | 提供 `g++` 与链接器 |
| openNURBS 源码 | `OPENNURBS_SOURCE` | `opennurbs.h` 所在目录，默认 `~/.workbuddy/binaries/opennurbs/src`（仓库外，由构建脚本按需克隆） |
| openNURBS 静态库 | `OPENNURBS_LIB` | 默认 `~/.workbuddy/binaries/opennurbs/build-mingw-ucrt/libopennurbs.a` |

脚本只把数据交换相关的 `libTK*.dll.a` 编进链接组，并排除 Draw/可视化/测试模块；
openNURBS 静态库与这些导入库一起放进 `-Wl,--start-group / --end-group`，避免静态库之间的循环依赖。

### 内置 3DM 解码（openNURBS）

首次构建时若 `OPENNURBS_LIB` 不存在，`scripts/build-go.ps1` 会自动调用 `scripts/build-opennurbs.ps1`：

- 源码与静态库都放在仓库外的工具链目录（与 OCCT、MinGW 同级），**不把第三方源码塞进仓库**；
  仓库内只保留 `go-backend/third_party/opennurbs/opennurbs_mingw_compat.h` 兼容头。
- MinGW 下走「静态库」分支：定义 `ON_COMPILING_OPENNURBS` / `ON_RUNTIME_WIN` / `ON_COMPILER_MSC` 等宏，
  排除平台专属图形后端，编入自带的 zlib（`Z_PREFIX` 把符号加 `z_` 前缀，避免与 OCCT 冲突）。
- 兼容头补齐 MinGW 缺失的 MSVC 胶水函数；构建脚本另对 `opennurbs_internal_defines.h` 做
  **1 行** MSVC 私有预处理语法（`L#c`）替换，除此之外不改动第三方源码。
- 编译必须带 `-fno-strict-aliasing`：openNURBS 大量使用 `(ON_3dVector*)&x` 式类型双关，
  GCC 16 在 `-O2` 下会据此把平面方程的写入优化掉，导致 `ON_RevSurface` / `ON_PlaneSurface`
  的 `GetNurbForm` 全部失败。该开关同时写在 `build-opennurbs.ps1`、`build-go.ps1` 与 `test-go.ps1`，
  三处必须保持一致。
- 构建成功后把 openNURBS 的 `LICENSE` 复制到 `licenses/opennurbs-LICENSE.txt`。

`go-backend/internal/engine/opennurbs_bridge.cpp` 负责读取 `ONX_Model` 并把 B-rep、挤出体、
曲面、网格、块实例与 SubD 极限曲面逐类转成 OpenCascade 拓扑，再复用同一套 STEP AP214 写出器；
Go 侧入口是 `occt.go` 的 `OpenNURBSThreeDMToStep`。

### Linux / Docker 构建

`scripts/build-linux.sh` 是 Windows 侧两个脚本的 Linux 等价物（`docker/Dockerfile` 的 builder 阶段即调用它）：

- openNURBS 走上游 CMake（`-DOPENNURBS_BUILD_STATIC=ON`）：Linux 平台 `opennurbs_system.h` 自动启用
  vendored FreeType 字体引擎，必须连同 `freetype263` / `zlib`（`Z_PREFIX`）/ `android_uuid` 一起构建，
  手挑源文件会漏掉它们；`-fno-strict-aliasing` 同样必带（原因见上一节）。
- OCCT 用 `OCCT_ROOT` 指定安装前缀（Docker 内为源码构建的 7.9.3 → `/opt/occt`），链接时排除与
  `build-go.ps1` 相同的可视化/测试模块，运行期依赖系统 `libTK*.so`。
- 容器部署、访问令牌与 HTTPS 反代见 `docs/docker-deployment.md`。

### 运行期 DLL

`go-backend/dist/` 下除 `OpenShapeBridge.exe` 外的 `*.dll` 是 OpenCascade 及其依赖的动态库。
它们由 `scripts/assemble-runtime.py` 自动装配：从可执行文件导入表出发逐层补齐缺失 DLL，
按 MSYS2 `ucrt64.files` 数据库反查所属包并只解压目标 DLL，
因此只包含运行真正用到的库（约 139 个 DLL、约 200 MB），而不是整包安装体积。
脚本依赖 MSYS2 的 `ucrt64.db` / `ucrt64.files` 与 `zstd`，路径可用 `OBJDUMP`、`ZSTD`、
`OCCT_BIN`、`MINGW_BIN` 环境变量覆盖。

## 4. 验证

```powershell
npm run test:go    # scripts/test-go.ps1：go test ./...（引擎单测 + 接口回归）
npm run e2e        # 浏览器端到端（默认拉起 Go 版；E2E_SERVER=node 切回 Node 版）
```

- 引擎单测：STL 解析与单位、封闭/开放网格的 STEP 写出、SHA-256、网格修复准确率回归、
  OCCT 回读 Go 写出的实体、OCCT 读取 IGES 并写出 STEP、以及
  `threedm_test.go` 用 `tests/fixtures/opennurbs/` 下 4 个官方 Rhino 样例
  （B-rep / 挤出 / 网格 / SubD）验证内置 3DM 解码与错误码。
- 接口回归：基础接口与安全头、内嵌首页、Host 白名单、空文件/不支持格式/超 200 MB 拒绝、
  STL 全流程、IGES 全流程、原生格式桥接提示、自定义桥接命令、隐私姿态、删除上传、
  英寸换算、取消排队任务、ZIP 导入与加密/嵌套拒绝、定位与彻底清除。

## 5. 与 Node 版的差异

- IGES 引擎标识由 `OpenCascade 7.4 (WASM)` 改为 `OpenCascade (CGO 原生内核)`，版本为 7.9。
- 前端静态资源来源：默认内嵌；Node 版为磁盘 `dist/`。
- 其余 API 字段、错误码、限额与界面行为保持一致。
