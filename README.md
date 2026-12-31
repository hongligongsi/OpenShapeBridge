# OpenShapeBridge · 本地 3D 模型 / 2D 图纸查看与格式转换工具

一个**本地优先、无上传**的三维模型与二维图纸查看器，同时保留 STEP（AP214）等格式的模型格式转换。解析、三角化、渲染、拓扑重建与写出全部在运行它的电脑上完成，模型文件不会离开本机。

- **查看器（`/viewer`）**：点击或拖拽上传，支持 STEP / STP / STL / OBJ / 3MF / PLY / GLB / IGS / X_T / SAT / 3DM / GLTF / JT / PRT / SLDPRT / SLDASM / IFC / DWG / DXF 与 ZIP / RAR / 7Z 压缩包；单文件 ≤ 200 MB、包内 ≤ 50 个文件。画布内置单行胶囊浮动工具栏（回到原点、测量 M、平移、缩放、背景色、隐藏标注、图层、区域识别、基本信息、包围盒、全屏、设置、分享、收起；收起后精简为常用工具与「更多 »」，容器不够宽时整条胶囊横向滚动），三维模型下方另有底部悬浮 ↺ / ↻ 旋转按钮（点击步进旋转 45°），默认「平移」：左键拖动平移、右键旋转；「测量」依次点击两点显示距离（小数位与圆心距写法跟随设置，再次点击清空）；「缩放」框选区域放大；「区域识别」框选统计 3D 顶点命中率或 2D 图元与图层分布；2D 图纸另有文档图层列表（逐层显隐 / 全部显示 / 全部隐藏）；设置面板与装配体拆分共用（背景色、模型颜色、语言、单位、测量小数位 2–5 位、原点模式、缩放中心、菜单模式、圆心距显示 d / dmin / dmax、包围盒默认、预设材料），设置本地持久化（`osb.viewer.settings.v1`）。
- **模型格式转换（`/`）**：把受支持的输入转换为 STEP 等目标格式，保持原有串行队列、子进程隔离与任务工作记录。
- **装配体拆分（`/split`）**：上传 STEP / STP（按产品结构树拆分）、3MF / OBJ / STL（按可拆解连通壳体拆分）装配体模型，一键拆出独立零件文件（≤ 150 MB，免费不限次数）；拆分过程画布显示整体装配体预览，完成后进入**装配体联动画布**（`OSBPART1` 整体网格 + 每件包围盒 / 质心 / 体积 / 面积）：零件列表、结构树与画布双向联动（选中高亮并定位、显示/隐藏、隔离）；画布内置 20 项工具（回到原点、旋转、平移、测量 M、模型属性、剖切、结构树、爆炸 NEW、包围盒 OBB/AABB、拖动（二级工具条：撤销 / 单个拖动 / 单个复位 / 全部复位）、局部放大、自由上色、批注 NEW、实时位置、坐标轴、基本信息、模型效果、显示/隐藏、截图、全屏）与「分享」；「爆炸」「批注」带 NEW 角标，收起后精简条为回到原点、旋转、测量 M、结构树、爆炸、批注、分享与「更多 »」（容器不够宽时整条胶囊横向滚动）；「模型效果」为单行弹层（撤销 + 透明 / 轮廓线 / 线框模式 / 无阴影），画布底部另有悬浮 ↺ / ↻ 旋转按钮（点击步进旋转 45°，与打印风险、查看器三画布一致），「批注」开启后点击模型放置编号标注（可先在二级条输入说明文字，支持撤销 / 清空 / 完成），「分享」复制当前页面链接与完整设置面板（背景色、模型颜色、语言、单位、测量小数位（2–5 位）、原点模式、缩放中心、功能菜单自定义、圆心距显示（d / dmin / dmax）、包围盒默认、预设材料、恢复默认，设置本地持久化）；「模型属性」弹窗分基础属性（体积 / 表面积 / 包围盒 / 包围盒体积 / 预设材料 / 重量，数值右侧图标可一键复制）与场景属性（实体数 / 顶点数 / 线条数 / 三角面数），预设材料内置 7 种常用材料（铝合金 / 碳钢 / 不锈钢 / 铜材 / 黄铜 / 工程塑料 ABS / 尼龙 PA12），切换即按密度重算重量；零件列表逐件预览 / 下载（STEP 输出 `.stp` 零件，网格输出 `.stl` 零件）。
- **打印风险分析（`/print-risk`）**：上传 STEP / STP / STL / 3MF / OBJ（≤ 100 MB），Go 引擎对每个三角面做 BVH 射线壁厚检测，按低/中/高三档风险着色面片（绿/橙/红），给出薄壁区域数量、每处壁厚数据与分布直方图；**薄壁检测结果**（有无风险、三档壁厚区间 pcs 数量、最大/最小壁厚、面积阈值 > 1 mm² 的薄壁区域数量）与**薄壁区间设置**弹窗（默认 `0~0.5` / `0.5~1.2` / `1.2 mm 以上`，可自定义边界与颜色，保存后基于快照即时重算，无需重跑射线）；分析完成后的**风险画布**与装配体拆分共用同一套外壳：顶部工具栏（回到原点、旋转、平移、色标图示、测量 M、模型属性、剖切、包围盒、结构树、局部放大、实时位置、坐标轴、基本信息、模型效果、显示/隐藏、截图、全屏；单行胶囊可「« 收起」为常用工具 +「更多 »」）＋ 画布底部悬浮 ↺ / ↻ 旋转按钮（点击步进旋转 45°，与装配体、查看器三画布一致）＋ 设置面板（背景色、语言、单位、测量小数位（2–5 位）、原点模式、缩放中心、功能菜单自定义、圆心距显示（d / dmin / dmax）、包围盒默认、预设材料、恢复默认）＋ 左下角色标图示（风险三档面数与薄壁区间 pcs）＋ 可按高/中/低风险逐档显隐的风险分层；支持查看文件有效期内的最近分析记录，并一键生成自包含 HTML 报告（可打印为 PDF）。
- **CNC 制造分析（`/cnc-analysis`）**：上传 STEP / STP 单零件模型（≤ 150 MB，不支持装配体格式），Go + OCCT 引擎执行 19 项可加工性检查（尺寸、底部R角、深腔、深槽、深孔、微孔、内圆角、窄槽、薄壁、通/盲尖角边、倒扣孔、斜孔、Logo、倒扣特征、螺纹、STL模型网格、相同特征、内部结构），在模型上着色标出问题位置（灰蓝正常 / 橙中风险 / 红高风险），逐条给出修改建议；启发式项目（Logo / 螺纹 / 倒扣 / 内腔采样 / 中间 STL 网格）均在详情中如实标注局限。检测完成即弹出通知并触发浏览器通知（若已授权），结果与自包含 HTML 报告在文件有效期内随时可查看（免费不限次数）。

