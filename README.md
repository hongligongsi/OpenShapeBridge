# OpenShapeBridge · 本地三维模型格式转换工具

一个**本地优先、无上传**的 STL / CAD 三维模型转换软件，默认输出 STEP（AP214），也可在工作台选择 IGES、STL、WRL、DXF 等格式。解析、拓扑重建、写出与预览全部在运行它的电脑上完成，模型文件不会离开本机。

界面遵循 Apple Design 原则：暖白底色、克制的蓝色点缀、清晰的层级与即时反馈，兼顾桌面与窄屏操作。

---

## 1. 已支持的输入格式

| 输入格式 | 扩展名 | 引擎 | 默认输出 | 说明 |
| --- | --- | --- | --- | --- |
| STL | `.stl` | 内置流式网格转 B-Rep 引擎 | `.stp` (STEP AP214) | 支持二进制与 ASCII；自动焊点、重建边拓扑、共面三角面合并、判定封闭流形 |
| IGES / IGS | `.igs`, `.iges` | OpenCascade 7.9（CGO 直连本机动态库） | `.stp` (STEP AP214) | 离线读取 IGES 并写回 STEP，无需 Node / WASM |
| STEP / STP | `.step`, `.stp` | OpenCascade 7.9（CGO 直连本机动态库） | `.stp` (STEP AP214) | 读取后按 AP214 规范化重写，几何不变，顺带校验结构 |
| SLDPRT / SLDASM | `.sldprt`, `.sldasm` | 本机桥接引擎 | `.stp` | 需已授权的 CrossManager Advanced 或自定义命令 |
| PRT | `.prt` | 本机桥接引擎 | `.stp` | 可用 `CX_BRIDGE_PRT_FORMAT` 指定 `CREO` 或 `UNIGRAPHICS` |
| X_T | `.x_t` | 本机桥接引擎 | `.stp` | Parasolid 模型 |
| JT | `.jt` | 本机桥接引擎 | `.stp` | JT 轻量化模型 |
| SAT | `.sat` | 本机桥接引擎 | `.stp` | ACIS 实体模型 |
| 3DM | `.3dm` | 本机桥接引擎 | `.stp` | Rhino 3DM 模型（桥接引擎需支持 Rhino） |

> **关于原生 CAD 格式**：本软件不捆绑、不破解任何商业 CAD 内核。未接入桥接引擎时，这些文件会明确报 `E_BRIDGE_REQUIRED` 并提供接入指引，绝不伪造转换结果。接入方法见 [`docs/bridge-engine.md`](docs/bridge-engine.md)。

### 可选输出格式（工作台「选择输出格式」）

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
| 单文件上限 | **100 MB** | 前端预检 + 服务端流式字节计数双重拦截，超限返回 `413 E_FILE_TOO_LARGE` |
| 大文件提醒 | **≥ 20 MB** | 转换前弹出确认框，明确提示「文件越大、三角面越多，解析、焊点、重建边拓扑与写出 STEP 的耗时越长」 |
| STL 三角面上限 | 2,000,000 面 | 与 100 MB 体积上限对齐（100 MB 二进制 STL 约 2,097,152 面）；可用 `CX_MAX_STL_TRIANGLES` 调整 |
| 单批文件数 | 24 个 | 避免浏览器与任务队列过载 |
| 压缩包导入 | ZIP / RAR / 7Z，包内 ≤ 50 文件 | 拒绝加密、嵌套压缩包、路径穿越与不支持格式，逐项反馈 |
| STL 坐标单位 | 默认毫米，可选 cm / m / in | 界面明示默认单位，输出 STEP 统一为毫米并按系数换算坐标 |
| 任务取消 | 单个任务 / 整个批次 | 取消排队中或转换中任务，已完成结果保留 |
| 单任务超时 | 180 秒（桥接 300 秒） | 超时强制终止独立子进程，不波及其他任务 |
| 本地数据保留 | 24 小时 | 到期自动清除输入副本、输出与临时文件；可随时「一键彻底清除」 |

**稳定不中断策略**（吸收批量转换防卡死原则）：严格串行队列 → 每个任务独立子进程 → 超时强杀 → 损坏文件隔离并继续下一个 → 纯英文短路径临时目录 → 历史持久化到 `history.json` → 转换成功即删除输入副本 → 失败 / 取消的任务即时清理中间文件，残留临时文件同样按保留期过期清除。

