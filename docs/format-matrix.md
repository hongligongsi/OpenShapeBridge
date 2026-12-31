# 格式兼容矩阵（需求 §19.1）

支持状态按「输入格式 → 输出格式」逐项定义，不由扩展名列表自动推定。验证环境：Windows x64、Go 1.27 + CGO（纯 Go 单可执行文件）、OpenCascade 7.9.3（本机动态库直连）、STEP AP214（`AUTOMOTIVE_DESIGN`）。目标 CAD 软件的交叉兼容验收待第三方确认（见 `docs/test-baseline.md`）。

**状态图例**：**支持** = 内置引擎直接完成；**需桥接** = 需用户自备合法授权的本机桥接引擎，未接入时明确报 `E_BRIDGE_REQUIRED`，不生成任何文件；**规划中** = 未实现，界面不展示为可用。

## 1. 输入格式（→ STEP AP214）

| 输入格式 | 支持状态 | 适用范围 / 限制 | 验证环境与版本 |
| --- | --- | --- | --- |
| STL（ASCII / 二进制） | **支持（核心方向）** | 三角面网格型 B-Rep 表达；相邻共面三角面合并为多边形 `ADVANCED_FACE`；封闭流形输出 `MANIFOLD_SOLID_BREP`，开放网格输出 `OPEN_SHELL` 并附质量提示；单文件 ≤200 MB、≤4,000,000 面；默认毫米，可选源单位 mm/cm/m/in 换算为 mm 输出；不恢复参数化曲面/特征 | 本机引擎 + OpenCascade 回读；`TestSTLFlow`（齿轮 576 面 → 146 面封闭实体）、`scripts/acceptance.mjs` 代表性样本 |
| IGES / IGS | **支持** | OpenCascade 读取并原样转写曲面/壳体，不强行缝合为实体；沿用源文件单位；仅含曲线/点/二维图形时拒绝（`E_IGES_EMPTY_GEOMETRY`） | OpenCascade 7.9.3 (CGO)；`tests/fixtures/mounting_block.igs` 6 面回读通过（`TestIGESFlow`） |
| STEP / STP | **支持（规范化）** | OpenCascade 读取后按 AP214 重新写出，几何不变；用于统一版本/结构并校验源文件可读性 | OpenCascade 7.9.3 (CGO)；`tests/fixtures/reference_block.stp` 4 面封闭实体回读通过（`TestStepNormalizeFlow`） |
| SLDPRT | **需桥接** | 需用户自备合法授权的 CrossManager Advanced CLI 或自定义本机命令；未接入时明确报 `E_BRIDGE_REQUIRED`，不伪造结果 | 依赖用户本机桥接引擎，未内置；以 `tests/fixtures/mock-bridge.mjs` 验证调度链路（`TestCustomBridgeCommand`） |
| SLDASM | **需桥接** | 同上；装配层级与组件命名是否保留由桥接引擎决定 | 同上 |
| PRT | **需桥接** | 同上；可通过 `CX_BRIDGE_PRT_FORMAT` 区分 `CREO` 与 `UNIGRAPHICS` | 同上 |
| X_T | **需桥接** | 同上（Parasolid） | 同上 |
| JT | **需桥接** | 同上 | 同上 |
| SAT | **需桥接** | 同上（ACIS） | 同上 |
| 3DM | **支持（内置）** | 内置 openNURBS 读取 Rhino NURBS / B-rep / 挤出 / 网格 / SubD 并转 STEP AP214；无需桥接引擎 | `go-backend/internal/engine/opennurbs_bridge.cpp`；`scripts/build-opennurbs.ps1` 编译静态库 |
| ZIP / RAR / 7Z 压缩包 | **支持（容器导入）** | 包内受支持的模型逐个入列；单包 ≤200 MB、包内 ≤50 文件、单文件 ≤200 MB、解压后总量 ≤600 MB；拒绝加密包、嵌套压缩包、路径穿越与不支持格式；条目级拒绝不影响其他条目 | `TestArchiveImport`（ZIP、加密标志、嵌套）+ `scripts/e2e.mjs`（浏览器 ZIP 导入） |
| OBJ / PLY / GLB / GLTF | **支持（内置网格）** | OBJ / GLB / GLTF 由 OCCT 7.9 的 DE 网格读取器（`TKDEOBJ` / `TKDEGLTF`）解析，PLY 由内置 Go 解析器解析（支持 ASCII / binary_little_endian / binary_big_endian）；读出三角面后与 STL 共用同一套焊点、共面合并、封闭性修复与 STEP AP214 写出链路；单位口径：OBJ / PLY 默认按毫米处理，GLB / GLTF 按规范「米」换算为毫米；单文件 ≤200 MB、≤4,000,000 面；PLY 点云（无面片）明确报 `E_PLY_NO_FACE`，glTF 外链 `.bin` 不随单文件上传（提示改用 GLB） | OCCT 7.9.3 + Go；`tests/fixtures/cube.obj` / `cube.ply` / `cube.glb`（10×20×30 mm 盒体，验证 6 面封闭实体与单位换算），`TestMeshFormatsConvertToStep`、`TestPlyBinaryLittleEndian` |
| 3MF | **仅查看（支持）** | 浏览器本地解包 ZIP 并渲染三维网格与材质；转 STEP 仍需桥接引擎 | Three.js 加载器；`src/components/ViewerStage.tsx` |
| DXF | **仅查看（支持）** | DXF 由浏览器 Canvas 2D 渲染；转 STEP 需桥接引擎 | `src/lib/dxf.ts` |
| IFC | **支持（内置，精确 + 回退双链路）** | 链接 IfcOpenShell 0.7.1（`scripts/build-ifcopenshell.ps1`，LGPL-3.0 静态库）时：本机构建只编 IFC2x3 / IFC4 两个几何实现（`-DSCHEMA_VERSIONS=2x3;4`），参数化构件（`IfcExtrudedAreaSolid` 等）逐实体在 OCCT 内核求解为精确 B-Rep，转 STEP AP214 与预览；求解按多线程 Iterator（上限 4 线程）并行；其他 schema（IFC4X1/4X2/4X3…）返回 `E_IFC_SCHEMA` 回退内置轻量 IFC-SPF 解析器。未链接（Docker / 无 IFCO_ROOT）或回退时，轻量解析器仅提取三角化 / 面片几何（`IfcTriangulatedFaceSet` 等），无面片的参数化 IFC 明确报 `E_IFC_NO_GEOMETRY`，不伪造几何 | `go-backend/internal/engine/ifcopenshell_bridge.cpp`、`ifc.go`；`tests/fixtures/wall.ifc`（0.2m × 3m 墙，验证米→mm 换算） |
| DWG | **查看需外部工具（自动探测）** | 二进制专有格式，不内置解码器：安装 GNU LibreDWG（`scripts/build-libredwg.ps1`，GPL-3.0 外部进程调用）后 PATH 中的 `dwg2dxf` 会被自动识别，零配置预览；也可用 `CX_DWG_CONVERTER_CMD` 显式指定 ODA File Converter 等转换器。LibreDWG 支持 R1.4–R2018 的读取，R2021+ 不支持 | `go-backend/internal/engine/preview.go`（自动探测）、`scripts/build-libredwg.ps1` |