界面遵循 Apple Design 原则：暖白底色、克制的蓝色点缀、清晰的层级与即时反馈，兼顾桌面与窄屏操作。

[![模型格式转换](screenshots/01-workbench.png)](screenshots/01-workbench.png)

<p align="center">
  <a href="docs/README.md"><strong>📚 全部文档</strong></a>
  · <a href="https://github.com/hongligongsi/OpenShapeBridge/wiki">GitHub Wiki</a>
  · <a href="README.bilingual.md">README (English / 简体中文)</a>
  · <a href="docs/project-structure.md">项目结构说明</a>
  · <a href="docs/format-matrix.md">格式兼容矩阵</a>
  · <a href="docs/bridge-engine.md">桥接引擎接入</a>
  · <a href="SECURITY.md">安全与隐私</a>
</p>

---

## 1. 已支持的输入格式

| 输入格式 | 扩展名 | 引擎 | 默认输出 | 说明 |
| --- | --- | --- | --- | --- |
| STL | `.stl` | 内置流式网格转 B-Rep 引擎 | `.stp` (STEP AP214) | 支持二进制与 ASCII；容差感知焊点与质心化坐标、剔除细长退化面、修复少量反向面与朝内法向、重建边拓扑、共面三角面合并、判定封闭流形 |
| IGES / IGS | `.igs`, `.iges` | OpenCascade 7.9（CGO 直连本机动态库） | `.stp` (STEP AP214) | 离线读取 IGES 并写回 STEP，无需 Node / WASM |
| STEP / STP | `.step`, `.stp` | OpenCascade 7.9（CGO 直连本机动态库） | `.stp` (STEP AP214) | 读取后按 AP214 规范化重写，几何不变，顺带校验结构 |
| SLDPRT / SLDASM | `.sldprt`, `.sldasm` | 本机桥接引擎 | `.stp` | 需已授权的 CrossManager Advanced 或自定义命令 |
| PRT | `.prt` | 本机桥接引擎 | `.stp` | 可用 `CX_BRIDGE_PRT_FORMAT` 指定 `CREO` 或 `UNIGRAPHICS` |
| X_T | `.x_t` | 本机桥接引擎 | `.stp` | Parasolid 模型 |
| JT | `.jt` | 本机桥接引擎 | `.stp` | JT 轻量化模型 |
| SAT | `.sat` | 本机桥接引擎 | `.stp` | ACIS 实体模型 |
| 3DM | `.3dm` | 内置 openNURBS + OpenCascade | `.stp` | Rhino 3DM 模型：读取 NURBS / B-rep / 挤出 / 网格 / SubD 并转为 STEP AP214 |
| OBJ / PLY / GLB / GLTF | `.obj`, `.ply`, `.glb`, `.gltf` | 内置网格读取（OCCT DE 读取器 + 自研 PLY 解析） | `.stp` (STEP AP214) | 读出三角面后与 STL 共用焊点、共面合并、封闭修复与流式写出；OBJ / PLY 默认按毫米处理，GLB / GLTF 按 glTF 2.0 规范的米 ×1000 换算为毫米；PLY 点云（无面片）不可转换；glTF 外链 `.bin` 请改用自包含 GLB |
| IFC | `.ifc` | 内置 IfcOpenShell 精确内核（IFC2x3 / IFC4；其余 schema 回退轻量面片解析） | `.stp` (STEP AP214) | 参数化构件（`IfcExtrudedAreaSolid` 等）逐实体求解为精确 B-Rep，多线程并行；未编译精确内核时回退轻量 IFC-SPF 解析器 |

