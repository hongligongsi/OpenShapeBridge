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

- **限额**：单文件 ≤ 150 MB（`config.SplitMaxFileMB`），单次拆分零件数上限 2000（`E_SPLIT_TOO_MANY_PARTS`），单任务超时 15 分钟（`E_SPLIT_TIMEOUT`）；单并发队列，与格式转换队列相互独立。
- **预览**：拆分过程中画布通过 `/api/preview?fileId=`（STEP）或 `/api/files/:id/raw`（网格）显示整体装配体；完成后 `/api/split/:id/parts/:partId/preview` 统一返回二进制 STL（`.stl` 零件直接返回，`.stp` 零件由 `--preview` 子进程按需三角化）。
- **错误码**：`E_SPLIT_UNSUPPORTED`（415，格式不在拆分范围）、`E_SPLIT_TOO_LARGE`（413，超过 150 MB）、`E_SPLIT_TOO_MANY_PARTS`（400）、`E_SPLIT_EMPTY`（400，无有效几何）、`E_SPLIT_TIMEOUT`（504）、`E_SPLIT_NOT_FOUND`（404）、`E_SPLIT_EXPIRED`（410，产物已过保留期清理）。
- **Node 回退后端**：`/api/split*` 返回 `501 E_SPLIT_BACKEND_REQUIRED`，拆分需要默认 Go 后端内置引擎。
- **测试**：`engine/split_test.go`（STEP 结构树名称与位置、STL/OBJ/3MF 连通分量、单件提示、非法格式）、`server/split_api_test.go`（上传 → 拆分 → 轮询 → 下载 / 预览 → 415 拒绝）。

## 6. 打印风险分析（`/print-risk`，`/api/print-risk`）

| 输入格式 | 几何获取方式 | 分析方式 |
| --- | --- | --- |
| STEP / STP | OCCT 三角化（0.5 mm 偏差）后解析三角面 | 与网格格式共用同一套 Go 射线壁厚检测 |
| STL / 3MF / OBJ | 与拆分 / 转换相同的内置网格读取链路（3MF 含组件/实例变换与单位换算） | 焊点重建拓扑 → BVH 加速射线检测 |

- **检测原理**：焊点重建拓扑后对每个三角面沿法向内侧发射射线，最近交点距离即该面局部壁厚（BVH 中位分割 + Möller–Trumbore 双面求交，最多 4 协程并行）。
- **风险阈值**（随结果返回）：高风险 `< 0.8 mm`、中风险 `0.8–1.6 mm`（含未测到壁厚的开放面，保守提示）、低风险 `≥ 1.6 mm`；按常见 0.4 mm 喷嘴 FDM 经验设定。
- **薄壁区域**：壁厚 `< 1.6 mm` 的面片按「共享边 + 对侧命中面」并查集合并，同一薄壁的上下表面算同一处；返回区域数量、面片数、最小/平均/最大壁厚、面积、中心位置（明细最多列出风险最高的前 200 处）。
- **输出**：风险着色网格 `OSBRISK1` 二进制（8B 魔数 + uint32 面数 + float32 坐标 + uint8 风险等级 0低/1中/2高）供前端 Three.js 顶点着色；自包含 HTML 报告含摘要、风险色谱、壁厚直方图、区域明细与检测说明。
- **限额与错误码**：单文件 ≤ 100 MB（`E_PRINT_RISK_TOO_LARGE` 413）；格式不支持 `E_PRINT_RISK_UNSUPPORTED`（415）；无有效面片 `E_PRINT_RISK_EMPTY`（400）；超时 20 分钟 `E_PRINT_RISK_TIMEOUT`（504）；产物过期 `E_PRINT_RISK_EXPIRED`（410）。结果与风险网格按保留期自动清理，最近记录可在有效期内随时重新打开。
- **Node 回退后端**：`/api/print-risk*` 返回 `501 E_PRINT_RISK_BACKEND_REQUIRED`。
- **测试**：`engine/printrisk_test.go`（厚实体全低风险、0.5 mm 薄板高风险且上下表面合并为 1 处、OBJ/3MF/STEP 链路、开放面片提示、非法格式）、`server/printrisk_api_test.go`（上传 → 分析 → 轮询 → 风险网格 / 最近记录 / 报告、415 拒绝）。