## 2. 输入 × 输出矩阵

所有输出都先经过「输入 → 中间 STEP」这一段，再由 STEP 转成目标格式（见 `engine/worker.go` 的 `RunJob`）。所以第一列（→ STP）是其他所有列的前提。

| 输入 \ 输出 | STP | IGES | STL | WRL | DXF | X_T | SAT | 3DM | C4D |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **STL / OBJ / PLY / GLB / GLTF** | 支持 | 支持 | 支持 | 支持 | 支持 | 需桥接 | 需桥接 | 需桥接 | 需桥接 |
| **IGES / IGS** | 支持 | 支持 | 支持 | 支持 | 支持 | 需桥接 | 需桥接 | 需桥接 | 需桥接 |
| **STEP / STP** | 支持 | 支持 | 支持 | 支持 | 支持 | 需桥接 | 需桥接 | 需桥接 | 需桥接 |
| **3DM** | 支持 | 支持 | 支持 | 支持 | 支持 | 需桥接 | 需桥接 | 需桥接 | 需桥接 |
| **IFC**（含 IfcOpenShell 精确内核） | 支持 | 支持 | 支持 | 支持 | 支持 | 需桥接 | 需桥接 | 需桥接 | 需桥接 |
| **原生 CAD**（SLDPRT / SLDASM / PRT / X_T / JT / SAT） | 需桥接 | 需桥接 | 需桥接 | 需桥接 | 需桥接 | 需桥接 | 需桥接 | 需桥接 | 需桥接 |
| **压缩包内文件** | 同对应格式 | 同对应格式 | 同对应格式 | 同对应格式 | 同对应格式 | 同对应格式 | 同对应格式 | 同对应格式 | 同对应格式 |