> **关于原生 CAD 格式**：本软件不捆绑、不破解任何商业 CAD 内核。SLDPRT / SLDASM / PRT / X_T / JT / SAT 需用户自备合法授权的本机桥接引擎；未接入时明确报 `E_BRIDGE_REQUIRED` 并提供接入指引，绝不伪造转换结果。接入方法见 [`docs/bridge-engine.md`](docs/bridge-engine.md)。

### 查看器支持范围（`/viewer`）

| 解码链路 | 格式 | 说明 |
| --- | --- | --- |
| 浏览器本地直读 | STL / OBJ / 3MF / PLY / GLB / GLTF | Three.js 加载器在本地解析并渲染三维网格 |
| 浏览器 Canvas 2D | DXF | 自研 DXF 解析器绘制 LINE / LWPOLYLINE / CIRCLE / ARC / ELLIPSE / TEXT 等图元 |
| 本机 OpenCascade 三角化 | STEP / STP / IGES / IGS / 3DM | 独立 `--preview` 子进程三角化为二进制 STL 后渲染（3DM 由内置 openNURBS 读取） |
| 本机 IfcOpenShell / 轻量 IFC-SPF 解析 | IFC | 优先 IfcOpenShell 精确求解参数化几何后三角化；未编译精确内核或其他 schema 时回退轻量解析器提取三角化 / 面片几何 |
| 本机授权桥接 → STEP | X_T / SAT / JT / PRT / SLDPRT / SLDASM | 需已配置桥接引擎；未配置时如实提示，不伪造预览 |
| 本机外部 DWG 转换 | DWG | 自动探测 PATH 中的 `dwg2dxf`（GNU LibreDWG，容器镜像已内置）转为 DXF 后查看；也可用 `CX_DWG_CONVERTER_CMD` 指定其他转换器；R2021+ 不支持 |

查看器与模型格式转换共用同一份格式表与限额；无法解码的格式会明确显示原因与处理建议。

### 可选输出格式（模型格式转换「选择输出格式」）

| 输出格式 | 扩展名 | 方式 | 说明 |
| --- | --- | --- | --- |
| STP | `.stp` | 内置 | STEP AP214，STL 输出为共面合并后的平面 B-Rep（封闭网格为实体，开放网格为曲面壳体） |
| IGES | `.igs` | 内置 | OpenCascade 写出 IGES 5.3，单位 mm |
| STL | `.stl` | 内置 | OpenCascade 三角化后写出二进制 STL |
| WRL | `.wrl` | 内置 | OpenCascade 写出 VRML 2.0 场景 |
| DXF | `.dxf` | 内置 | 三角网格写出 DXF R12 `3DFACE` 实体 |
| X_T / SAT / 3DM / C4D | `.x_t` / `.sat` / `.3dm` / `.c4d` | 本机授权桥接 | 商业专有格式，需已配置的 CrossManager Advanced 或自定义 `CX_BRIDGE_CMD`；未接入时明确报 `E_BRIDGE_REQUIRED`，不生成错误文件 |

非 STP 输出统一先生成中间 STEP 再转写目标格式；网格类输出按三角面表达，不恢复原始 CAD 参数化曲面与特征历史。

---

## 2. 大小与稳定性约束

| 约束 | 默认值 | 行为 |
| --- | --- | --- |
| 单文件上限 | **200 MB** | 前端预检 + 服务端流式字节计数双重拦截，超限返回 `413 E_FILE_TOO_LARGE` |
| 大文件提醒 | **≥ 20 MB** | 转换前弹出确认框，明确提示「文件越大、三角面越多，解析、焊点、重建边拓扑与写出 STEP 的耗时越长」 |
| 三角面上限（STL / OBJ / PLY / GLB / GLTF） | 4,000,000 面 | 与 200 MB 体积上限对齐（200 MB 二进制 STL 约 4,194,304 面）；可用 `CX_MAX_STL_TRIANGLES` 调整 |
| 单批文件数 | 24 个 | 避免浏览器与任务队列过载 |
| 压缩包导入 | ZIP / RAR / 7Z，单包 ≤ 200 MB、包内 ≤ 50 文件、解压总量 ≤ 600 MB | 拒绝加密、嵌套压缩包、路径穿越与不支持格式，逐项反馈 |
| STL 坐标单位 | 默认毫米，可选 cm / m / in | 界面明示默认单位，输出 STEP 统一为毫米并按系数换算坐标 |
| 任务取消 | 单个任务 / 整个批次 | 取消排队中或转换中任务，已完成结果保留 |
| 单任务超时 | 180 秒（桥接 300 秒） | 超时强制终止独立子进程，不波及其他任务 |
| 本地数据保留 | 24 小时 | 到期自动清除输入副本、输出与临时文件；可随时「一键彻底清除」 |