## 7. CNC 制造分析（`/cnc-analysis`，`/api/cnc-analysis`）

| 输入格式 | 是否支持 | 说明 |
| --- | --- | --- |
| STEP / STP（单零件实体） | 支持 | OCCT XCAF 读取结构树：单零件走 B-Rep 特征提取（圆柱孔壁、平面凹棱、包围盒）；再三角化生成问题着色网格 |
| STEP / STP（装配体） | 拒绝 | `E_CNC_ASSEMBLY_UNSUPPORTED`（415），提示只保留单个零件另存 |
| STL / OBJ / 3MF / IGES 等其他格式 | 拒绝 | `E_CNC_UNSUPPORTED`（415），提示先转换为 STEP 单零件实体 |

- **检查项与阈值**（随结果返回，界面与报告如实展示）：
  - 尺寸：任一外形尺寸 `> 600 mm` 中风险、`> 1000 mm` 高风险（超出/接近常规小型加工中心行程）；最小外形尺寸 `< 3 mm` 中风险、`< 1 mm` 高风险（装夹困难）。
  - 孔位：圆柱孔壁按同轴同径聚合；孔径 `< 2 mm` 中风险、`< 1 mm` 高风险；孔轴线偏离 X/Y/Z 主轴 `> 1°` 记斜孔中风险；孔壁到包围盒外表面材料余量 `< 1 mm` 中风险、`< 0.5 mm` 高风险。
  - 尖角：两相邻平面的凹棱（实体分类器判定凹凸，边长 ≥ 1 mm），法向夹角 `≤ 120°` 中风险、`≤ 90.5°` 高风险（立铣刀无法清根，建议增加圆角或注明清根工艺）。
  - 深腔 / 深孔：按孔深与直径之比（深径比）检查，`> 3` 中风险、`> 5` 高风险。
- **问题输出**：每条问题含类别（尺寸/孔位/尖角/深腔）、级别、标题、说明、模型坐标位置与修改建议；问题总数上限 200 条（尖角 150、孔位 120），超出给出截断提示；摘要含外形尺寸、孔数、尖角数、高风险/中风险数、综合风险等级与可加工性评分（100 − 8×高风险 − 3×中风险，下限 0）。
- **问题位置着色**：复用 `OSBRISK1` 二进制格式（0 正常 / 1 中风险 / 2 高风险）；把孔壁附近面片按该孔最高风险着色，把尖角边线段 `1.5 mm` 邻域面片按尖角级别着色；前端 `ViewerStage` 用 CNC 色板（灰蓝 / 橙 / 红）渲染。尺寸问题没有单独面片位置，在问题清单与报告中给出包围盒中心位置。
- **通知**：上传开始时申请浏览器通知权限（若为 default）；检测完成弹出应用内 Toast，并在已授权时发送系统通知「CNC 制造分析完成」。
- **限额与错误码**：单文件 ≤ 150 MB（`E_CNC_TOO_LARGE` 413）；格式不支持 `E_CNC_UNSUPPORTED`（415）；装配体 `E_CNC_ASSEMBLY_UNSUPPORTED`（415）；无有效几何 `E_CNC_EMPTY`（400）；超时 20 分钟 `E_CNC_TIMEOUT`（504）；产物过期 `E_CNC_EXPIRED`（410）。结果保存在 `cnc/<id>/meta.json` + `cncmesh.bin`，按保留期自动清理。
- **Node 回退后端**：`/api/cnc-analysis*` 返回 `501 E_CNC_BACKEND_REQUIRED`。
- **测试**：`engine/cnc_test.go`（单零件 STEP 特征提取、问题分类/建议/着色等级、装配体拒绝、非法格式）、`server/cnc_api_test.go`（上传单零件 STEP → 轮询 → 网格 / 最近记录 / 报告、415 拒绝、装配体异步错误码）。