说明：

- **原生 CAD → 非 STP 输出**需要桥接两次（原生 → STEP，再 STEP → 目标格式），两段都由同一个桥接引擎完成。
- **网格类输出**（STL / WRL / DXF）由 OpenCascade 对模型三角化后写出，按三角面表达，不保留原始 CAD 参数化曲面与特征历史；输出面数记录在 `result.triangles`。
- **IGES 输出**是精确曲面格式，不三角化。
- **桥接输出**的几何与属性保真度取决于所用的桥接引擎，界面会附带提示「请在目标 CAD 软件中复核」。

### 查看器解码链路（`/viewer`）

查看器只负责打开与观察，不改变「转换」的支持状态；所有格式共用单文件 ≤200 MB、包内 ≤50 个文件的上限。

| 解码链路 | 格式 | 是否需额外配置 | 说明 |
| --- | --- | --- | --- |
| 浏览器 Three.js | STL / OBJ / 3MF / PLY / GLB / GLTF | 否 | 原始字节在浏览器内解析渲染，不落盘到第三方 |
| 浏览器 Canvas 2D | DXF | 否 | 支持 LINE / LWPOLYLINE / POLYLINE / CIRCLE / ARC / ELLIPSE / TEXT / POINT 与图层颜色 |
| 本机 OCCT 三角化 | STEP / STP / IGES / IGS / 3DM | 否（Go 后端） | 独立 `--preview` 子进程，输出二进制 STL 供渲染；3DM 由内置 openNURBS 读取 |
| 本机 IfcOpenShell / 轻量 IFC 解析 | IFC | 否（Go 后端） | 优先 IfcOpenShell 精确求解参数化几何后三角化；未编译 IfcOpenShell 时回退轻量解析器提取 `IfcTriangulatedFaceSet` / 面片几何，非完整 IFC BIM 语义渲染 |
| 授权桥接 → STEP | X_T / SAT / JT / PRT / SLDPRT / SLDASM | 是 | 无开源解码器；未配置桥接引擎时明确报错，不伪造预览 |
| 外部 DWG 转换 → DXF | DWG | 是 | 通过 `CX_DWG_CONVERTER_CMD` 调用用户自备的 ODA / LibreDWG 等转换器 |

查看器画布（3D 与 2D 共用一套外壳 `TooledViewerStage`）：

- **单行胶囊浮动工具栏**（14 项）：回到原点、测量 M、平移、缩放 ｜ 背景色、隐藏标注、图层、区域识别 ｜ 基本信息、包围盒、全屏 ｜ 设置、分享、« 收起（竖线为分组分隔；与装配体拆分、打印风险画布共用同一套 `ViewerToolbar`：全部工具排成单行胶囊，容器不够宽时横向滚动并显示左右渐隐与滚动按钮，纵向滚轮自动转为横向滚动；收起后只保留常用工具与「更多 »」）。
- **工具**：默认「平移」（左键拖动平移、右键拖动旋转、滚轮缩放）；「测量」依次点击两点显示两点距离（标签写作 `d = 12.34 mm`，小数位 2–5 位、单位与圆心距写法跟随设置，未命中时提示「请点击模型表面上的点」，再次点击「测量」清空并回到平移）；「缩放」框选区域放大；「区域识别」框选统计（3D 统计顶点命中数与范围，2D 按图元类型与图层统计）；「图层」仅对 2D 生效（文档图层列表 + 各层图元数，支持单层显隐与全部显示 / 隐藏），3D 提示没有图层列表；「隐藏标注」只隐藏测量标签，不影响测量数据。
- **弹窗与设置**：「基本信息」显示文件名 / 格式 / 大小 / 模式 / 版本；「包围盒」切换 OBB / AABB（2D 为图纸范围虚线框）；「全屏」切换画布全屏；「分享」复制当前页面链接到剪贴板；「设置」面板与装配体拆分、打印风险共用（背景色、模型颜色、语言、单位、测量小数位 2–5 位、原点模式、缩放中心、菜单模式、圆心距显示默认值 d / dmin / dmax、包围盒默认、预设材料、恢复默认、帮助与版本号），2D 模式下隐藏「模型颜色」，设置持久化到 `localStorage` 的 `osb.viewer.settings.v1`。快捷键：`M` 切换测量，`Esc` 关闭弹层或退出当前工具回到平移。