**稳定不中断策略**（吸收批量转换防卡死原则）：严格串行队列 → 每个任务独立子进程 → 超时强杀 → 损坏文件隔离并继续下一个 → 纯英文短路径临时目录 → 历史持久化到 `history.json` → 转换成功即删除输入副本 → 失败 / 取消的任务即时清理中间文件，残留临时文件同样按保留期过期清除。

**批量收尾**：列表逐项显示等待 / 转换 / 成功 / 失败 / 已取消，并汇总各类数量；提供「重试失败项」（暂存副本已被清理的会自动重新上传源文件）、「输出目录」（在系统文件管理器中定位输出）与「打包下载 ZIP」。已取消的单个任务也可重试。

---

## 3. 快速开始

**不想编译？** 直接下载 [v1.1.4 Windows 发行包](https://github.com/hongligongsi/OpenShapeBridge/releases/download/v1.1.4/OpenShapeBridge-v1.1.4-win64.zip)（含 exe 与全部运行期 DLL），解压后双击 `start-openshapebridge.bat` 即可；[全部 Release](https://github.com/hongligongsi/OpenShapeBridge/releases)。

**默认后端是纯 Go 单二进制**（`go-backend/dist/OpenShapeBridge.exe`）：转换引擎、HTTP 服务、串行队列与 SSE 全部在同一个可执行文件里，前端页面已内嵌其中；运行期只需同目录的 OpenCascade 运行库 DLL，**不再需要 Node.js**。旧的 Node 版后端仍保留在 `server/`，可随时回退。

要求：Node.js 18+（推荐 22）仅用于前端构建与测试脚本。`go-backend/dist/` 是本机构建产物，**不纳入 Git**（`.gitignore` 中的 `dist/` 与 `*.exe`）：全新克隆的仓库需要先 `npm run build:go` 生成，或使用发行包。

```bash
npm install
npm run build      # 构建前端（tsc --noEmit && vite build）
npm run build:go   # 同步前端进 webdist 并编译 Go 二进制（详见下）
npm start          # 启动 Go 版，访问 http://127.0.0.1:5178
```

也可以直接双击或运行 `go-backend/dist/OpenShapeBridge.exe`；`npm run start:node` 可切回旧 Node 后端对照。

编译 Go 版的工具链（仅首次需要）：Go 1.22+、MinGW-w64 (UCRT) 的 `g++`，以及 OpenCascade 7.9 开发包（MSYS2 `mingw-w64-ucrt-x86_64-opencascade`）：`include/opencascade` 头文件与 `lib/libTK*.dll.a` 导入库；内置 3DM 解码还需要 openNURBS 源码（首次构建时 `scripts/build-go.ps1` 会自动调用 `scripts/build-opennurbs.ps1` 编译静态库）。可选的 IFC 精确内核由 `scripts/build-ifcopenshell.ps1` 构建并通过 `IFCO_ROOT` 接入；DWG 预览由 `scripts/build-libredwg.ps1` 构建外部 `dwg2dxf` 并自动探测。构建后 `scripts/resolve-runtime-dlls.ps1` 会按 PE 导入表自动补齐运行期 DLL。路径可用 `GO_EXE`、`OCCT_ROOT`、`MINGW_BIN`、`OPENNURBS_SOURCE`、`OPENNURBS_LIB`、`IFCO_ROOT` 覆盖，详见 `docs/go-backend.md` 与 `scripts/build-go.ps1`。

开发模式（Node 后端 + Vite 热更新，便于改前端）：

```bash
npm run dev
```

**Docker 服务器部署**（Go 完整链路，macOS / Linux / Windows 通用；隐私文案自动切换为「文件仅上传到你的服务器」）：

```bash
# 官方多架构镜像（linux/amd64 + linux/arm64，Apple Silicon Mac 原生运行，无需本地编译）
echo "CX_ALLOW_NO_TOKEN=1" > .env   # 无登录公开部署；或改用 CX_AUTH_TOKEN=随机令牌
docker compose pull && docker compose up -d

# 想从源码自行构建：docker compose up -d --build（首次约 20–40 分钟，OCCT 编译占大头）
```

镜像发布在 `ghcr.io/hongligongsi/openshapebridge:latest`；公网开放访问须加 HTTPS 反代并收紧 `CX_ALLOWED_HOSTS`，完整指南见 [`docs/docker-deployment.md`](docs/docker-deployment.md)。

服务默认绑定 `127.0.0.1`；若端口被占用会自动顺延。可用环境变量（标注「仅 Go」的只有默认后端读取；完整说明见 [`docs/project-structure.md`](docs/project-structure.md) §11）：

| 变量 | 说明 | 默认值 |
| --- | --- | --- |
| `PORT` | 服务端口 | `5178` |
| `CX_HOST` | 监听地址；服务器 / 容器部署设 `0.0.0.0`，此时必须设置 `CX_AUTH_TOKEN` 或显式豁免 `CX_ALLOW_NO_TOKEN=1` | `127.0.0.1` |
| `CX_AUTH_TOKEN` | 访问令牌；非空即进入服务器部署模式，API 需携带令牌（仅 Go） | 未设置 |
| `CX_ALLOW_NO_TOKEN` | 显式无登录公开部署豁免（`1` / `true` / `yes` / `y`）；仅在「非回环监听 + 未设令牌」时生效，启动向 stderr 打风险警告（仅 Go） | 关 |
| `CX_ALLOWED_HOSTS` | Host 头白名单（逗号分隔，支持 `*`）；空 = 仅本机回环（仅 Go） | 空 |
| `CX_DWG_CONVERTER_CMD` | 外部 DWG 转换器命令模板（需含 `{input}` `{output}`）；未配置时自动探测 PATH 中的 `dwg2dxf`（仅 Go） | 自动探测 |
| `CX_DATA_DIR` | 本地数据目录 | 可执行文件同级 `.openshapebridge/` |
| `CX_MAX_STL_TRIANGLES` | STL 三角面上限 | `4000000`（Node 回退版 `300000`） |
| `CX_RETENTION_HOURS` | 数据保留小时数 | `24` |
| `CX_CONVERT_TIMEOUT_MS` | 单任务转换超时（毫秒），到时强制终止子进程 | `180000` |
| `CX_BRIDGE_TIMEOUT_MS` | 桥接任务超时（毫秒） | `300000` |
| `CX_COPLANAR_MERGE` | 设为 `0` 时关闭共面三角面合并（仅 Go） | 开启 |
| `CX_COPLANAR_COS` / `CX_COPLANAR_DIST_RATIO` | 共面判定：法向余弦阈值与顶点平面距离 / 包围盒对角线（仅 Go） | `0.9999995` / `1e-6` |
| `CX_BRIDGE_CMD` | 自定义桥接命令模板，必须含 `{input}` `{output}` | 未配置 |
| `CX_CROSSMANAGER_CMD` | DATKIT CrossManager Advanced CLI 路径；不设则在 PATH 中查找 | 未配置 |
| `CX_CROSSMANAGER_CONFIG` / `CX_CROSSMANAGER_SCHEMA` | CrossManager 的 `dtkConfig.dtk` 与 schema 目录 | exe 同目录 |
| `CX_BRIDGE_PRT_FORMAT` | `.prt` 的来源：`CREO` 或 `UNIGRAPHICS` | `CREO` |
| `CX_BRIDGE_TMP` | 桥接临时工作目录的父目录 | 系统临时目录 |
| `CX_7ZA_CMD` | 7-Zip `7za.exe` 路径，解 RAR / 7Z 用（仅 Go；ZIP 不需要） | 自动查找 |
| `CX_CERT_FILE` | 认证登记 JSON 的替代路径（仅 Go） | `compliance/certificate.json` |
| `CX_OPEN` | 设为 `1` 时启动后自动打开浏览器（仅 Node 版） | 关 |
| `CX_DEBUG` | 设为非空值时在控制台输出 API 与引擎子进程的调试日志（仅 Node 版） | 关 |

桥接引擎的详细配置方法见 [`docs/bridge-engine.md`](docs/bridge-engine.md)。

---

## 4. 工作原理

```text
浏览器（src/）                      本机服务（go-backend/）                 转换子进程（同一 exe --worker）
─────────────                      ───────────────────────                 ────────────────────────────
Workbench ──► api.ts ──► HTTP ──► │ 安全中间件（Host 白名单 + CSP）│
                  │               │ Manager：串行队列 / 历史 / 清理 │ ──exec──► engine/worker.go
AppContext ◄──SSE── /api/events ◄─│ SSE 广播                      │           ├─ STL/OBJ/PLY/GLB/GLTF ──► 网格读取 ──► 自研 B-Rep 写出器 + 共面合并
                                  └──────────────────────────────┘           ├─ IFC ──► IfcOpenShell 精确内核 / 轻量回退
                                                                             ├─ IGES/STEP ──► CGO ──► OpenCascade DLL
                                                                             ├─ 原生 CAD ──► 本机桥接命令
                                                                             └─ 非 STP 输出 ──► 中间 STEP ──► OCCT 转写
```

三个关键设计：

- **每个任务是一个独立子进程**：引擎崩溃、死循环或吃光内存只影响这一个任务；超时直接 kill；主服务与队列不受波及。
- **所有输出都先经过 STEP**：「输入 → STEP」与「STEP → 目标格式」拆成两段，新增输出格式只需写后半段。
- **前端内嵌进 Go 二进制**：双击 exe 就能用，不需要 Node、不需要先构建前端。

完整的模块依赖、数据流与设计取舍见 [`docs/project-structure.md`](docs/project-structure.md)。

---

## 5. 目录结构

```text
├── go-backend/             Go 后端（默认）：纯 Go 单二进制 + CGO OpenCascade + openNURBS
│   ├── cmd/openshapebridge/      主入口：默认启动 HTTP 服务，--worker / --preview 进入子进程模式
│   ├── internal/engine/    STL/OBJ/PLY/GLB/GLTF 网格读取与网格→STEP、焊点与边拓扑、共面三角面合并、流式 STEP 写出、STEP 校验、单位换算、IGES/STEP/3DM/IFC（CGO / IfcOpenShell）、预览三角化、桥接
│   ├── internal/server/    路由、Host 白名单与 CSP、流式上传、串行队列、SSE、历史与清理、压缩包、预览接口
│   ├── third_party/opennurbs/     openNURBS MinGW 兼容头（源码与静态库由构建脚本在本机生成）
│   └── dist/               产物：OpenShapeBridge.exe + OpenCascade 运行库 DLL
├── server/                 旧 Node.js 后端（可回退，npm run start:node；不支持本机几何预览）
├── src/                    React + TypeScript 前端（pages / components / lib / state；含 /viewer 查看器）
├── compliance/
│   └── certificate.json    认证状态数据源（当前为未认证）
├── docs/                   全部文档，入口是 docs/README.md
├── public/samples/         内置示例（齿轮 STL、方块 IGES）
├── tests/                  Node 版引擎与 API 单元测试 + 固定样本
├── scripts/                构建 / 启动 / 测试 / 验收脚本
├── screenshots/            端到端测试产生的界面截图
├── licenses/               第三方依赖许可证全文
└── 需求文档.md             产品需求文档（代码注释中的 §x.y 引用指向它）
```

每个文件与目录的功能、依赖关系、扩展点，见 [`docs/project-structure.md`](docs/project-structure.md)。

---

## 6. 主要 API

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/health` | 健康检查 |
| `GET /api/capabilities` | 格式矩阵、限制、引擎与桥接状态 |
| `POST /api/files?name=` | 流式上传单个文件（≤200 MB），返回文件记录与 SHA-256 |
| `POST /api/archive?name=` | 导入 ZIP / RAR / 7Z 压缩包并逐项校验 |
| `DELETE /api/files/:id` | 移除尚未转换的上传暂存文件 |
| `GET /api/raw/:id` | 读取上传的原始字节，供浏览器直读格式渲染 |
| `GET /api/preview?fileId=` | 本机解码并输出预览网格（STL）或 DXF 图纸，失败时返回明确错误码 |
| `POST /api/convert` | 提交文件 ID 列表与 `unit`，创建串行转换任务 |
| `GET /api/jobs` / `GET /api/jobs/:id` | 查询任务与历史 |
| `POST /api/jobs/:id/cancel` / `/api/jobs/cancel-all` | 取消单个任务或整个批次 |
| `GET /api/jobs/:id/download` | 下载 STEP（`model/step`，RFC 5987 文件名） |
| `POST /api/jobs/:id/reveal` | 在系统文件管理器中定位输出文件 |
| `GET /api/events` | SSE 实时进度与队列事件 |
| `GET /api/stats` | 任务统计（总数 / 已完成 / 失败）、实时队列状态与本地数据概览 |
| `GET /api/security/posture` | 运行时安全姿态、证书状态与本地数据概览 |
| `POST /api/maintenance/clear` | 一键彻底清除本机输入、输出、临时文件与历史 |
| `POST /api/split` | 提交装配体拆分任务（`{fileId}`，≤ 150 MB，STEP / 3MF / OBJ / STL） |
| `GET /api/split/:id` | 查询拆分进度、阶段说明与零件文件列表 |
| `POST /api/split/:id/cancel` | 取消排队中或执行中的拆分任务 |
| `GET /api/split/:id/parts/:partId/download` | 下载单个零件文件（`.stp` / `.stl`） |
| `GET /api/split/:id/parts/:partId/preview` | 逐件预览：统一返回二进制 STL（STEP 零件按需三角化） |
| `GET /api/split/:id/assembly` | 获取整体联动网格（`OSBPART1` 二进制：按零件分组的三角面，供多零件画布渲染与选中/爆炸/显隐联动；不含整体网格的旧任务返回明确错误码） |
| `POST /api/print-risk` | 提交打印风险分析任务（`{fileId}`，≤ 100 MB，STEP / STL / 3MF / OBJ） |
| `GET /api/print-risk` | 最近分析记录列表（文件有效期内可随时重新查看结果与报告） |
| `GET /api/print-risk/:id` | 查询分析进度、壁厚摘要、风险分布与薄壁区域明细 |
| `POST /api/print-risk/:id/cancel` | 取消排队或执行中的分析任务 |
| `GET /api/print-risk/:id/mesh` | 获取风险着色网格（`OSBRISK1` 二进制：面片坐标 + 低/中/高风险等级） |
| `GET /api/print-risk/:id/report` | 一键生成自包含 HTML 分析报告（含薄壁检测结果，可下载 / 打印为 PDF） |
| `POST /api/print-risk/:id/thin-wall` | 保存薄壁区间设置（三档边界/颜色与面积阈值），基于壁厚快照重算薄壁检测结果并写回任务结果 |
| `POST /api/cnc-analysis` | 提交 CNC 制造分析任务（`{fileId}`，≤ 150 MB，仅 STEP / STP 单零件，装配体返回 `E_CNC_ASSEMBLY_UNSUPPORTED`） |
| `GET /api/cnc-analysis` | 最近分析记录列表（文件有效期内可随时查看） |
| `GET /api/cnc-analysis/:id` | 查询分析进度、检查摘要、问题清单与修改建议 |
| `POST /api/cnc-analysis/:id/cancel` | 取消排队或执行中的分析任务 |
| `GET /api/cnc-analysis/:id/mesh` | 获取问题位置着色网格（`OSBRISK1` 二进制：0 正常 / 1 中风险 / 2 高风险） |
| `GET /api/cnc-analysis/:id/report` | 一键生成自包含 HTML CNC 制造分析报告（可下载 / 打印为 PDF） |
| `GET /api/work-records` | 聚合格式转换 / 装配体拆分 / 打印风险 / CNC 四类任务记录，按创建时间倒序返回（仅 Go；Node 回退版返回 501） |

---

## 7. 隐私与认证说明

- **不上传、不遥测、无外链**（本地模式）：严格 CSP（`default-src 'self'`、`connect-src 'self'`）、Host 白名单防 DNS 重绑定、无 CORS、内置引擎全程离线。**服务器部署模式**（Docker / 公网，见 [`docs/docker-deployment.md`](docs/docker-deployment.md)）下需解码的文件只上传到你自己部署的服务器，界面文案如实切换，其余承诺（零遥测、零第三方外链、按保留期清理）不变。非回环监听时有三种明确姿态：默认必须设 `CX_AUTH_TOKEN` 才允许启动；也可显式设 `CX_ALLOW_NO_TOKEN=1` 开放无登录上传（启动时打印风险警告）；不存在静默裸奔路径。
- **ISO/IEC 27001 & 27701**：软件按这两个标准的管理与技术控制域设计并完成自评，但**认证必须由认可的第三方认证机构对运营组织审核后签发**。当前版本**尚未取得证书**，`compliance/certificate.json` 中 `status` 为 `not_certified`，界面如实显示「待认证机构签发」，不展示虚构证书编号。详见 [`SECURITY.md`](SECURITY.md) 与 [`docs/compliance-self-assessment.md`](docs/compliance-self-assessment.md)。

---

## 8. 测试

```bash
npm run test:go   # Go 版：引擎单测 + HTTP 接口回归（子进程转换、上传限额、取消、压缩包、桥接、临时文件清理）
npm test          # Node 版：25 项引擎与 API 测试（回退对照用）
npm run e2e       # 浏览器端到端测试（默认拉起 Go 版；E2E_SERVER=node 切回 Node 版）
npm run acceptance # 代表性样本验收（生成 docs/acceptance-results.json）
```

端到端测试覆盖：首屏渲染、单位策略与网格型 STEP 告知、适用模型说明、STL 转换与三维预览、STEP 下载、IGES 转换、ZIP 打包与导入、>200 MB 拦截、大文件确认弹窗、桥接引擎提示、继续转换、任务工作记录、认证状态诚实展示、彻底清除、查看器 3D 直读与 2D 图纸渲染及限额拦截、窄屏布局与控制台报错。

> `test:go` 需要 `go-backend/dist/OpenShapeBridge.exe` 已编译（接口测试用它做子进程）；没有 exe 时会静默跳过 `internal/server` 的测试，所以先 `npm run build:go`。

---

## 9. 开源许可证与文档

- 项目自身采用 **Apache License 2.0**（`LICENSE`、`NOTICE`）。
- 第三方依赖清单、许可证文本与 OCCT 的 LGPL 2.1 + Open CASCADE Exception 声明见 `docs/third-party-notices.md` 与 `licenses/`。
- **关于本项目**（一页纸总览：定位、能力、架构、部署、许可与边界）：[`docs/about.md`](docs/about.md)；**对外简介与推广文案**：[`docs/promotion-copy.md`](docs/promotion-copy.md)。
- **全部文档的索引与按角色的阅读路线**：[`docs/README.md`](docs/README.md)。
- **英文 / 中文双语版 README**（同等的 11 个章节，供非中文读者使用）：[`README.bilingual.md`](README.bilingual.md)。
- 项目结构说明（每个文件的作用、依赖关系、扩展点）：[`docs/project-structure.md`](docs/project-structure.md)。
- Go 版后端与 OpenCascade 运行库的说明见 `docs/go-backend.md`。
- 格式兼容矩阵：`docs/format-matrix.md`；测试基线与代表性样本验收报告：`docs/test-baseline.md`（原始数据 `docs/acceptance-results.json`）；合规自评：`docs/compliance-self-assessment.md`。

---

## 10. 常见问题

**转出来的 STEP 在 CAD 里是一堆三角面，不能改尺寸？**
这是预期行为。STL 只保存三角网格，不含原始 CAD 的曲面、约束与特征历史。本软件做的是把网格封装为 B-Rep 实体（相邻共面三角形会合并成一个面），不是从网格重建参数化模型。需要可编辑特征请回到原始 CAD 文件。

**STL 导入后尺寸不对？**
STL 不携带单位。请在模型格式转换顶部选择「STL 源坐标单位」（默认毫米）；输出统一为毫米并按比例换算。若源文件是英寸，选英寸后坐标会放大 25.4 倍。

**为什么 SLDPRT / X_T 转不了？**
这些是商业 CAD 的专有格式，开源内核无法解码。需要你在本机接入拥有合法授权的转换引擎（如 DATKIT CrossManager Advanced），方法见 [`docs/bridge-engine.md`](docs/bridge-engine.md)。本软件不捆绑也不破解任何商业内核，未接入时会明确报错而不是生成假文件。

**转出的 STEP 提示「曲面壳体」而不是「实体」？**
源网格有开放边（破洞）、非流形边或法向不一致的面，无法构成封闭实体。软件如实输出壳体并给出提示。请在建模软件中修补网格后重试。

**文件超过 200 MB 怎么办？**
这是为保证本机稳定设定的硬上限。请先在建模软件中减面（Decimate）或拆分模型。三角面上限可在环境变量 `CX_MAX_STL_TRIANGLES` 中调整，但更大的模型可能耗尽内存。

**点「重试」后提示「找不到对应的上传文件」？**
服务重启或超过 24 小时保留期后，服务端的暂存副本已被清理。现在重试会自动用内存中的源文件重新上传；如果页面已刷新（源文件不在内存了），请重新拖入文件。

**任务卡在「转换中」很久？**
单任务默认 180 秒超时（桥接 300 秒），到时子进程会被强制终止并标为失败，队列继续处理下一个。大模型可在环境变量 `CX_CONVERT_TIMEOUT_MS` 中放宽。

**怎么彻底删除留在本机的文件？**
「隐私与安全」页 → 「一键彻底清除」，立即删除全部输入副本、输出、临时文件与任务工作记录。不操作的话，成功任务的输入在完成时即删除，其余文件 24 小时后自动清理。

**能部署到服务器给团队用吗？**
可以。本地运行默认只监听 `127.0.0.1`；需要团队共享时可用 Docker Compose 部署（`CX_HOST=0.0.0.0`），推荐配合 `CX_AUTH_TOKEN` 令牌认证与 HTTPS 反代；刻意完全公开的部署需显式设置 `CX_ALLOW_NO_TOKEN=1`，启动时会有风险警告。无令牌且无豁免时服务拒绝以非回环地址启动。详见 [`docs/docker-deployment.md`](docs/docker-deployment.md)。

---

## 11. 已知限制

1. STL 转出的 STEP 是**平面片 B-Rep**：相邻且共面的三角面会合并为多边形 `ADVANCED_FACE`，边界边与顶点仍逐条保留以维持 `CLOSED_SHELL` 拓扑；几何与网格一致，但不还原原始参数化 NURBS 曲面；封闭网格输出 `MANIFOLD_SOLID_BREP` 实体，开放网格输出开放曲面壳体并给出质量提示。
2. SLDPRT、SLDASM、PRT、X_T、JT、SAT 依赖用户自备合法授权的本机转换引擎；3DM 已内置 openNURBS 解码器；装配层级与参数特征是否保留取决于所用引擎。
3. 200 MB 体积上限与 4,000,000 面限制是为了保证本机稳定；共面合并后 STEP 体积与写出耗时显著下降（实测 342,250 面 STL 由 246.9 MB / 12.8 s 降至 68.3 MB / 4.4 s，仍可被 OpenCascade 回读为同面数实体），但曲面密集或高度细碎的模型收益有限，更大的模型建议先做网格简化或分件处理。
4. 目标 CAD 软件交叉兼容验收与 ISO/IEC 认证均待组织确认，当前不宣称已通过相关验收或认证。
5. 本项目不提供、不促成任何商业软件的破解或授权绕过。