**批量收尾**：列表逐项显示等待 / 转换 / 成功 / 失败 / 已取消，并汇总各类数量；提供「重试失败项」（暂存副本已被清理的会自动重新上传源文件）、「输出目录」（在系统文件管理器中定位输出）与「打包下载 ZIP」。已取消的单个任务也可重试。

---

## 3. 快速开始

**默认后端是纯 Go 单二进制**（`go-backend/dist/OpenShapeBridge.exe`）：转换引擎、HTTP 服务、串行队列与 SSE 全部在同一个可执行文件里，前端页面已内嵌其中；运行期只需同目录的 OpenCascade 运行库 DLL，**不再需要 Node.js**。旧的 Node 版后端仍保留在 `server/`，可随时回退。

要求：Node.js 18+（推荐 22）仅用于前端构建与测试脚本；运行 Go 版只需现有的 `dist/`。

```bash
npm install
npm run build      # 构建前端（tsc --noEmit && vite build）
npm run build:go   # 同步前端进 webdist 并编译 Go 二进制（详见下）
npm start          # 启动 Go 版，访问 http://127.0.0.1:5178
```

也可以直接双击或运行 `go-backend/dist/OpenShapeBridge.exe`；`npm run start:node` 可切回旧 Node 后端对照。

编译 Go 版的工具链（仅首次需要）：Go 1.22+、MinGW-w64 (UCRT) 的 `g++`，以及 OpenCascade 7.9 开发包（MSYS2 `mingw-w64-ucrt-x86_64-opencascade`）：`include/opencascade` 头文件与 `lib/libTK*.dll.a` 导入库。路径可用 `GO_EXE`、`OCCT_ROOT`、`MINGW_BIN` 覆盖，详见 `go-backend/README.md` 与 `scripts/build-go.ps1`。

开发模式（Node 后端 + Vite 热更新，便于改前端）：

```bash
npm run dev
```

服务仅绑定 `127.0.0.1`；若端口被占用会自动顺延。可用环境变量：

| 变量 | 说明 |
| --- | --- |
| `PORT` | 端口，默认 `5178` |
| `CX_DATA_DIR` | 本地数据目录，默认项目内 `.openshapebridge/` |
| `CX_MAX_STL_TRIANGLES` | STL 三角面上限，默认 `2000000` |
| `CX_COPLANAR_MERGE` | 设为 `0` 时关闭共面三角面合并（默认开启） |
| `CX_COPLANAR_COS` / `CX_COPLANAR_DIST_RATIO` | 共面判定法向余弦阈值（默认 `0.9999995`）与顶点平面距离容差占包围盒对角线比例（默认 `1e-6`） |
| `CX_RETENTION_HOURS` | 数据保留小时数，默认 `24` |
| `CX_OPEN` | 设为 `1` 时启动后自动打开浏览器 |
| `CX_BRIDGE_CMD` / `CX_CROSSMANAGER_CMD` | 原生 CAD 桥接引擎，见桥接指南 |

---

## 4. 目录结构

```text
├── go-backend/             Go 后端（默认）：纯 Go 单二进制 + CGO OpenCascade
│   ├── cmd/openshapebridge/      主入口：默认启动 HTTP 服务，--worker 进入单任务子进程模式
│   ├── internal/engine/    STL 解析、焊点与边拓扑、共面三角面合并、流式 STEP 写出、STEP 校验、单位换算、IGES（CGO）、压缩包、桥接
│   ├── internal/server/    路由、Host 白名单与 CSP、流式上传、串行队列、SSE、历史与清理
│   └── dist/               产物：OpenShapeBridge.exe + OpenCascade 运行库 DLL
├── server/                 旧 Node.js 后端（可回退，npm run start:node）
├── src/                    React + TypeScript 前端
├── compliance/
│   └── certificate.json    认证状态数据源（当前为未认证）
├── docs/                   桥接指南与合规自评
├── public/samples/         内置示例（齿轮 STL、方块 IGES）
├── tests/                  引擎与 API 单元测试
├── scripts/e2e.mjs         浏览器端到端测试与截图
└── screenshots/            端到端测试产生的界面截图
```

---