> Node 回退后端（`npm run start:node`）不提供本机几何预览，调用 `/api/preview` 会返回 `501 E_PREVIEW_BACKEND_REQUIRED`；浏览器直读格式仍可正常使用。请优先使用默认 Go 后端。

## 3. 输出规格

- **扩展名**：`.stp`（STP 与 STEP 指同一类目标交换格式）；其他输出各用自己的扩展名（`.igs` / `.stl` / `.wrl` / `.dxf` / `.x_t` / `.sat` / `.3dm` / `.c4d`）
- **STEP 标准**：AP214，`FILE_SCHEMA(('AUTOMOTIVE_DESIGN { 1 0 10303 214 1 1 1 1 }'))`
- **网格 → STEP 的几何表达**（STL / OBJ / PLY / GLB / GLTF 共用）：三角面网格型 B-Rep。每个经共面合并的平面片输出一个多边形 `ADVANCED_FACE`（`PLANE`），边界边为携带 3D 直线几何的 `EDGE_CURVE`（不写可选的 `PCURVE`，参数曲线可由 3D 边线重算），顶点与边实体在相邻面之间复用。**非参数化 NURBS 曲面重建。** IGES / STEP 路径按源几何原样重写。
- **网格几何准确率措施**（STL / OBJ / PLY / GLB / GLTF 共用）：焊点采用包围盒对角线 × 5e-7 的容差感知 27 邻格搜索（每轴差 ≤ 容差），消除量化格边界把同一点拆成两点的缺陷，重复点取质心；高度 ≤ 容差的细长零厚度面剔除；封闭候选上少量反向三角面通过 BFS 传播修复，整体朝内的实体翻转为朝外（保证有向体积为正）；STEP 坐标保留 9 位小数，平面参考方向经 Gram-Schmidt 正交化；中等规模输出（≤ 10,000 面）另由 OpenCascade 内核回读复核，发现面数或实体类型偏差时如实给出警告。`accuracy_test.go` 与 `tests/engine.test.mjs` 覆盖噪声焊点、翻反面、朝内法向、细长面与高精度坐标。
- **共面合并**：法向夹角 ≤ 约 0.057°（`CX_COPLANAR_COS`，默认 0.9999995）且顶点离公共平面 ≤ 包围盒对角线 × 1e-6（`CX_COPLANAR_DIST_RATIO`）的相邻三角形合并；片边界上的边与顶点原样保留，`CLOSED_SHELL` 拓扑闭合性不受影响。`CX_COPLANAR_MERGE=0` 关闭。实测 342,250 面 STL：246.9 MB / 12.8 s → 68.3 MB / 4.4 s。
- **单位**：STL / OBJ / PLY 路径输出统一 `SI_UNIT(.MILLI.,.METRE.)`（毫米），源坐标按所选单位换算（后两者默认按毫米处理）；GLB / GLTF 按 glTF 2.0 规范线性距离为「米」，固定 ×1000 换算为毫米输出；IGES、STEP 与桥接路径沿用源文件单位。网格类输出（STL / WRL / DXF）单位 mm。
- **命名**：落盘文件名为 `<任务ID>.<扩展名>`，下载名由源文件名清洗而成并替换扩展名；**不会静默覆盖已有文件**。
- **下载 MIME**：`.stp/.step` → `model/step`；`.igs/.iges` → `model/iges`；`.stl` → `model/stl`；`.wrl` → `model/vrml`；`.dxf` → `image/vnd.dxf`；其余 `application/octet-stream`。

## 4. 扩展规则

新增转换方向必须：完成文件识别、实现与验证、补充错误提示与兼容性测试、更新本矩阵与回归验证既有方向；未上线能力不得在界面中呈现为可用。具体的改动清单见 `project-structure.md` §10.3「扩展点」。

## 5. 装配体拆分（`/split`，`/api/split`）

| 输入格式 | 拆分策略 | 输出零件 | 说明 |
| --- | --- | --- | --- |
| STEP / STP | 按产品结构树（XCAF） | `.stp`（STEP AP214） | 逐叶子零件导出，实例位置 / 嵌套装配体位置已应用到世界坐标；每件经 `VerifyStepFile` 回读校验后才列出 |
| 3MF、OBJ、STL | 按可拆解连通壳体 | `.stl`（二进制） | 焊点（容差感知 27 邻格）后按共享边并查集划分连通分量；3MF 解析 `<components>` 与 `<build><item>` 的 4×3 变换，单位换算为毫米；OBJ 由 OCCT `RWObj_CafReader` 读取 |

- **装配体拆分说明**：自动将装配体拆分为独立零件文件，生成文件列表逐件预览 / 下载；拆分过程中画布显示整个装配体预览；完成后画布切换为装配体联动画布（`OSBPART1` 整体网格），零件列表、结构树与画布双向联动（选中高亮并定位、显示/隐藏、隔离、爆炸、测量、剖切、包围盒 OBB/AABB、自由上色、实时位置、截图、全屏等 19 项工具与完整设置面板）。
- **限额**：单文件 ≤ 150 MB（`config.SplitMaxFileMB`），单次拆分零件数上限 2000（`E_SPLIT_TOO_MANY_PARTS`），单任务超时 15 分钟（`E_SPLIT_TIMEOUT`）；单并发队列，与格式转换队列相互独立。
- **零件元数据**：`SplitPartInfo` 增加 `bbox`（min/max）、`centroid`、`volume`、`area`；STEP 零件优先取 B-Rep 精确属性（`occt_split_step_part_props`：包围盒 / 质心 / 体积 / 表面积），失败时回退三角面统计；网格零件按三角面统计（散度定理体积 / 面积）。旧任务记录缺少这些字段时前端按缺失处理（`omitempty` 兼容）。
- **整体联动网格**：`assembly.bin`（魔数 `OSBPART1`，8B + uint32 零件数 + 每件 `index uint32 + triCount uint32 + float32 坐标 × triCount × 9`），单个零件网格超过上限时跳过写出并使 `hasAssembly=false`，前端回退为「逐件预览」模式；接口 `GET /api/split/:id/assembly`（`hasAssembly` 为真时提供，二进制 `application/octet-stream`）。
- **预览**：拆分过程中画布通过 `/api/preview?fileId=`（STEP）或 `/api/files/:id/raw`（网格）显示整体装配体；完成后 `/api/split/:id/assembly` 提供多零件整体网格（缺失时回退 `/api/preview?fileId=` 的整体预览或逐件预览）；`/api/split/:id/parts/:partId/preview` 统一返回二进制 STL（`.stl` 零件直接返回，`.stp` 零件由 `--preview` 子进程按需三角化）。
- **前端画布**：`AssemblyViewer` 解析 `OSBPART1` 建立每零件 `BufferGeometry`，支持 19 项工具栏（回到原点、旋转、平移、测量 M（点两点测距，标签前缀按圆心距显示默认值 `d` / `dmin` / `dmax`，小数位 2–5 位可调）、模型属性、剖切（X/Y/Z 滑杆）、包围盒（OBB/AABB）、爆炸（滑杆）、结构树、拖动（按住零件在屏幕平面移动；开启后工具栏下方出现二级工具条：撤销 / 单个拖动 / 单个复位 / 全部复位，复位只恢复画布摆放、不改下载文件）、局部放大（框选）、自由上色、实时位置、坐标轴、基本信息（含体积/表面积/材料估算质量）、模型效果（金属/塑料/哑光等）、显示/隐藏、截图下载 PNG、全屏）与设置面板（背景色、模型颜色、语言中/英、单位 mm/m/inch、测量小数位 2/3/4/5、原点模式、缩放中心、功能菜单标准/精简、圆心距显示（d 圆心距 / dmin 最短距离 / dmax 最大距离）、包围盒默认、预设材料、恢复默认），设置写入 `localStorage`；「模型属性」弹窗分基础属性（体积 / 表面积 / 包围盒 / 包围盒体积 / 预设材料 / 重量，数值可复制）与场景属性（实体数 / 顶点数 / 线条数 / 三角面数），预设材料内置 7 种（铝合金 / 碳钢 / 不锈钢 / 铜材 / 黄铜 / 工程塑料 ABS / 尼龙 PA12），与设置面板共用 `materialKey`、切换即重算重量。
- **错误码**：`E_SPLIT_UNSUPPORTED`（415，格式不在拆分范围）、`E_SPLIT_TOO_LARGE`（413，超过 150 MB）、`E_SPLIT_TOO_MANY_PARTS`（400）、`E_SPLIT_EMPTY`（400，无有效几何）、`E_SPLIT_TIMEOUT`（504）、`E_SPLIT_NOT_FOUND`（404）、`E_SPLIT_EXPIRED`（410，产物已过保留期清理）；`GET /api/split/:id/assembly` 在未完成时返回 409 `E_SPLIT_NOT_READY`，旧记录 / 三角面超限 / 写出失败时为 410 `E_SPLIT_NO_ASSEMBLY`（前端收到后置 `assemblyFailed`，回退到逐件预览）。
- **Node 回退后端**：`/api/split*` 返回 `501 E_SPLIT_BACKEND_REQUIRED`，拆分需要默认 Go 后端内置引擎。
- **测试**：`engine/split_test.go`（STEP 结构树名称与位置、STL/OBJ/3MF 连通分量、单件提示、非法格式）、`engine/split_assembly_test.go`（零件包围盒/质心/体积/面积、`OSBPART1` 写出与截断、超限降级）、`server/split_api_test.go`（上传 → 拆分 → 轮询 → 下载 / 预览 / 整体网格 → 415 拒绝）。