## 5. 主要 API

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/health` | 健康检查 |
| `GET /api/capabilities` | 格式矩阵、限制、引擎与桥接状态 |
| `POST /api/files?name=` | 流式上传单个文件（≤100 MB），返回文件记录与 SHA-256 |
| `POST /api/archive?name=` | 导入 ZIP / RAR / 7Z 压缩包并逐项校验 |
| `DELETE /api/files/:id` | 移除尚未转换的上传暂存文件 |
| `POST /api/convert` | 提交文件 ID 列表与 `unit`，创建串行转换任务 |
| `GET /api/jobs` / `GET /api/jobs/:id` | 查询任务与历史 |
| `POST /api/jobs/:id/cancel` / `/api/jobs/cancel-all` | 取消单个任务或整个批次 |
| `GET /api/jobs/:id/download` | 下载 STEP（`model/step`，RFC 5987 文件名） |
| `POST /api/jobs/:id/reveal` | 在系统文件管理器中定位输出文件 |
| `GET /api/events` | SSE 实时进度与队列事件 |
| `GET /api/stats` | 任务统计（总数 / 已完成 / 失败）、实时队列状态与本地数据概览 |
| `GET /api/security/posture` | 运行时安全姿态、证书状态与本地数据概览 |
| `POST /api/maintenance/clear` | 一键彻底清除本机输入、输出、临时文件与历史 |

---

## 6. 隐私与认证说明

- **不上传、不遥测、无外链**：严格 CSP（`default-src 'self'`、`connect-src 'self'`）、Host 白名单防 DNS 重绑定、无 CORS、内置引擎全程离线。
- **ISO/IEC 27001 & 27701**：软件按这两个标准的管理与技术控制域设计并完成自评，但**认证必须由认可的第三方认证机构对运营组织审核后签发**。当前版本**尚未取得证书**，`compliance/certificate.json` 中 `status` 为 `not_certified`，界面如实显示「待认证机构签发」，不展示虚构证书编号。详见 [`SECURITY.md`](SECURITY.md) 与 [`docs/compliance-self-assessment.md`](docs/compliance-self-assessment.md)。

---

## 7. 测试

```bash
npm run test:go   # Go 版：引擎单测 + HTTP 接口回归（子进程转换、上传限额、取消、压缩包、桥接、临时文件清理）
npm test          # Node 版：24 项引擎与 API 测试（回退对照用）
npm run e2e       # 浏览器端到端测试（默认拉起 Go 版；E2E_SERVER=node 切回 Node 版）
npm run acceptance # 代表性样本验收（生成 docs/acceptance-results.json）
```

端到端测试覆盖：首屏渲染、单位策略与网格型 STEP 告知、适用模型说明、STL 转换与三维预览、STEP 下载、IGES 转换、ZIP 打包与导入、>100 MB 拦截、大文件确认弹窗、桥接引擎提示、继续转换、转换记录、认证状态诚实展示、彻底清除、窄屏布局与控制台报错。

---

## 8. 开源许可证与文档

- 项目自身采用 **Apache License 2.0**（`LICENSE`、`NOTICE`）。
- 第三方依赖清单、许可证文本与 OCCT 的 LGPL 2.1 + Open CASCADE Exception 声明见 `docs/third-party-notices.md` 与 `licenses/`。
- Go 版后端与 OpenCascade 运行库的说明见 `docs/go-backend.md`。
- 格式兼容矩阵：`docs/format-matrix.md`；测试基线与代表性样本验收报告：`docs/test-baseline.md`（原始数据 `docs/acceptance-results.json`）；合规自评：`docs/compliance-self-assessment.md`。

---

## 9. 已知限制

1. STL 转出的 STEP 是**平面片 B-Rep**：相邻且共面的三角面会合并为多边形 `ADVANCED_FACE`，边界边与顶点仍逐条保留以维持 `CLOSED_SHELL` 拓扑；几何与网格一致，但不还原原始参数化 NURBS 曲面；封闭网格输出 `MANIFOLD_SOLID_BREP` 实体，开放网格输出开放曲面壳体并给出质量提示。
2. 原生 CAD 格式（SLDPRT、SLDASM、PRT、X_T、JT、SAT、3DM）依赖用户自备合法授权的本机转换引擎；装配层级与参数特征是否保留取决于该引擎。
3. 100 MB 体积上限与 2,000,000 面限制是为了保证本机稳定；共面合并后 STEP 体积与写出耗时显著下降（实测 342,250 面 STL 由 246.9 MB / 12.8 s 降至 68.3 MB / 4.4 s，仍可被 OpenCascade 回读为同面数实体），但曲面密集或高度细碎的模型收益有限，更大的模型建议先做网格简化或分件处理。
4. 目标 CAD 软件交叉兼容验收与 ISO/IEC 认证均待组织确认，当前不宣称已通过相关验收或认证。
5. 本项目不提供、不促成任何商业软件的破解或授权绕过。