## 6. 打印风险分析（`/print-risk`，`/api/print-risk`）

| 输入格式 | 几何获取方式 | 分析方式 |
| --- | --- | --- |
| STEP / STP | OCCT 三角化（0.5 mm 偏差）后解析三角面 | 与网格格式共用同一套 Go 射线壁厚检测 |
| STL / 3MF / OBJ | 与拆分 / 转换相同的内置网格读取链路（3MF 含组件/实例变换与单位换算） | 焊点重建拓扑 → BVH 加速射线检测 |

- **检测原理**：焊点重建拓扑后对每个三角面沿法向内侧发射射线，最近交点距离即该面局部壁厚（BVH 中位分割 + Möller–Trumbore 双面求交，最多 4 协程并行）。
- **风险阈值**（随结果返回）：高风险 `< 0.8 mm`、中风险 `0.8–1.6 mm`（含未测到壁厚的开放面，保守提示）、低风险 `≥ 1.6 mm`；按常见 0.4 mm 喷嘴 FDM 经验设定。
- **薄壁区域**：壁厚 `< 1.6 mm` 的面片按「共享边 + 对侧命中面」并查集合并，同一薄壁的上下表面算同一处；返回区域数量、面片数、最小/平均/最大壁厚、面积、中心位置（明细最多列出风险最高的前 200 处）。
- **薄壁检测结果（独立汇总，与上方 0.8 / 1.6 mm 风险着色两套并存）**：
  - 设置面板提示「高风险面片 = 薄壁」；三档默认 `(0, 0.5)` mm `#ff1200`、`(0.5, 1.2)` mm `#ff9529`、`(1.2, 以上)` mm `#a5a5a5`，区间边界与颜色可在界面编辑。
  - **薄壁区域定义**：面积 `> 1 mm²`（默认 1 mm²，可在 0–1,000,000 mm² 范围调整，用于滤除零碎网格噪点）。符合阈值的连通薄壁区域按其最小壁厚归入唯一一档，因此各档「数量 pcs」按**区域数**统计，与「薄壁区域数量」一致；`有无风险` 等价于高风险档（默认 0~0.5 mm）区域数量 > 0。
  - 结果字段：`hasRisk`、`settings`（含 `areaThresholdMM2` 与三档 `bands`）、`bandCounts`（`high` / `medium` / `low`）、`thinWallCount`、`maxThicknessMM`、`minThicknessMM`；界面与 HTML 报告均展示上述汇总。
  - **设置保存与重算**：分析时额外写出 `thinwall.bin`（`OSBTHK01` 快照，含每面壁厚、面积与邻接对）；`POST /api/print-risk/{id}/thin-wall` 校验三档首尾相接且边界严格递增后，基于快照即时重算并写回 `meta.json` 与报告，无需重跑射线检测。非法区间返回 `E_BAD_REQUEST`（400）。
- **输出**：风险着色网格 `OSBRISK1` 二进制（8B 魔数 + uint32 面数 + float32 坐标 + uint8 风险等级 0低/1中/2高）供前端 Three.js 顶点着色；自包含 HTML 报告含摘要、风险色谱、壁厚直方图、薄壁检测结果、区域明细与检测说明。
- **前端风险画布**：`PrintRiskViewer` 解析 `OSBRISK1` 按风险档拆为三个 Mesh（顶点色着色），与装配体拆分共用 `viewer/` 外壳：工具栏 18 项（回到原点、旋转、平移、色标图示、测量 M、模型属性、剖切、包围盒、结构树、局部放大、实时位置、坐标轴、基本信息、模型效果、显示/隐藏、截图、全屏，另加设置与收起）+ 设置面板（背景色、语言、单位、测量小数位（2–5）、原点模式、缩放中心、功能菜单标准 / 精简、圆心距显示（d / dmin / dmax）、包围盒默认、预设材料、恢复默认；隐藏「模型颜色」，颜色由风险等级决定，设置按页面独立存入 `localStorage`）+ 左下角色标图示（高 / 中 / 低三档面片数与薄壁区间 pcs）+ 右下角风险分层结构树（逐档显隐，显示/隐藏工具可一键只留中高风险）+ 模型属性（与装配体同一套：基础属性 体积 / 表面积 / 包围盒 / 包围盒体积 / 预设材料 / 重量，数值可复制；场景属性 实体数 / 顶点数 / 线条数 / 三角面数，表面积由风险网格逐面累加） / 基本信息 / 帮助弹窗；不提供爆炸、拖动与自由上色。
- **限额与错误码**：单文件 ≤ 100 MB（`E_PRINT_RISK_TOO_LARGE` 413）；格式不支持 `E_PRINT_RISK_UNSUPPORTED`（415）；无有效面片 `E_PRINT_RISK_EMPTY`（400）；超时 20 分钟 `E_PRINT_RISK_TIMEOUT`（504）；产物过期 `E_PRINT_RISK_EXPIRED`（410）。结果与风险网格按保留期自动清理，最近记录可在有效期内随时重新打开。
- **Node 回退后端**：`/api/print-risk*` 返回 `501 E_PRINT_RISK_BACKEND_REQUIRED`。
- **测试**：`engine/printrisk_test.go`（厚实体全低风险、0.5 mm 薄板高风险且上下表面合并为 1 处、OBJ/3MF/STEP 链路、开放面片提示、非法格式、薄壁检测结果默认分档与改区间/面积阈值重算、非法设置拒绝）、`server/printrisk_api_test.go`（上传 → 分析 → 轮询 → 风险网格 / 最近记录 / 报告、薄壁区间设置接口持久化与非法区间拒绝、415 拒绝）。

## 7. CNC 制造分析（`/cnc-analysis`，`/api/cnc-analysis`）

| 输入格式 | 是否支持 | 说明 |
| --- | --- | --- |
| STEP / STP（单零件实体） | 支持 | OCCT XCAF 读取结构树：单零件导出面级 B-Rep 描述（曲面类型/凹面/参数/包围盒/面积）、平面凹棱与 14³ 采样内腔，再三角化生成问题着色网格与 STL 网格质量统计 |
| STEP / STP（装配体） | 拒绝 | `E_CNC_ASSEMBLY_UNSUPPORTED`（415），提示只保留单个零件另存 |
| STL / OBJ / 3MF / IGES 等其他格式 | 拒绝 | `E_CNC_UNSUPPORTED`（415），提示先转换为 STEP 单零件实体；「STL模型检测」指 STEP 三角化后的中间 STL 网格质量，不开放 STL 上传 |

- **19 项检查与阈值**（随结果返回，界面与报告如实展示；`info` 提示项不计扣分）：
  1. **尺寸检测**：任一外形 `> 600 mm` 中 / `> 1000 mm` 高风险；最小外形 `< 3 mm` 中 / `< 1 mm` 高风险。
  2. **底部R角检测**：贴近零件底面或腔底面的凹圆角（圆环小半径 / 局部凹圆柱），`R < 3 mm` 中 / `< 1.5 mm` 高风险。
  3. **深腔检测**：近似方形凹腔（槽长 ≤ 2.5×宽），深宽比 `> 4` 中 / `> 6` 高风险。
  4. **深槽检测**：细长槽（槽长 > 2.5×宽），深宽比 `> 4` 中 / `> 6` 高风险。
  5. **深孔检测**：整圈凹圆柱聚合为孔后，孔深/孔径 `> 3` 中 / `> 5` 高风险。
  6. **微孔检测**：孔径 `< 2 mm` 中 / `< 1 mm` 高风险（微孔需特种工艺）。
  7. **内圆角检测**：非底部凹圆角 `R < 3 mm` 中 / `< 1.5 mm` 高风险。
  8. **窄槽检测**：槽宽 `< 3 mm` 中 / `< 1.5 mm` 高风险。
  9. **薄壁检测**：相对外表面间距或同心圆筒壁厚 `< 1.5 mm` 中 / `< 0.8 mm` 高风险；含孔壁到外形边界余量 `< 1 mm` / `< 0.5 mm`。
  10. **通尖角边检测**：两竖直平面构成的凹棱（边长 ≥ 1 mm），法向夹角 `≤ 120°` 中 / `≤ 90.5°` 高风险。
  11. **盲尖角边检测**：含水平底/顶面的凹棱，`≤ 120°` 中 / `≤ 100.5°` 高风险（底面清根更困难）。
  12. **倒扣孔特征检测**：埋入孔（轴向两端不通向外形）或同轴局部扩径阶梯孔，记高风险。
  13. **斜孔检测**：孔轴线偏离最近 X/Y/Z 主轴 `> 1°` 记中风险。
  14. **Logo检测**：疑似 Logo / 文字雕刻的浅小自由曲面簇（面积 1–800 mm²、厚度 ≤ 1.2 mm）记中风险【启发式识别，需人工复核】。
  15. **倒扣特征检测**：朝下凹面（相对 +Z 退刀方向存在干涉）聚合成倒扣区域，记中/高风险【启发式识别，需人工复核】。
  16. **螺纹检测**：孔壁附近 ≥ 4 处等间距（≤ 2.5 mm、间距波动 ≤ 45%）牙型曲面，记中风险【启发式识别；STEP 常简化螺纹，牙型规格需人工复核】。
  17. **STL模型检测**：STEP 三角化生成的中间 STL 网格质量（开放边 / 非流形边 / 方向不一致边 / 退化面），缺陷 > 20 条高风险、其余中风险；仅代表网格质量，不代表 B-Rep 精度。
  18. **检测相同特征**：聚合同半径/深度的孔、同半径圆角、同尺寸槽，达到 3 处以上输出 `info` 提示，建议批量刀具与固定循环。
  19. **内部结构检测**：实体分类器 14³ 网格采样发现与外界不通的封闭内腔记高风险；多于 1 个壳但未见明显内腔时输出 `info` 提示【小腔可能漏检】。
- **问题输出**：每条问题含类别（19 项之一）、级别（high / medium / info）、标题、说明、模型坐标位置与修改建议；总问题上限 300 条（单项 45 条、尖角边合计 120 条），超出给出截断提示；摘要含外形尺寸、孔数、圆角数、槽数、通/盲尖角数、内腔数、重复特征组数、网格统计、高/中风险与提示数、综合风险等级与可加工性评分（100 − 8×高风险 − 3×中风险，下限 0；info 不扣分）。
- **问题位置着色**：复用 `OSBRISK1` 二进制格式（0 正常 / 1 中风险 / 2 高风险）；孔用圆柱邻域、尖角用线段 1.5 mm 邻域、其余特征用球形邻域着色；前端 `ViewerStage` 用 CNC 色板（灰蓝 / 橙 / 红）渲染。网格级缺陷与尺寸问题无单一几何位置，仅在清单与报告中给出包围盒中心说明。
- **通知**：上传开始时申请浏览器通知权限（若为 default）；检测完成弹出应用内 Toast，并在已授权时发送系统通知「CNC 制造分析完成」。
- **限额与错误码**：单文件 ≤ 150 MB（`E_CNC_TOO_LARGE` 413）；格式不支持 `E_CNC_UNSUPPORTED`（415）；装配体 `E_CNC_ASSEMBLY_UNSUPPORTED`（415）；无有效几何 `E_CNC_EMPTY`（400）；超时 20 分钟 `E_CNC_TIMEOUT`（504）；产物过期 `E_CNC_EXPIRED`（410）。结果保存在 `cnc/<id>/meta.json` + `cncmesh.bin`，按保留期自动清理。
- **Node 回退后端**：`/api/cnc-analysis*` 返回 `501 E_CNC_BACKEND_REQUIRED`。
- **测试**：`engine/cnc_test.go`（单零件 STEP 特征提取、问题分类/建议/着色等级、装配体拒绝、非法格式）、`server/cnc_api_test.go`（上传单零件 STEP → 轮询 → 网格 / 最近记录 / 报告、415 拒绝、装配体异步错误码）。
