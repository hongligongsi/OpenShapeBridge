# OpenShapeBridge 项目结构说明

> **本文回答的问题**：这个项目里每个文件和文件夹是干什么的、谁依赖谁、改东西该动哪里、哪些能碰哪些不能碰。
> **适合谁读**：第一次接手本项目的新开发者；需要快速定位某个功能的维护者；准备做格式扩展或架构调整的贡献者。
> **维护约定**：新增 / 删除 / 移动文件时，请同步更新本文对应条目；`docs/README.md` 是全部文档的索引入口。

---

## 目录

1. [整体结构概览](#1-整体结构概览)
2. [根目录文件](#2-根目录文件)
3. [前端源码 `src/`](#3-前端源码-src)
4. [Go 后端 `go-backend/`（默认实现）](#4-go-后端-go-backend默认实现)
5. [Node.js 后端 `server/`（回退对照）](#5-nodejs-后端-server回退对照)
6. [测试与脚本 `tests/` `scripts/` `screenshots/`](#6-测试与脚本-tests-scripts-screenshots)
7. [文档与合规 `docs/` `compliance/` `licenses/`](#7-文档与合规-docs-compliance-licenses)
8. [静态资源与构建产物](#8-静态资源与构建产物)
9. [本地数据与忽略目录](#9-本地数据与忽略目录)
10. [核心模块与依赖关系](#10-核心模块与依赖关系)
11. [可自定义配置项汇总](#11-可自定义配置项汇总)
12. [设计逻辑与注意事项](#12-设计逻辑与注意事项)
13. [常见任务导航](#13-常见任务导航)

**类别标注约定**（下文表格与目录树中反复出现）：

| 标注 | 含义 | 改动频率 | 改动时需要 |
| --- | --- | --- | --- |
| **核心** | 业务逻辑所在，决定转换结果与用户体验 | 高 | 跑对应测试 + 端到端验证 |
| **配置** | 可由用户或部署者自定义，不改代码即可调整 | 中 | 重启服务生效 |
| **依赖** | 第三方库、运行时或外部工具 | 低（随版本升级） | 核对许可证与兼容性 |
| **契约** | 前后端之间的接口定义，两侧必须同步 | 中 | 同时改前端 `types.ts` 与后端 |
| **产物** | 构建生成，不入库，可随时删除重建 | — | 重新构建 |
| **文档** | 说明性材料 | 随功能变化 | 与代码同步 |
| **测试** | 测试代码与样本 | 随功能变化 | — |
| **脚本** | 构建、启动、验收的自动化入口 | 低 | — |
| **合规** | 许可证与认证声明，有法律意义 | 极低 | 法务复核 |

---

## 1. 整体结构概览

### 1.1 一句话定位

OpenShapeBridge 是一个**本地优先、零上传**的三维模型格式转换工具：浏览器里的 React 页面 ↔ 本机回环地址上的 HTTP 服务 ↔ 独立子进程里的转换引擎。所有模型文件只在运行它的那台电脑上流转。

### 1.2 目录树（带类别标注）

```text
OpenShapeBridge/
├── src/                          【核心】React + TypeScript 前端源码
│   ├── components/               可复用 UI 组件（徽标、弹窗、预览、格式选择器…）
│   ├── lib/                      纯函数工具：API 封装、格式化、ZIP 打包
│   ├── pages/                    三个路由页面：模型格式转换 / 任务工作记录 / 隐私与安全
│   ├── state/                    全局状态（AppContext）：能力表、任务列表、SSE、通知
│   ├── App.tsx                   应用外壳与路由表
│   ├── main.tsx                  ReactDOM 挂载入口
│   ├── styles.css                全局样式（Apple 风格设计令牌 + 全部页面样式）
│   └── types.ts                  【契约】前后端共享的数据结构定义
│
├── go-backend/                   【核心】Go 后端 —— 默认运行时（纯 Go 单二进制 + CGO OpenCascade）
│   ├── cmd/openshapebridge/      程序入口：HTTP 服务 / --worker 子进程 两种模式
│   ├── internal/
│   │   ├── config/               【配置】上限、端口、数据目录、环境变量解析
│   │   ├── engine/               转换引擎：STL 解析、STEP 写出、共面合并、OCCT 桥接、压缩包…
│   │   └── server/               HTTP 层：路由、安全头、上传、队列、SSE、历史持久化
│   │       └── webdist/          【产物·已入库】前端构建产物的内嵌副本（go:embed）
│   ├── go.mod                    Go 模块定义（无第三方 Go 依赖）
│   └── dist/                     【产物·不入库】可执行文件 + OpenCascade 运行库 DLL + 本地数据
│
├── server/                       Node.js 后端 —— 旧版实现，保留作回退与对照
│   ├── engine/                   转换引擎的 Node 实现（与 go-backend/internal/engine 对应）
│   │   └── vendor/               opencascade.js（WASM）及其许可证文件
│   └── *.mjs                     HTTP 层的 Node 实现（与 go-backend/internal/server 对应）
│
├── tests/                        【测试】Node 版的引擎与 API 单测 + 固定样本
│   └── fixtures/                 测试样本：mock 桥接脚本、IGES 样本、STEP 样本
├── scripts/                      【脚本】构建 / 启动 / 测试 / 验收的全部自动化入口
├── screenshots/                  端到端测试产出的界面截图（入库，供 README 与人工复核）
│
├── docs/                         【文档】全部说明文档（本文件所在目录）
├── compliance/                   【合规】认证状态登记（certificate.json）
├── licenses/                     【合规】第三方依赖的许可证全文
├── public/                       静态资源：favicon、内置示例模型（原样复制进 dist）
├── docker/                       Docker 镜像构建（Dockerfile 四阶段）与容器入口脚本
├── .github/workflows/            GitHub Actions：amd64/arm64 原生构建并发布 GHCR 多架构镜像
│
├── dist/                         【产物·不入库】Vite 构建输出（前端）
├── node_modules/                 【依赖·不入库】npm 依赖
├── .openshapebridge/             【产物·不入库】Node 版的本地数据目录（运行时生成）
├── .workbuddy/                   本地工具目录（不入库）
├── clean/                        npm 缓存副本（不入库）
│
├── package.json                  【配置】npm 脚本与依赖声明 —— 前端与 Node 版的入口
├── package-lock.json             npm 锁文件
├── tsconfig.json                 【配置】TypeScript 编译选项
├── vite.config.ts                【配置】Vite 开发服务器与构建选项
├── index.html                    Vite 的 HTML 入口模板
├── start-openshapebridge.bat     Windows 双击启动入口（纯 ASCII 包装）
├── README.md                     【文档】项目主页说明
├── SECURITY.md                   【文档】安全设计与隐私承诺
├── LICENSE                       【合规】Apache License 2.0 全文
├── NOTICE                        【合规】版权、第三方组件与商标声明
├── .gitignore                    忽略规则
└── 需求文档.md                   【文档】产品需求文档（PRD），功能编号 §x.y 在代码注释中被反复引用
```

### 1.3 三层架构速览

```text
┌──────────────────────────────────────────────────────────────────┐
│  浏览器（src/）                                                    │
│  Workbench ──► AppContext ──► api.ts ──► fetch / XHR / EventSource │
│                                               │                   │
│                          同源：http://127.0.0.1:5178/api/*         │
│                                               ▼                   │
├──────────────────────────────────────────────────────────────────┤
│  本机 HTTP 服务（go-backend/internal/server）                      │
│  安全中间件 → 路由 → Manager（串行队列 / 历史持久化）──► SSE 广播  │
│                                               │                   │
│                          exec 自身二进制 --worker（stdin → JSON）  │
│                                               ▼                   │
├──────────────────────────────────────────────────────────────────┤
│  转换引擎子进程（go-backend/internal/engine）                      │
│  STL → 自研 B-Rep 写出器    IGES / STEP → CGO → OpenCascade DLL    │
│  原生 CAD → 本机桥接命令     非 STP 输出 → 中间 STEP → OCCT 转写    │
│                                               │                   │
│                          stdout：progress / result JSON 行         │
└──────────────────────────────────────────────────────────────────┘
```

### 1.4 「我要改 X，该去哪里」速查

| 想要做的事 | 去哪里 | 必读 |
| --- | --- | --- |
| 改页面文案 / 布局 | `src/pages/*.tsx`、`src/components/*.tsx`、`src/styles.css` | §3 |
| 新增 / 调整一种输入或输出格式 | `go-backend/internal/engine/formats.go`（+ 同步 `server/formats.mjs`） | §10.3 |
| 改转换算法（STL → STEP） | `go-backend/internal/engine/stepwriter.go`、`coplanar.go`、`stl.go` | §4.2 |
| 调整文件大小 / 面数 / 保留期等上限 | `go-backend/internal/config/config.go`（+ 同步 `server/config.mjs`） | §11 |
| 改接口字段 | **三处同步**：`go-backend/internal/server/*.go` → `src/types.ts` → `server/*.mjs` | §10.2 |
| 改安全头 / Host 校验 | `go-backend/internal/server/app.go` 的 `Handler()`（+ `server/security.mjs`） | §4.3 |
| 接入真实 CAD 桥接引擎 | 不改代码：设环境变量 `CX_BRIDGE_CMD` 或 `CX_CROSSMANAGER_CMD` | `docs/bridge-engine.md` |
| 更新认证状态 | `compliance/certificate.json` | §7.2 |
| 加 / 改 npm 脚本 | `package.json` 的 `scripts` | §11.3 |

---

## 2. 根目录文件

| 文件 | 类别 | 功能 | 配置项 / 运行要求 |
| --- | --- | --- | --- |
| `package.json` | **配置** | 声明 npm 依赖与全部脚本入口（`dev` / `build` / `build:go` / `start` / `test` / `e2e` / `acceptance`…）。前端与 Node 版后端共用这一份。 | `"type": "module"` 使 `.js` 按 ESM 解析；Node ≥ 18（推荐 22） |
| `package-lock.json` | 依赖 | 锁定 npm 依赖的精确版本，保证可重复安装。 | 由 `npm install` 维护，不要手改 |
| `tsconfig.json` | **配置** | TypeScript 编译选项。`noEmit: true`——只做类型检查，实际编译交给 Vite（esbuild）。`strict: true`。 | `include: ["src"]` 只检查前端代码 |
| `vite.config.ts` | **配置** | Vite 开发服务器（5173，代理 `/api` → 5178）与构建选项（输出到 `dist/`，目标 es2022，不出 sourcemap）。 | 见 §11.3 |
| `index.html` | 核心 | Vite 的 HTML 模板：`<div id="root">` 挂载点 + 引用 `/src/main.tsx`。`lang="zh-CN"`、主题色、SEO 描述。 | — |
| `start-openshapebridge.bat` | 脚本 | Windows 用户的双击启动入口。**刻意只含 ASCII**（避免批处理的编码问题），全部逻辑转交给 `scripts/start-openshapebridge.ps1`。可带一个端口参数。 | 需要 PowerShell；否则提示直接运行 exe |
| `README.md` | **文档** | 项目主页：功能、格式矩阵、限制、快速开始、API、隐私说明、测试、已知限制。GitHub 仓库首页展示的就是它。 | — |
| `README.bilingual.md` | **文档** | 英文 / 中文双语版 README：先完整中文、再完整英文，顶部有语言切换锚点；11 个章节（概述、功能、快速开始、安装、使用、配置、API、项目结构、FAQ、贡献指南、许可证）两半一一对应。面向国际用户与对外发布，**改动需与 `README.md` 同步**。 | — |
| `SECURITY.md` | **文档** | 安全设计说明与隐私承诺：仅回环监听、CSP、Host 白名单、数据保留与清除策略、漏洞上报方式。 | — |
| `LICENSE` | **合规** | Apache License 2.0 全文。项目自身的许可证。 | — |
| `NOTICE` | **合规** | 版权声明、第三方组件（特别是 Open CASCADE Technology 的 LGPL 2.1 + Exception）声明、商标与认证声明。**有法律意义，改动需复核。** | — |
| `需求文档.md` | **文档** | 产品需求文档（PRD），v0.2。代码注释里大量 `§x.y` 引用（如 §4.3 不伪造百分比、§22.1 批量收尾）指的就是它。 | — |
| `.gitignore` | 配置 | 忽略规则。每条规则对应哪个目录见 §9.2。 | — |
| `.gitattributes` | 配置 | Git 属性，**只含 Linguist 标记、不含行尾设置**（行尾仍由 `core.autocrlf=true` 管理）。`go-backend/internal/server/webdist/**` 标为 `linguist-generated`（内嵌的前端构建产物），`server/engine/vendor/**` 标为 `linguist-vendored`（第三方代码与许可证）。作用：GitHub 语言统计不再依赖「自动猜测压缩文件」。GitHub 文档称被标记的文件在差异中默认隐藏，但实测 compare 页面并不隐藏（PR 视图未验证），不要依赖这一点。 | 新增被追踪的生成目录或第三方目录时同步加规则；不要给手写代码贴这两个标签 |

---

## 3. 前端源码 `src/`

**技术栈**：React 18 + TypeScript 5 + Vite 6 + react-router-dom 6 + three.js 0.170（仅预览）+ lucide-react（图标）。

**设计原则**：页面不硬编码任何格式或限额，全部从 `GET /api/capabilities` 读取；无外部资源、无内联脚本（严格 CSP）；中文界面。

### 3.1 入口与外壳

| 文件 | 类别 | 功能 |
| --- | --- | --- |
| `main.tsx` | 核心 | `createRoot` 挂载 `<App />` 到 `#root`，引入 `styles.css`。 |
| `App.tsx` | 核心 | 应用外壳：`<AppProvider>` 包裹 → 左侧 `<Sidebar>` + 右侧 `<Routes>`。三个路由：`/`（模型格式转换）、`/history`（任务工作记录）、`/privacy`（隐私与安全）。切换路由时回到顶部。能力表加载失败时显示可重试的错误页而不是白屏。 |
| `types.ts` | **契约** | 前后端共享的全部数据结构：`Capabilities`、`Job`、`FileRecord`、`JobResult`、`Posture`、`WorkbenchItem`、`RejectedFile`…。**改后端任何接口字段，必须同步改这里**，否则 `tsc --noEmit` 会报错——这正是它存在的意义。 |
| `styles.css` | 核心 | 全局样式，约 1300 行。定义了一组 CSS 变量作为设计令牌（暖白底色、克制蓝点缀），然后按页面 / 组件分区。响应式断点在文件末尾。 |

### 3.2 `state/` —— 全局状态

| 文件 | 类别 | 功能 |
| --- | --- | --- |
| `AppContext.tsx` | **核心** | 整个应用唯一的全局状态源。职责：① 首屏加载能力表、任务列表、隐私姿态；② 维护一条 `EventSource('/api/events')` 长连接，把 SSE 的 `hello / queue / job / reset` 四种事件分发到 `jobs` / `queue` / `resetToken`；③ 右下角 toast 通知队列 `notify()`；④ `clearAll()` 一键彻底清除。`connected` 标志断线时模型格式转换会显示「正在重新连接」横幅。 |

### 3.3 `pages/` —— 路由页面

| 文件 | 类别 | 功能 | 关键逻辑 |
| --- | --- | --- | --- |
| `Workbench.tsx` | **核心** | 模型格式转换（主页），最复杂的页面。流程：选文件 / 拖拽 / 文件夹 / 压缩包 → **本机校验**（格式、空文件、大小、重复、数量、STL 面数）→ 大文件确认 → 串行上传 → 创建任务 → SSE 驱动进度 → 预览 / 下载 / 定位 / 重试 / 取消 / 打包 ZIP。 | `resolveView()` 决定每行用哪份状态（SSE 的 job 优先于创建时的 snapshot）；`handleFiles()` 是校验总入口；`retryItem()` 有三条路径（直接重排 / 暂存丢失时自动重传 / 重新上传）；`collectDroppedFiles()` 递归展开拖入的文件夹（限 6 层） |
| `History.tsx` | 核心 | 任务工作记录页：全部任务的列表，按状态筛选、按文件名 / 格式搜索、重新下载、定位输出。数据全部来自 `AppContext.jobs`。 | 文案与按钮按每个任务**实际的输出格式**显示（同一列表可能混有 STP / IGES / STL） |
| `Privacy.tsx` | 核心 | 隐私与安全页：读取 `GET /api/security/posture`，展示运行时姿态（绑定地址、CSP、遥测）、策略上限、检查项、认证状态（如实显示「待认证机构签发」）、本地数据占用统计，以及带确认框的「一键彻底清除」。 | — |
| `Split.tsx` | **核心** | 装配体拆分页：点击或拖拽上传（≤ 150 MB）→ 创建拆分任务 → 轮询进度（画布预览整体装配体或整体网格）→ 零件列表逐件预览 / 下载。拆分完成后优先挂载 `AssemblyViewer`（`hasAssembly` 为真）；整体网格不可用时自动回退到 `ViewerStage` 整体 / 单件预览。 | `useAssembly` 决定画布模式；`selectedPartId` 由零件列表、结构树与画布点击共同驱动；`onUnavailable` 置位 `assemblyFailed` 触发回退 |
| `PrintRisk.tsx` | **核心** | 打印风险分析页：上传 → 分析 → 轮询 → 结果卡片（薄壁检测结果、薄壁区间设置、风险区域明细、HTML 报告）。分析完成后画布挂载 `PrintRiskViewer`；分析进行中先用 `ViewerStage` 预览原始模型；无结果时按 error / cancelled / 分析中区分空状态。 | `result.regions` 统一经 `const regions = result?.regions ?? []` 兜底（后端空切片返回 `[]`）；`thin.bandCounts?.[key] ?? 0` 兼容旧记录缺少字段 |
| `Viewer.tsx` | **核心** | 3D 模型 / 2D 图纸查看器页：点击或拖拽上传（含文件夹与 ZIP / RAR / 7Z 压缩包）→ 本机校验（格式、空文件、200 MB、去重、批量上限）→ 浏览器直读格式只留在内存，需本机解码的格式流式上传 → 按需拉取预览 → 懒加载 `ViewerStage`（约 600 KB 的 Three.js 与加载器只在打开本页时加载）。左侧「查看列表」可多文件切换，底部显示格式、大小、三角面 / 顶点 / 尺寸或图元 / 图层 / 范围统计。 | 选中项变化时用 `disposed` 标志丢弃过期结果；`resetToken` 变化（「一键彻底清除」）清空列表与画布；画布以 `withToolbar appVersion fileMeta={{ size, formatLabel }}` 挂载，启用单行胶囊浮动工具栏；三维可切线框 / 自动旋转 / 适配视图，二维仅适配视图 |

### 3.4 `components/` —— 可复用 UI 组件

| 文件 | 类别 | 功能 |
| --- | --- | --- |
| `Modal.tsx` | 核心 | 基础模态框：Portal 渲染到 `<body>`、Esc 关闭、背景滚动锁定、自动聚焦（`data-autofocus`）。破坏性确认框可关闭「点遮罩关闭」。 |
| `ConfirmDialog.tsx` | 核心 | 破坏性操作确认框（基于 Modal），默认聚焦「取消」。 |
| `BridgeGuideDialog.tsx` | 核心 | 原生 CAD 桥接引擎接入指引弹窗：如实说明 SLDPRT 等格式需要用户自备合法授权的转换引擎，给出两种接入方式（CrossManager Advanced CLI / 自定义命令）。 |
| `OutputFormatPicker.tsx` | 核心 | 「选择输出格式」卡片组：按后端返回的 `outputFormats` 渲染 9 种格式，内置的标「内置」、需桥接的标「桥接」并联动桥接指引。 |
| `PreviewSheet.tsx` | 核心 | Three.js 三维预览（只对 STL 输入）：读取浏览器内存中的源文件渲染，文件不离开浏览器。冷色摄影棚布光、Z-up → Y-up 旋转、OrbitControls。**约 500 KB，懒加载**（`React.lazy`），首屏不加载。 |
| `FormatBadge.tsx` | 核心 | 彩色格式徽标：每种格式一个固定颜色 + 规范简称（IGES 而不是 IGS）。 |
| `BrandMark.tsx` | 核心 | 品牌标记：左半三角网格、右半光滑实体的立方体 SVG。 |
| `MeshToSolidArt.tsx` | 核心 | 首屏主视觉：网格宝石 → 流动箭头 → 光滑方块。纯内联 SVG。 |
| `Sidebar.tsx` | 核心 | 左侧导航：模型格式转换 / 任务工作记录 / 隐私与安全 三个入口 + 「本机处理」信任提示。 |
| `ToastViewport.tsx` | 核心 | 右下角通知浮层，`aria-live` 保证读屏软件可读。 |
| `AssemblyViewer.tsx` | **核心** | 装配体联动画布（懒加载，约 51 KB）：解析 `OSBPART1` 为每零件 `BufferGeometry` 并逐件着色；20 项工具栏（回到原点 / 旋转 / 平移 / 测量 M / 模型属性 / 剖切 / 结构树 / 爆炸 NEW / 包围盒 OBB·AABB / 拖动 / 局部放大 / 自由上色 / 批注 NEW / 实时位置 / 坐标轴 / 基本信息 / 模型效果 / 显示·隐藏 / 截图 PNG / 全屏）+ 尾部「分享」（复制页面链接）与完整设置面板（背景色、模型颜色、语言、单位、测量小数位（2–5 位）、原点模式、缩放中心、功能菜单标准·精简、圆心距显示（d / dmin / dmax）、包围盒默认、预设材料、恢复默认，`localStorage` 持久化）。与零件列表双向联动：选中高亮并平滑聚焦、显隐/隔离、爆炸按质心方向散开、测量标注重绘。开启「拖动」时在工具栏下方显示拖动二级工具条：撤销（最多 50 步拖动 / 复位历史）/ 单个拖动（当前模式）/ 单个复位（复位选中零件）/ 全部复位；开启「批注」时显示批注二级条：说明文字输入框 + 撤销 / 清空 / 完成，点击模型放置编号标注（Sprite，编号按顺序生成、文字可空）。「模型效果」为单行胶囊弹层（`.av-effect-pill`）：撤销（恢复标准）+ 透明（glass 半透明）/ 轮廓线（特征边 `EdgesGeometry` 叠加线框）/ 线框模式（wire）/ 无阴影（flat：本体色转黑 + 自发光 = 本色，不受光照渐变影响）。 | 内部通过 `fetchSplitAssembly` 取整体网格；每件保留 `centerRaw / partRadius / centroid / volume / area`；`focusPart()` 按外接球 3.9 倍距离飞行；`flyTo()` 动画可被用户交互打断；控制器 `resetDrag(partId?)` / `undoDrag()` 操作 `userOffset` 并用偏移快照栈同步 `onDragState`；`setAnnotations(list)` 全量替换批注、`hooks.onAnnotatePoint` 回传模型表面点；爆炸 / 批注带 `badge: 'NEW'` 角标 |
| `PrintRiskViewer.tsx` | **核心** | 打印风险分析画布（懒加载）：解析 `OSBRISK1`（8B 魔数 + uint32 面数 + float32 坐标 + uint8 风险等级），按高 / 中 / 低三档拆为三个 Mesh 并写入 `vertexColors`；与 `AssemblyViewer` 共用 `viewer/` 外壳，提供回到原点、旋转、平移、色标图示、测量 M、模型属性、剖切、包围盒、结构树、局部放大、实时位置、坐标轴、基本信息、模型效果、显示/隐藏、截图、全屏与设置面板。色标图示显示三档面片数与薄壁区间 pcs；结构树按风险档逐档显隐；「显示/隐藏」一键只看中高风险。 | 颜色 `RISK_HEX` 与 `RISK_CSS` 保持一致；设置持久化键 `osb.printrisk.viewer.settings.v1`；`ViewerSettingsPanel` 传 `hideModelColor` 隐藏「模型颜色」（颜色由风险等级决定）；模型属性弹窗同装配体（`ViewerPropsDialog`，表面积由风险网格逐面累加）；不含爆炸 / 拖动 / 自由上色 |
| `ViewerStage.tsx` | **核心** | 查看器（`/viewer`）与拆分 / 打印风险预览共用的画布引擎：`parseThreeSource` 按格式解析为 Three.js 对象，`ThreeStage`（OrbitControls、包围盒 OBB / AABB、测量、缩放框选、区域识别、标签精灵、背景 / 模型颜色 / 效果）与 `DxfStage`（Canvas 2D 绘制 DXF、图层、测量、图纸范围、区域识别）分别实现三维与二维；导出 `ViewerStage` 入口。传入 `withToolbar` 时改用 `TooledViewerStage`：按 `source / mode` 组合工具栏状态并渲染 `ViewerToolbar`（单行胶囊 + `trailing` 分享）、背景色浮层、2D 图层面板、`ViewerSettingsPanel`、基本信息 / 帮助弹窗与提示条。 | 设置持久化键 `osb.viewer.settings.v1`；`ViewerToolKey = 'pan' \| 'measure' \| 'zoom' \| 'region'`，默认平移（左键平移、右键旋转），测量 / 缩放 / 区域识别时禁用左键轨道控制；仅查看器补建的默认材质标 `userData.osbDefault`，模型颜色与效果只作用于这些材质；标签写法 `d = 12.34 mm`（跟随小数位 / 单位 / 圆心距设置）；`clearMeasureSignal` 用于再次点击「测量」清空；快捷键 `M` 切换测量、`Esc` 关闭弹层或退出工具；2D 图层面板 `layers` 由 `DxfStage` 的 `onLayers` 回传，父级重置 effect 不清空它（子 effect 先于父 effect 执行） |
| `viewer/viewerShared.ts` | **核心** | 三个画布共用的类型与工具：`ViewerSettings`、`DEFAULT_SETTINGS`、`useViewerSettings(storageKey)`（读写并校验 `localStorage`）、`SHARED_STR` 中英文案、`MATERIALS`（7 种预设材料与密度）、`EFFECT_OPTIONS`（模型效果菜单：透明 / 轮廓线 / 线框模式 / 无阴影；旧取值 metal 等仍参与校验避免误重置）、`BACKGROUND_SWATCHES`、`makeLabelSprite`、`disposeObject / disposeMaterial`、`cloneSettings`、`formatLen / formatVolume / formatMass / unitLabel` 等。 | `loadSettings` 逐字段校验枚举与数值范围，损坏数据回退默认值（旧版 1 位小数归一到 2 位、旧材料 `steel` 归一到 `carbonSteel`、旧圆心距 `r / D` 归一到 `d`）；存储键各自独立：装配体 `osb.split.viewer.settings.v1`、打印风险 `osb.printrisk.viewer.settings.v1`、查看器 `osb.viewer.settings.v1`；各页文案 = `{ ...SHARED_STR, ...页面专属 STR }` |
| `viewer/ViewerToolbar.tsx` | 核心 | 画布浮动工具栏（三个画布共用，统一为单行胶囊）：按 `ViewerTool { key, icon, label, active?, compactHidden?, groupStart?, primary?, badge?, onClick }` 渲染全部工具，尾部依次是分隔竖线、设置、可选 `trailing`（装配体 / 查看器「分享」）与「« 收起」；`badge` 在图标右上角渲染红色 NEW 角标（`.av-tool-badge`）；精简模式自动隐藏 `compactHidden` 的工具；`groupStart` 在工具前插入分组竖线；`subbar` 可把二级工具条（如装配体拖动条 / 批注条）排在主工具栏正下方。收起后渲染精简胶囊（`.av-toolbar--compact`）：保留 `primary` 工具、`trailing` 与「更多 »」，点击即恢复全部。容器不够宽时胶囊横向滚动，纵向滚轮转横向滚动，左右溢出处显示渐隐与滚动按钮（`.av-toolbar-scroll`）。 | 纯展示组件，工具显隐与激活态由页面计算
| `viewer/ViewerRotateDock.tsx` | 核心 | 画布底部悬浮的左右旋转按钮（↺ / ↻，三个三维画布共用）：点击一次相机绕目标点竖直轴步进 45°（`ROTATE_STEP`），视觉上即模型左右转动且测量 / 剖切 / 批注不脱节；装配体与打印风险复用 `flyTo` 缓动，查看器 `ThreeStage` 直接步进。 | 纯展示组件，旋转逻辑由各查看器 `onRotate` 回调实现 |
| `viewer/ViewerSettingsPanel.tsx` | 核心 | 设置面板：恢复原始设置、基本设置（背景色、模型颜色、语言、单位、测量小数位 2–5 位、原点模式）、高级设置（缩放中心、菜单模式、圆心距显示默认值 d / dmin / dmax、包围盒默认、预设材料）、帮助与版本号。 | `hideModelColor` 为真时隐藏「模型颜色」一栏（2D 图纸与风险画布） |
| `viewer/ViewerModal.tsx` | 工具 | 画布内弹窗外壳（模型属性 / 基本信息 / 帮助共用）：`.av-modal-mask` + 标题栏 + 关闭按钮。 | — |
| `viewer/ViewerPropsDialog.tsx` | 核心 | 「模型属性」弹窗内容（两页共用）：基础属性（体积 / 表面积 / 包围盒 / 包围盒体积 / 预设材料下拉 / 重量，数值带复制按钮，Clipboard API 不可用时回退 `execCommand`）与场景属性（实体数 / 顶点数 / 线条数 / 三角面数）；体积 / 面积 / 长度按设置的单位与小数位换算，预设材料直接写回 `settings.materialKey`、重量即时重算。 | `dims` 缺失时包围盒 / 包围盒体积显示 `—` 且无复制按钮；体积为 0 时体积 / 面积 / 重量显示 `—`；纯三角网格场景线条数记 0 |

### 3.5 `lib/` —— 纯函数工具

| 文件 | 类别 | 功能 |
| --- | --- | --- |
| `api.ts` | **契约** | 全部 HTTP 接口的封装。`request()` 是统一出口：成功返回 JSON，失败抛 `ApiError`（带 `code / message / hint / status`）。网络错误归一为 `E_NETWORK`，非 JSON 响应归一为 `E_BAD_RESPONSE`。上传用 XHR（唯一能拿到稳定 `upload.onprogress` 的方式）。**前端靠 `ApiError.code` 做分支，例如 `E_FILE_NOT_FOUND` 触发重新上传。** |
| `format.ts` | 核心 | 展示用格式化：字节数、时长、日期、扩展名提取、`triggerDownload()`；以及 `quickBinaryStlTriangles()`——只读二进制 STL 头部 84 字节算出面数，用于上传前拦截超密网格。 |
| `zip.ts` | 核心 | 极简 ZIP 打包器（仅 Store 不压缩，基于 fflate）：把多个已完成的输出合并成一个包下载。STEP 是文本格式已经很大，不压缩反而更快。 |
| `splitAssembly.ts` | 核心 | 解析整体联动网格 `OSBPART1`（小端：magic 8B + partCount uint32 + 每件 `index/triCount` + float32 坐标），带长度校验与最大零件数上限，损坏时抛出中文可读错误。与后端 `engine/split_assembly.go` 的写出格式一一对应。 |
| `obb.ts` | 核心 | 旋转包围盒（OBB）求解：对零件顶点做 PCA 求主轴方向，供「包围盒」工具在 OBB 与 AABB 间切换时绘制。 |

---

## 4. Go 后端 `go-backend/`（默认实现）

**定位**：README 所说的「默认后端是纯 Go 单二进制」就是它。HTTP 服务、串行队列、SSE、转换引擎全部在一个 `.exe` 里，运行期只需同目录的 OpenCascade DLL，**不需要 Node.js**。

**为什么是 Go + CGO 而不是纯 Go**：OpenCascade（OCCT）是 C++ 写的开源 CAD 内核，读取 IGES / 写出 STEP / 三角化都靠它。通过 CGO 直接链接本机 DLL，比 Node 版的 WASM 方案快得多、内存占用也小。

**模块布局**：遵循 Go 标准 `{module}/cmd/{binary}` + `{module}/internal/{package}` 约定。`internal/` 下的包只能被本模块引用，外部无法 import。

### 4.1 `cmd/openshapebridge/main.go` —— 程序入口

| 类别 | 功能 |
| --- | --- |
| **核心** | 两种运行模式由参数区分：① **默认**：创建 `server.App`，在 `127.0.0.1:5178` 起监听（端口被占自动顺延最多 12 次），打印启动横幅，等待 Ctrl+C 优雅退出。② `--worker`：进入 `engine.RunWorkerCLI()`，从 stdin 读一行任务 JSON、执行、向 stdout 写进度与结果。两种模式共用同一个二进制——这就是「每个任务独立子进程」的实现方式。 |
| **横幅** | `printBanner()` 通过 `console*.go` 输出：Windows 控制台走 `WriteConsoleW`（UTF-16、`\n` 自动补 `\r`），与 PowerShell 同路径，不受 `chcp` 代码页影响，中文不会重复或乱码；重定向到文件 / 管道时退回纯 UTF-8 字节。内核行来自 `engine.ResolveKernels()`：列出实际就绪的「内置内核」（OpenCascade / openNURBS / IfcOpenShell / LibreDWG），缺失项另起「内核提示」说明原因与影响；商业桥接引擎是可选项，单独一行「桥接引擎」，不再使用易被误读的旧文案「原生桥接: 未接入桥接引擎」。 |

### 4.2 `internal/engine/` —— 转换引擎

| 文件 | 类别 | 功能 |
| --- | --- | --- |
| `worker.go` | **核心** | 子进程模式的入口 `RunWorkerCLI()` 与任务编排 `RunJob()`。**关键设计**：所有输出格式都先经过「输入 → STEP」这一段（`produceStep`），再由 `convertStepToOutput` 把 STEP 转成目标格式；非 STP 输出会先写 `<输出>.step.tmp` 中间文件。 |
| `formats.go` | **核心·契约** | 输入格式表 `FORMATS` 与输出格式表 `OUTPUT_FORMATS`（9 种）。每种输出标 `ready`（内置可写）或 `bridge-required`（需本机授权桥接）。**新增格式从这里开始。** |
| `stl.go` | **核心** | `ParseSTL()`：自动识别二进制 / ASCII STL，返回每 9 个 float64 为一个三角面的连续切片；检查面数上限。 |
| `ply.go` | **核心** | `ParsePLY()`：内置 PLY 解析器（OCCT 7.9 不支持 PLY 读取），支持 ASCII / binary_little_endian / binary_big_endian，按属性名读取 x/y/z，多边形面扇形三角化；点云明确报 `E_PLY_NO_FACE`。 |
| `mesh_step.go` | **核心** | 网格类格式（STL / OBJ / PLY / GLB / GLTF）转 STEP 的公共收尾 `finishFacetedStep()`：回读校验、告警、OCCT 内核复核与结果组装；`produceSTLStep()`、`produceMeshStep()` 是各格式前半段。 |
| `split.go` | **核心** | 装配体拆分引擎：STEP 走 XCAF 结构树（`OpenStepAssembly`）逐零件导出 STEP AP214，并用 `PartProps` 取 B-Rep 精确包围盒 / 质心 / 体积 / 面积；3MF / OBJ / STL 走焊点 + 共享边并查集拆连通壳体，输出二进制 STL 并按三角面统计属性；全部零件三角面同时写入 `OSBPART1` 整体联动网格；由 `--worker` 的 `Operation=split` 调用。 |
| `split_assembly.go` | **核心** | 整体联动网格写出器：边拆边写 `OSBPART1`（魔数 + 零件数 + 每件 `index/triCount/坐标`），单件 / 总计超过上限或写盘失败时标记 `Overflow()` 并跳过，前端据此回退逐件预览；配套 `SplitAssemblyFileName` 常量与零件几何属性结构。 |
| `three_mf.go` | **核心** | 内置 3MF 几何读取：ZIP + `3D/3dmodel.model` XML，支持对象网格、组件与 build item 的 4×3 变换、单位换算，展平为毫米制三角面供拆分使用。 |
| `printrisk.go` | **核心** | 打印风险分析引擎（Go）：STEP/STL/3MF/OBJ 读取 → 焊点拓扑 → BVH 射线壁厚检测（最多 4 协程）→ 低/中/高风险分级 → 薄壁区域并查集聚类与壁厚直方图 → 「薄壁检测结果」（默认 `0~0.5` / `0.5~1.2` / `1.2+` mm 三档面积阈值统计，可配置保存并基于 `thinwall.bin` / `OSBTHK01` 壁厚快照即时重算）→ `OSBRISK1` 风险着色网格写出。 |
| `cnc.go` | **核心** | CNC 制造分析引擎（Go + OCCT）：调用 `ExtractStepCNCFeatures` 获取面级 B-Rep 描述/凹棱/封闭内腔（装配体拒绝），按 `cnc_rules.go` 组合孔/圆角/槽/薄壁/螺纹/Logo/倒扣特征，执行 19 项检查并输出问题清单、修改建议与 `OSBRISK1` 问题着色网格（0 正常 / 1 中 / 2 高）；由 `--worker` 的 `Operation=cnc-analysis` 调用。 |
| `cnc_rules.go` | 核心 | CNC 特征组合层：整圈凹圆柱聚合为孔、凹圆环与局部凹圆柱识别内/底部 R 角、平行相对面识别槽与薄壁、朝下凹面/周期牙型/浅小自由曲面启发式识别倒扣/螺纹/Logo；只做几何推导，不判风险等级。 |
| `stepwriter.go` | **核心** | `WriteFacetedStep()`：自研的流式 STEP AP214 写出器。焊点、重建边拓扑、判定封闭流形，写出 `MANIFOLD_SOLID_BREP`（封闭）或 `OPEN_SHELL`（开放）。实数格式化刻意避免 `-0.0` 与科学计数法（部分 CAD 软件不认）。 |
| `coplanar.go` | **核心** | 共面三角面合并：法向夹角与顶点平面距离在容差内的相邻三角形合并成一个平面片，大幅减小 STEP 体积与写出耗时（实测 342,250 面：246.9 MB → 68.3 MB）。容差可用 `CX_COPLANAR_COS` / `CX_COPLANAR_DIST_RATIO` 调，`CX_COPLANAR_MERGE=0` 关闭。 |
| `stepverify.go` | **核心** | `VerifyStepFile()`：流式校验写出的 STEP——头尾标记、`ADVANCED_FACE` 数量、实体 / 壳体表达类型；`SHA256File()` 算指纹。 |
| `occt.go` | **核心·依赖** | CGO 绑定层（Go 侧声明）：`ConvertIGESToStep`、`ConvertStepToStep`、`OcctExportFromStep`（写出 STL / IGES / WRL / DXF）、`OcctVerifySolid`（用 OpenCascade 独立回读校验）、`OcctMeshToFacetedStep`（OBJ / GLB / GLTF 网格读取并转 STEP）、`OpenStepAssembly`（STEP 装配体按 XCAF 结构树逐件导出）。编译需要 OpenCascade 头文件与导入库。 |
| `occt_bridge.cpp` | **核心·依赖** | CGO 绑定层（C++ 侧实现）：直接调用 OCCT 的 `IGESControl_Reader`、`STEPControl_Writer` 等；`occt_mesh_to_triangles` 用 `RWObj_CafReader` / `RWGltf_CafReader` 提取 OBJ / GLB / GLTF 的三角面；`occt_split_step_*` 用 `STEPCAFControl_Reader` + XCAF 结构树收集叶子零件并应用实例位置。 |
| `units.go` | 配置 | STL 源坐标单位 → 毫米的换算系数（mm / cm / m / in）。STL 本身不带单位，由用户声明。 |
| `bridge.go` | **核心** | 本机桥接引擎：`ResolveBridge()` 读环境变量判断是否配置了 CrossManager Advanced CLI 或自定义命令；`RunBridgeConversion()` 在独立的短路径临时目录里调用它。命令不经过 shell，防注入。 |
| `kernels.go` | **核心** | 内核实况探测 `ResolveKernels()`：固定顺序返回 OCCT / openNURBS / IfcOpenShell / LibreDWG（含 `CX_DWG_CONVERTER_CMD` 优先于 PATH 中 `dwg2dxf` 的探测）/ 桥接引擎（`optional`）；未就绪项带 `hint` 说明原因与处理建议。启动横幅与 `/api/capabilities.kernels` 同一数据源，如实反映「Windows 链接 IfcOpenShell 精确内核、Linux/Docker 为 stub」「镜像内置 dwg2dxf、Windows 需自备」等差异。`ifcopenshell_bridge.cpp` 两侧各导出 `ifcopenshell_available()` 供检测。 |
| `engines.go` | **核心** | 「引擎状态」卡片数据源 `ResolveEngines()`：按固定顺序给出 9 行（STL / IGES / STEP / 3DM / 网格 OBJ·PLY·GLB·GLTF / IFC / DXF / DWG / 原生 CAD 桥接），每行含 `id / label / status / tag / detail / formats`。`status` 取 `ready`、`bridge-required`（原生 CAD 未接入桥接）或 `decoder-required`（缺 DWG 外部解码器）；IFC 行按是否链接 IfcOpenShell 显示「内置」或「内置 · 轻量回退」，DWG 行与桥接行按本机探测实时变化。`/api/capabilities.engines` 直接下发。 |
| `errors.go` | **契约** | `ConversionError`（code / message / hint / status）与错误码提示表 `ERROR_HINTS`。`ToPublicError()` 把任意 Go 错误归一化成可安全返回前端的结构（意外错误不会泄漏原始文本）。 |
| `*_test.go` | 测试 | 引擎单测：`stepwriter_test.go`（写出与回读）、`coplanar_test.go`（合并正确性）、`occt_test.go`（CGO 跳过条件）。 |

### 4.3 `internal/server/` —— HTTP 层

| 文件 | 类别 | 功能 |
| --- | --- | --- |
| `app.go` | **核心** | HTTP 容器与全部路由。`Handler()` 是全局安全中间件：**Host 白名单**（只放行 127.0.0.1 / localhost / ::1，防 DNS 重绑定）+ 一组安全响应头（严格 CSP、nosniff、frame-ancestors none、Permissions-Policy…）。各 `handle*` 方法对应 README 的 API 表。`streamUpload()` 流式接收请求体，边读边算 SHA-256 并做 200 MB 硬限制。`handleEvents()` 是 SSE 端点（hello → 事件流 → 20s 心跳）。`handleStatic()` 托管前端并做 SPA 回落。`broadcast()` 对消费过慢的客户端丢最旧事件而不阻塞队列。 |
| `manager.go` | **核心** | 任务管理器——整个系统的调度心脏。数据流：`files`（暂存）→ `CreateJobs` → `queue` → `pumpLocked` → `startLocked` → `runWorker`（子进程）→ `finishJob / failJobLocked / CancelJob`。串行设计保证最多一个 `active` 任务。负责：历史持久化到 `history.json`（先写 `.tmp` 再 rename）、保留期清理 `cleanupExpired`（每小时）、启动恢复 `loadHistory`（未完成任务标 `E_INTERRUPTED`）、`ClearAll` 一键清除。文件头部有完整的锁约定与生命周期说明。 |
| `split.go` | **核心** | 装配体拆分子系统：`SplitManager` 单并发队列、任务元数据持久化（`splits/<id>/meta.json`，含 `hasAssembly` 与零件几何属性）、保留期清理与取消；通过 `--worker`（`Operation=split`）子进程执行拆分；提供 `/api/split` 创建 / 查询 / 取消 / 逐件下载 / 逐件预览（STEP 零件用 `--preview` 子进程按需三角化）/ 整体联动网格（`GET /api/split/{id}/assembly`，`OSBPART1`）。 |
| `printrisk.go` | **核心** | 打印风险分析子系统：`PrintRiskManager` 单并发队列、结果持久化（`risks/<id>/meta.json` + `riskmesh.bin` + `thinwall.bin`）、保留期清理与最近记录；提供 `/api/print-risk` 创建 / 查询 / 列表 / 取消 / 风险网格 / HTML 报告（含薄壁检测结果，自包含可打印报告模板），以及 `POST /api/print-risk/{id}/thin-wall` 保存薄壁区间设置并基于快照重算。 |
| `cnc.go` | **核心** | CNC 制造分析子系统：`CNCManager` 单并发队列、结果持久化（`cnc/<id>/meta.json` + `cncmesh.bin`）、保留期清理与最近记录；提供 `/api/cnc-analysis` 创建 / 查询 / 列表 / 取消 / 问题着色网格 / HTML 报告（含检查汇总、问题位置与修改建议）。 |
| `archive.go` | **核心** | `ExtractArchive()`：解包 ZIP / RAR / 7Z，逐条目校验（路径穿越、加密、嵌套、数量、总字节防炸弹），解出的模型登记为普通上传文件。**ZIP 用 Go 标准库 `archive/zip`，无需外部组件；RAR / 7Z 需要 7-Zip 的 `7za.exe`**，查找顺序：`CX_7ZA_CMD` → exe 同目录（`7za.exe` / `7zz.exe` / `tools/`）→ 工作目录的 `tools/` 或 `node_modules/7zip-bin/win/x64/` → `PATH`。找不到时报 `E_ARCHIVE_ENGINE` 并明确提示，ZIP 不受影响。 |
| `security.go` | **核心·合规** | 读取认证登记（`compliance/certificate.json` 优先，否则用内嵌默认值），构建 `Posture`——隐私页展示的全部检查项与控制项都在这里定义。 |
| `webassets.go` | **核心** | `//go:embed all:webdist`：把前端构建产物嵌进二进制。`buildWebFS()` 优先用磁盘上的 `dist/`（开发模式改前端不用重编译），找不到才用内嵌的。 |
| `certificate.json` | 合规 | 内嵌的认证登记默认副本（`not_certified`）。**外层 `compliance/certificate.json` 优先**，这样更新证书状态不需要重新编译。 |
| `webdist/` | **产物·已入库** | 前端构建产物的副本，由 `scripts/build-go.ps1` 从 `dist/` 同步而来。**这是唯一被 git 追踪的构建产物**——因为 `go build` 需要它存在才能编译。改了前端必须 `npm run build:go` 同步并一起提交，否则仓库里的 Go 源码嵌入的是旧页面。 |
| `api_test.go` | 测试 | HTTP 接口回归（Go 版）：上传限额、STL / IGES / STEP 转换、桥接、单位换算、取消、压缩包、彻底清除。通过 `CX_WORKER_BIN` 指向已编译的 exe 做子进程转换，**所以要先 `build:go`**。 |
| `split_api_test.go` | 测试 | 装配体拆分接口端到端：上传 STEP 装配体 → 创建 → 轮询完成 → 逐件下载 / 预览 / 整体联动网格（`OSBPART1` 魔数与长度）→ 不支持格式返回 `E_SPLIT_UNSUPPORTED`。 |
| `printrisk_api_test.go` | 测试 | 打印风险分析接口端到端：上传 OBJ → 创建 → 轮询完成 → 风险网格 / 最近记录 / HTML 报告、薄壁区间设置重算与持久化、非法区间拒绝；PLY 返回 `E_PRINT_RISK_UNSUPPORTED`。 |
| `cnc_api_test.go` | 测试 | CNC 制造分析接口端到端：上传单零件 STEP → 创建 → 轮询完成 → 问题与建议 / 着色网格 / 最近记录 / HTML 报告；OBJ 返回 `E_CNC_UNSUPPORTED`；装配体返回 `E_CNC_ASSEMBLY_UNSUPPORTED`。 |
| `manager_test.go` | 测试 | Manager 级回归：失败 / 取消时清理临时文件、tmp 目录按保留期过期、暂存文件缺失时返回 410。不依赖子进程。 |

### 4.4 `internal/config/config.go` —— 配置中心

| 类别 | 功能 |
| --- | --- |
| **配置** | 全部硬编码上限（`MaxFileMB=100`、`MaxBatchFiles=24`、`MaxArchiveFiles=50`、`MaxHistory=200`…）与可被环境变量覆盖的运行时参数（`MaxSTLTriangles`、`RetentionHours`、超时）。`DataDir()` 决定本地数据目录位置。与 `server/config.mjs` **保持一致**（改一处要改两处）。 |

### 4.5 `go.mod` 与 `dist/`

| 路径 | 类别 | 说明 |
| --- | --- | --- |
| `go.mod` | 配置 | 模块名 `openshapebridge`，`go 1.24`。**没有任何第三方 Go 依赖**——全部靠标准库 + CGO。 |
| `dist/OpenShapeBridge.exe` | 产物·不入库 | 编译产出，约 8.5 MB，前端已内嵌。 |
| `dist/*.dll` | **依赖**·不入库 | OpenCascade 运行库及其依赖，共 142 个、约 203 MB。由 `scripts/assemble-runtime.py` 从 MSYS2 包按需装配。**分发时必须与 exe 同目录。** |
| `dist/.openshapebridge/` | 产物·不入库 | Go 版运行时生成的本地数据目录（uploads / outputs / tmp / history.json）。 |

---

## 5. Node.js 后端 `server/`（回退对照）

**定位**：项目最初的实现，Go 版是它的重写。README 明确「旧的 Node 版后端仍保留在 `server/`，可随时回退」。`npm run start:node` 切回；`npm run dev`（Vite 热更新）默认也用它。

**与 Go 版的关系**：目录结构刻意一一对应（`server/app.mjs` ↔ `internal/server/app.go`，`server/engine/*.mjs` ↔ `internal/engine/*.go`），接口契约完全相同，前端不用改就能切换。**改任何一方的接口或行为，另一方要同步**，否则回退就失去意义。

| 文件 | 对应 Go 文件 | 功能 |
| --- | --- | --- |
| `index.mjs` | `cmd/.../main.go` | 入口：加载 Express 应用、监听、优雅退出。 |
| `app.mjs` | `server/app.go` | Express 路由、Host 校验、安全头、上传、SSE。 |
| `job-manager.mjs` | `server/manager.go` | 串行队列、历史持久化、保留期清理。 |
| `security.mjs` | `server/security.go` | 认证登记与姿态构建。 |
| `config.mjs` | `config/config.go` | 运行时上限。**注意差异**：Node 版 `MAX_STL_TRIANGLES` 默认 300,000，Go 版默认 4,000,000（Node 的 WASM 引擎内存压力大，所以更保守）。 |
| `formats.mjs` | `engine/formats.go` | 格式表。 |
| `units.mjs` | `engine/units.go` | 单位换算。 |
| `engine/worker.mjs` | `engine/worker.go` | 每任务一个 Node 子进程。 |
| `engine/stl.mjs` | `engine/stl.go` | STL 解析。 |
| `engine/step-writer.mjs` | `engine/stepwriter.go` | STEP 写出（无共面合并——这是 Go 版独有的优化）。 |
| `engine/step-verify.mjs` | `engine/stepverify.go` | STEP 校验。 |
| `engine/iges.mjs` | `engine/occt.go` + `.cpp` | 通过 **opencascade.js（WASM）** 读写 IGES / STEP。63 MB 的 WASM 延迟加载，只有 IGES 任务才触发。 |
| `engine/bridge.mjs`、`bridge-hints.mjs` | `engine/bridge.go` | 桥接引擎调用与提示。 |
| `engine/archive.mjs` | `server/archive.go` | 压缩包导入。 |
| `engine/errors.mjs` | `engine/errors.go` | 错误码与提示。 |
| `engine/vendor/` | （Go 版用 DLL） | opencascade.js 的 `.cjs` 加载器、许可证全文、以及**不入库**的 `.wasm` 二进制（需要时从 opencascade.js 1.1.1 重新获取）。 |

---

## 6. 测试与脚本 `tests/` `scripts/` `screenshots/`

### 6.1 `tests/` —— Node 版单测与固定样本

| 文件 | 类别 | 功能 |
| --- | --- | --- |
| `engine.test.mjs` | 测试 | Node 引擎单测：STL 解析（ASCII / 二进制 / 损坏 / 超密）、STL → STEP 实体 / 壳体、IGES → STEP、单位换算、桥接配置解析。`npm test` 运行。 |
| `api.test.mjs` | 测试 | Node 接口回归 15 项：安全头、Host 白名单、上传拒绝、完整流程、取消、压缩包、清除等。 |
| `fixtures/mock-bridge.mjs` | 测试 | 模拟的桥接引擎命令：接收 `{input} {output}` 参数，输出一个固定的 4 面封闭实体 STEP。让「桥接已接入」的路径可以在没有任何商业软件的机器上测试。 |
| `fixtures/mounting_block.igs` | 测试 | 6 面曲面的 IGES 样本（同时作为 `public/samples/` 的内置示例）。 |
| `fixtures/reference_block.stp` | 测试 | 4 面封闭实体的 STEP 样本，用于 STEP 规范化测试。 |

### 6.2 `scripts/` —— 自动化入口

| 文件 | 类别 | 功能 | 运行要求 |
| --- | --- | --- | --- |
| `build-go.ps1` | 脚本 | 编译 Go 版：设置 CGO 环境 → **把 `dist/` 同步到 `webdist/`** → `go build -trimpath -ldflags="-s -w"`。 | Go 1.22+、MinGW-w64 (UCRT) g++、OpenCascade 7.9 开发包。路径可用 `GO_EXE` / `OCCT_ROOT` / `MINGW_BIN` 覆盖。`npm run build:go` |
| `test-go.ps1` | 脚本 | 跑 Go 版全部测试。把 `dist/` 加进 PATH（测试二进制找不到同目录 DLL）。**依赖已编译的 exe。** | 同上。`npm run test:go` |
| `start.mjs` | 脚本 | `npm start` 的实现：拉起 `dist/OpenShapeBridge.exe`，转发信号，保持 Ctrl+C 优雅退出。 | 已构建的 exe |
| `start-openshapebridge.ps1` | 脚本 | Windows 一键启动（被 `.bat` 调用）：探测空闲端口 → 启动 exe → 健康检查 → 打开浏览器。**UTF-8 with BOM**，为了 PowerShell 5.1 正确读中文。 | PowerShell |
| `e2e.mjs` | 脚本 | 浏览器端到端验收：用真实 Chrome / Edge（playwright-core）走完上传 → 转换 → 预览 → 下载 → 拦截 → 桥接 → 记录 → 隐私 → 清除全流程，输出 14 张截图到 `screenshots/`。默认拉起 Go 版（5199 端口、临时数据目录），`E2E_SERVER=node` 切 Node 版。 | 已构建的 exe；Chrome 或 Edge。`npm run e2e` |
| `acceptance.mjs` | 脚本 | 代表性样本验收（需求 §18）：生成可重复的 STL 样本集，逐一转换并记录成功率、实体类型、包围盒、耗时、输出大小 → `docs/acceptance-results.json`。走 Node 引擎。 | opencascade.js WASM（用于回读）。`npm run acceptance` |
| `make-samples.mjs` | 脚本 | 生成演示用直齿轮 STL（18 齿、封闭流形）→ `public/samples/spur_gear.stl`。 | `npm run samples` |
| `assemble-runtime.py` | 脚本 | **装配运行时 DLL 集合**：解析 exe 的 PE 导入表，逐层补齐缺失 DLL，缺的通过 MSYS2 ucrt64 包数据库反查、按需下载、只解压目标 DLL（避免把 ffmpeg / vtk 整包带进交付目录）。 | Python 3、MinGW objdump、zstd、MSYS2 镜像。只在重建 `dist/*.dll` 时需要 |

### 6.3 `screenshots/` —— 端到端截图

| 说明 |
| --- |
| 14 张 PNG（`01-workbench.png` … `14-model-guide.png`），由 `npm run e2e` 生成，**已入库**：README 引用它们做界面展示，也是人工复核 UI 回归的依据。改了界面后重跑 e2e 会覆盖它们。同目录的 `*.miora` 是会话记录，已忽略。 |

---

## 7. 文档与合规 `docs/` `compliance/` `licenses/`

### 7.1 `docs/` —— 全部说明文档

| 文件 | 类别 | 功能 | 读者 |
| --- | --- | --- | --- |
| `README.md` | **文档** | **文档中心**（仓库内全部文档的索引）：按角色（使用者 / 开发者 / 合规审查）给出阅读路线。注意仓库另有一个独立的 GitHub Wiki，见本节表格下方的说明。 | 所有人 |
| `project-structure.md` | **文档** | 本文：项目结构说明。 | 新开发者 |
| `go-backend.md` | 文档 | Go 后端详解：目录职责、关键设计、构建步骤、运行期 DLL、与 Node 版的差异。 | 开发者 |
| `bridge-engine.md` | 文档 | 原生 CAD 格式桥接引擎接入指南：CrossManager Advanced CLI 与自定义 `CX_BRIDGE_CMD` 两种方式、占位符说明、常见问题。 | 需要转 SLDPRT 等格式的用户 |
| `format-matrix.md` | 文档 | 格式兼容矩阵（需求 §19.1）：输入 × 输出的支持状态与限制。 | 用户 / 开发者 |
| `test-baseline.md` | 文档 | 桌面版测试基线与代表性样本验收报告（需求 §18）。 | 测试 / 验收 |
| `acceptance-results.json` | 文档 | 验收脚本的机器可读输出（上表的原始数据）。 | 测试 |
| `compliance-self-assessment.md` | 文档 | ISO/IEC 27001 & 27701 控制域自评：哪些已落实、哪些需组织层面准备。 | 合规审查 |
| `third-party-notices.md` | 文档 | 第三方依赖清单：组件、版本、来源、许可证、用途。 | 合规审查 / 发布 |
| `opensource-benchmark.md` | 文档 | 开源项目借鉴清单（STL2STP / 2STEP-Converter / mesh2cad / mayo）：参考了什么、没参考什么。 | 开发者 |
| `official-readme.md` | 文档 | 对外展示版 README（官网 / 发行页用），侧重用户视角，不含开发细节。 | 用户 |
| `wiki-entry-draft.md` | 文档 | **维基百科（Wikipedia）**风格条目草稿（去宣传化体例），文末附站内链接与规则页的核对记录。它是写给维基百科的投稿底稿，与 GitHub Wiki 无关。 | 对外发布 |
| `folder-test-report.md` | 文档 | 真实样本批量转换测试报告（基于本地 `text/` 目录的 STL，样本本身不入库）。 | 测试 |

> **仓库之外的文档：GitHub Wiki**。`https://github.com/hongligongsi/OpenShapeBridge/wiki` 不在本仓库里，它是独立的 git 仓库 `https://github.com/hongligongsi/OpenShapeBridge.wiki.git`（`master` 分支，克隆后直接提交推送，不随主仓库提交）。目前只有 `Home.md`（面向使用者的精简首页）、`_Sidebar.md` 与 `_Footer.md`。首页内容跟随 `README.md` 与 `docs/README.md` 同步：功能、格式、限制、环境变量或文档索引变化时要一并更新，并把页末「最后核对」日期改成当天。

### 7.2 `compliance/certificate.json` —— 认证状态登记

| 类别 | 功能 | 字段 |
| --- | --- | --- |
| **合规·配置** | 隐私页「认证状态」的**唯一数据源**（Go 版优先读它，找不到才用内嵌默认）。当前 `status: "not_certified"`，界面如实显示「待认证机构签发」，**不展示虚构证书编号**。取得真实证书后改为 `certified` 并填写证书信息即可，无需重新编译。 | `standard`、`status`（`certified` / `in_progress` / `not_certified`）、`statusLabel`、`certificateNumber`、`certificationBody`、`validUntil`、`scope`、`certificateFile`、`statement` |

### 7.3 `licenses/` —— 第三方许可证全文

| 类别 | 功能 |
| --- | --- |
| **合规** | npm 依赖中每一个的许可证原文（React、express、three、vite、lucide-react、playwright-core 等 17 份），文件名即包名。由发布流程收集，供 `docs/third-party-notices.md` 引用。OpenCascade 的 LGPL 与 Exception 全文在 `server/engine/vendor/` 和 `NOTICE` 中。 |

---

## 8. 静态资源与构建产物

| 路径 | 类别 | 功能 | 注意事项 |
| --- | --- | --- | --- |
| `public/` | 资源 | Vite 原样复制到 `dist/` 根的静态文件。 | — |
| `public/favicon.svg` | 资源 | 站点图标。 | — |
| `public/samples/spur_gear.stl` | 资源 | 内置示例：18 齿直齿轮，576 面，封闭流形。模型格式转换「试试：直齿轮 STL」按钮加载它。 | 由 `npm run samples` 生成 |
| `public/samples/mounting_block.igs` | 资源 | 内置示例：6 面安装块 IGES。「试试：安装块 IGES」按钮加载它。 | 与 `tests/fixtures/` 中是同一文件 |
| `dist/` | **产物·不入库** | Vite 构建输出：`index.html` + `assets/index-<hash>.js` + `assets/index-<hash>.css` + `assets/PreviewSheet-<hash>.js`（懒加载块）+ `public/` 的副本。 | `npm run build` 生成；`build:go` 会把它同步到 `webdist/` |
| `go-backend/internal/server/webdist/` | **产物·已入库** | `dist/` 的副本，`go:embed` 的目标。 | **改前端后必须同步并提交**，见 §12.4 |
| `go-backend/dist/` | **产物·不入库** | Go 可执行文件 + 142 个运行时 DLL + 本地数据目录。 | 见 §4.5 |
| `node_modules/` | **依赖·不入库** | npm 依赖，138 个顶层包。 | `npm install` 重建 |

---

## 9. 本地数据与忽略目录

### 9.1 各目录说明

| 路径 | 类别 | 功能 |
| --- | --- | --- |
| `.openshapebridge/` | 产物·不入库 | **Node 版**的本地数据目录（默认在项目根；Go 版的在 `go-backend/dist/.openshapebridge/`；都可用 `CX_DATA_DIR` 覆盖）。四个子目录：`uploads/`（暂存输入，成功即删）、`outputs/`（成品，保留 24 小时）、`tmp/`（中间文件，启动即清）、`history.json`（任务记录）。 |
| `.workbuddy/` | 本地工具·不入库 | 开发辅助目录：Go / MinGW / OCCT 工具链的二进制、若干临时测试脚本、参考素材。`build-go.ps1` 的默认路径指向这里的工具链。 |
| `clean/` | 缓存·不入库 | npm 缓存副本（`_cacache/`、`_logs/`）。可随时删除。 |
| `text/` | 个人数据·不入库 | 真实 STL 测试样本（约 40 个），`docs/folder-test-report.md` 的数据来源。**属于个人数据，不入库。** |
| `.chengxing/` | 遗留·不入库 | 项目更名前（「澄形」）的本地数据目录，现为空。 |
| `*.miora` | 个人数据·不入库 | ZCode 会话记录文件（根目录与 `screenshots/` 下）。 |

### 9.2 `.gitignore` 规则对照

| 规则 | 忽略的是什么 | 为什么 |
| --- | --- | --- |
| `node_modules/` | npm 依赖 | 由 `package-lock.json` 重建 |
| `dist/` | Vite 输出 **与** `go-backend/dist/` | 构建产物；exe 与 DLL 体积巨大 |
| `.openshapebridge/` `.chengxing/` | 本地数据目录 | 含用户模型，隐私 |
| `.workbuddy/` `clean/` | 本地工具与缓存 | 个人环境 |
| `*.exe` `*.exe~` | 可执行文件与备份 | 构建产物 |
| `*.miora` `text/` | 会话记录、测试模型 | 个人数据 |
| `engine-probe/` `.probe/` `.e2e/` `.tmp-test/` | 各种临时探测 / 测试目录 | 临时 |
| `*.log` | 日志 | 临时 |
| `server/engine/vendor/opencascade.wasm.wasm` | 63 MB 的 WASM | 体积过大；需要时从 opencascade.js 1.1.1 获取 |

---

## 10. 核心模块与依赖关系

### 10.1 核心模块清单（改动频率最高、影响最大）

| 模块 | 文件 | 为什么核心 |
| --- | --- | --- |
| 任务调度 | `go-backend/internal/server/manager.go` | 串行队列、子进程生命周期、历史与清理，所有任务都经过它 |
| HTTP 与安全 | `go-backend/internal/server/app.go` | Host 白名单、CSP、上传硬限制、SSE |
| 转换编排 | `go-backend/internal/engine/worker.go` | 决定一条任务走哪条引擎路径 |
| STL → STEP | `go-backend/internal/engine/stepwriter.go`、`coplanar.go`、`stl.go` | 产品核心能力 |
| 格式表 | `go-backend/internal/engine/formats.go` | 前端渲染与后端校验的唯一来源 |
| 模型格式转换页面 | `src/pages/Workbench.tsx` | 绝大部分用户交互 |
| 全局状态 | `src/state/AppContext.tsx` | SSE 分发与任务列表 |
| 接口契约 | `src/types.ts`、`src/lib/api.ts`、`go-backend/internal/engine/errors.go` | 前后端正确协作的保证 |

### 10.2 模块依赖图

```text
浏览器                                 本机服务（Go）                            子进程（同一 exe --worker）
──────                                 ─────────────                            ─────────────────────────
types.ts ◄──契约──► app.go ──────────► manager.go ──────exec──►              engine/worker.go
  │                   │                   │   │                                    │
  ▼                   ▼                   │   └── history.json                   ├─ STL ──► stl.go ──► stepwriter.go ──► stepverify.go
api.ts ──fetch──► security.go ◄──────────┘                                        │                         └► coplanar.go
  │              (posture)                                                        ├─ IGES/STEP ──► occt.go ◄──CGO──► occt_bridge.cpp ──► libTK*.dll
  ▼                                                                               ├─ 原生 CAD ──► bridge.go ──► 外部命令
AppContext.tsx ◄──SSE── app.go/handleEvents ◄──broadcast── manager.emit            └─ 非STP输出 ──► occt.go (OcctExportFromStep)
  │
  ▼
pages/*.tsx ──► components/*.tsx ──► lib/format.ts、lib/zip.ts
```

**依赖方向规则**：

- `engine` 不依赖 `server`；`server` 依赖 `engine` 与 `config`。单向，不循环。
- 前端只通过 `api.ts` 与后端通信，页面组件不直接 `fetch`。
- `server/`（Node）与 `go-backend/` 之间**没有代码级依赖**，只有契约级对应。
- 第三方运行时依赖只有两类：OpenCascade DLL（Go 版）/ opencascade.js WASM（Node 版）；以及 `7zip-bin` 的 `7za`（解 RAR / 7Z）。IfcOpenShell、Boost 与 openNURBS 为编译期静态链接，不产生额外运行库（但 OCCT 的 DE 网格读取器会把 `libTKDEOBJ.dll` / `libTKDEGLTF.dll` 等模块带入 dist)。

### 10.3 扩展点：新增一种格式要改哪里

以新增输入格式 `3MF` 为例（当前仅查看，尚未支持转换）：

1. `go-backend/internal/engine/formats.go`：在 `FORMATS` 加一项（`Key / Label / Exts / Builtin`）。
2. 实现解析器（如 `engine/three_mf.go`）并在 `worker.go` 的 `produceStep` 加一个 `case`（网格类可复用 `mesh_step.go` 的 `finishFacetedStep`）。
3. `go-backend/internal/engine/engines.go` 的 `ResolveEngines`：按需在 `engines` 列表补一行（可选）；`src/types.ts` 的 `EngineInfo.id` 与 `status` 同步扩展。
4. `src/types.ts`：`FormatKey` 联合类型加 `'3MF'`；`src/pages/Workbench.tsx` 的 `FORMAT_SUMMARY_ORDER` 加 `'3MF'`。
5. `server/formats.mjs`：同步（如果希望 Node 版也能识别并明确报「需桥接」）。
6. 文档：`docs/format-matrix.md`、`README.md` 格式表、`docs/project-structure.md`（本文）。
7. 测试：`go-backend/internal/server/api_test.go` 加一条流程测试；`tests/fixtures/` 加样本。

新增输出格式同理从 `OUTPUT_FORMATS` 开始，并在 `convertStepToOutput` 加分支（内置走 `OcctExportFromStep`，商业格式走桥接）。

---

## 11. 可自定义配置项汇总

### 11.1 环境变量（全部）

| 变量 | 作用 | 默认值 | 适用 |
| --- | --- | --- | --- |
| `PORT` | HTTP 服务端口；被占用时自动顺延 | `5178` | 两版 |
| `CX_DATA_DIR` | 本地数据目录（uploads / outputs / tmp / history.json） | 可执行文件同级 `.openshapebridge/` | 两版 |
| `CX_HOST` | 监听地址；服务器 / 容器部署设 `0.0.0.0`，此时必须设置 `CX_AUTH_TOKEN`（或 `CX_ALLOW_NO_TOKEN=1`） | `127.0.0.1` | **仅 Go** |
| `CX_AUTH_TOKEN` | 访问令牌；非空即进入服务器部署模式，除 `/api/health` 外的 API 需携带 `Authorization: Bearer` / `X-Auth-Token` / `?token=` | 未设置 | **仅 Go** |
| `CX_ALLOW_NO_TOKEN` | 无登录公开部署豁免开关；设 `1` 且未设令牌时服务无鉴权对外开放（任何人可上传，启动打警告），其余部署形态无效 | 未设置 | **仅 Go** |
| `CX_ALLOWED_HOSTS` | Host 头白名单（逗号分隔，支持 `*` 通配）；空 = 仅本机回环（防 DNS 重绑定） | 空 | **仅 Go** |
| `CX_MAX_STL_TRIANGLES` | STL 三角面上限 | Go：`4000000`；Node：`300000` | 两版 |
| `CX_RETENTION_HOURS` | 文件保留小时数 | `24` | 两版 |
| `CX_CONVERT_TIMEOUT_MS` | 单任务转换超时（毫秒） | `180000` | 两版 |
| `CX_BRIDGE_TIMEOUT_MS` | 桥接任务超时（毫秒） | `300000` | 两版 |
| `CX_COPLANAR_MERGE` | 设为 `0` 关闭共面三角面合并 | 开启 | **仅 Go** |
| `CX_COPLANAR_COS` | 共面判定：法向余弦阈值 | `0.9999995` | **仅 Go** |
| `CX_COPLANAR_DIST_RATIO` | 共面判定：顶点平面距离 / 包围盒对角线 | `1e-6` | **仅 Go** |
| `CX_BRIDGE_CMD` | 自定义桥接命令模板，必须含 `{input}` `{output}` | 未配置 | 两版 |
| `CX_CROSSMANAGER_CMD` | DATKIT CrossManager Advanced CLI 可执行文件路径；不设则在 PATH 里找 | 未配置 | 两版 |
| `CX_CROSSMANAGER_CONFIG` | CrossManager 的 `dtkConfig.dtk` 路径 | exe 同目录 | 两版 |
| `CX_CROSSMANAGER_SCHEMA` | CrossManager 的 schema 目录 | exe 同目录 | 两版 |
| `CX_BRIDGE_PRT_FORMAT` | `.prt` 的来源：`CREO` 或 `UNIGRAPHICS` | `CREO` | 两版 |
| `CX_DWG_CONVERTER_CMD` | 外部 DWG 解码器命令模板（如 ODA File Converter），必须含 `{input}` `{output}`；不设则自动探测 PATH 中的 LibreDWG `dwg2dxf`（容器镜像已内置） | 自动探测 | **仅 Go** |
| `CX_BRIDGE_TMP` | 桥接临时工作目录的父目录 | 系统临时目录 | 两版 |
| `CX_7ZA_CMD` | 7-Zip `7za.exe` 的路径；不设则按 §4.3 的顺序自动查找 | 自动查找 | **仅 Go**（Node 版直接用 `7zip-bin` 包） |
| `CX_CERT_FILE` | 认证登记 JSON 的替代路径 | 无（用内嵌 / `compliance/`） | **仅 Go** |
| `CX_OPEN` | 设为 `1` 启动后自动打开浏览器 | 关 | **仅 Node**（Go 版由 `start-openshapebridge.ps1` 的 `-NoOpen` 控制） |
| `CX_WORKER_BIN` | 测试用：指定 `--worker` 子进程的可执行文件 | 当前 exe | **仅 Go·测试** |
| `E2E_PORT` / `E2E_SERVER` / `E2E_BROWSER` | 端到端测试的端口 / 目标服务（`node`）/ 浏览器路径 | `5199` / Go 版 / 自动查找 | 仅 `scripts/e2e.mjs` |

### 11.2 代码内常量（改了要重新编译）

| 位置 | 常量 | 默认 | 说明 |
| --- | --- | --- | --- |
| `go-backend/internal/config/config.go` | `MaxFileMB` / `MaxFileBytes` | 200 MB | 需求硬约束，前后端双重拦截 |
| 同上 | `LargeFileMB` | 20 MB | 达到即弹「大文件提醒」 |
| 同上 | `MaxBatchFiles` | 24 | 单次添加文件数上限 |
| 同上 | `MaxArchiveFiles` | 50 | 压缩包内文件数上限 |
| 同上 | `MaxArchiveTotalBytes` | 600 MB | 解压炸弹防护 |
| 同上 | `MaxHistory` | 200 | 历史记录条数上限 |
| 同上 | `Host` | `127.0.0.1` | 只监听回环 |
| `server/config.mjs` | 同上各项 | 同上 | **与 Go 版保持一致** |
| `src/components/PreviewSheet.tsx` | 预览相关阈值 | — | 渲染细节 |

### 11.3 构建与脚本配置

| 位置 | 项 | 说明 |
| --- | --- | --- |
| `package.json` → `scripts` | `dev` / `build` / `build:go` / `start` / `start:node` / `test` / `test:go` / `e2e` / `acceptance` / `samples` | 全部 npm 入口 |
| `vite.config.ts` | `server.port=5173`、`proxy./api → 127.0.0.1:5178`、`build.outDir=dist`、`target=es2022` | 开发端口与代理目标 |
| `tsconfig.json` | `strict`、`noEmit`、`moduleResolution=Bundler`、`types: ["vite/client"]` | 只检查 `src/` |
| `scripts/build-go.ps1` / `test-go.ps1` | `GO_EXE` / `OCCT_ROOT` / `MINGW_BIN`；`-OutFile` 参数 | 工具链路径；默认指向 `.workbuddy/binaries/` |
| `scripts/build-ifcopenshell.ps1` | `IFCO_ROOT` / `BOOST_ROOT` / `OCCT_ROOT` / `MINGW_BIN` | 从源码构建 IfcOpenShell 0.7.1 静态库（IFC 精确几何内核）；`build-go.ps1` 缺库时自动调用 |
| `scripts/build-linux.sh` | `OCCT_ROOT` / `OPENNURBS_SRC` / `IFCO_ROOT`（可选）/ `OUT_FILE` | Linux / Docker 构建；`IFCO_ROOT` 缺省时以 `OSB_NO_IFCOPENSHELL` stub 编译，IFC 走轻量回退 |
| `scripts/start-openshapebridge.ps1` | `-Port` / `-NoOpen` | 启动端口与是否打开浏览器 |
| `scripts/e2e.mjs` | `E2E_PORT`（5199）/ `E2E_SERVER=node` / `E2E_BROWSER` | 端到端测试的目标服务与浏览器 |
| `compliance/certificate.json` | 见 §7.2 | 认证状态 |

---

## 12. 设计逻辑与注意事项

### 12.1 为什么保留两套后端

Go 版是默认与未来方向（快、单文件、无运行时依赖），Node 版是它的来源与回退保险：Go 版在某个平台编译不过、或 CGO 出问题时，`npm run start:node` 能立刻恢复可用。代价是**契约必须手动同步**——`formats`、`config`、接口字段、错误码，改 Go 版时看一眼 `server/` 下的对应文件。共面合并是 Go 版独有，Node 版没有也不计划加。

### 12.2 为什么每个任务是一个子进程

OpenCascade 和自研写出器都可能因为畸形输入崩溃、死循环或吃光内存。放进子进程后：崩溃只影响这一个任务（`E_ENGINE_CRASHED`），超时直接 kill（`E_TIMEOUT`），主服务与队列不受波及。这就是 README「稳定不中断策略」的实现基础。父子进程用 stdin / stdout 上的 JSON 行通信（不走命令行参数是因为文件名可能含空格、中文、引号）。

### 12.3 为什么前端要内嵌进 Go 二进制

用户双击 `OpenShapeBridge.exe` 就能用，不需要 Node、不需要先 `npm run build`、不需要分开分发前端文件。代价是 `webdist/` 必须入库（`go:embed` 编译期就要文件存在），且**改前端后必须 `npm run build:go` 同步**，否则提交的 Go 源码里嵌的是旧页面。开发时 `buildWebFS()` 优先读磁盘 `dist/`，所以改前端不用重编译 Go。

### 12.4 修改代码后的标准验证流程

| 改了什么 | 至少要跑 |
| --- | --- |
| 前端 `src/` | `npm run build`（含 `tsc --noEmit`）→ `npm run build:go`（同步 webdist 并重编译）→ `npm run e2e` |
| Go 后端 | `npm run build:go` → `npm run test:go`（先编译是因为接口测试用 exe 做子进程） |
| Node 后端 `server/` | `npm test` |
| 格式表 / 上限 / 接口字段 | **两版都跑**：`npm test` + `npm run test:go` |
| 文档 | 检查 README 与 `docs/` 中相关描述是否仍然准确 |

`test:go` 在没有 `dist/OpenShapeBridge.exe` 时会**静默跳过** `internal/server` 的全部测试并报 ok——这是 `TestMain` 的设计（避免没构建的机器上测试失败），但也意味着「测试通过」可能什么都没测。看到 `ok` 之前先确认 exe 存在。

### 12.5 行尾与编码约定

- 仓库 `core.autocrlf=true`：工作区 CRLF，仓库内 LF。**不要**对 Go 文件直接跑 `gofmt -w`（会把 CRLF 改成 LF 造成整文件 diff）；需要格式化时先 LF 化、gofmt、再还原 CRLF。
- PowerShell 脚本 `.ps1` 是 **UTF-8 with BOM**（PowerShell 5.1 读中文需要）；`.bat` 刻意只含 ASCII。
- 源码与文档全部 UTF-8、中文注释。

### 12.6 安全与隐私的硬约束（改代码前必读）

- **只监听 `127.0.0.1`**，Host 白名单只放行回环地址。任何「让局域网访问」的需求都要先想清楚 DNS 重绑定与局域网暴露的风险。
- **CSP `default-src 'self'`**：前端不能用 eval / 内联脚本 / 外部 CDN。e2e 测试因此只能用定位器等待，不能用 `page.waitForFunction`。
- **文件只在本机**：不添加任何遥测、崩溃上报、外链资源。`SECURITY.md` 与隐私页的每一条承诺都是可核验的，不要加没有落实的承诺。
- **不伪造结果**：没有桥接引擎就明确报 `E_BRIDGE_REQUIRED`，绝不生成假文件；未认证就说未认证。
- **上传文件名不用于磁盘寻址**：落盘路径用随机 id。

### 12.7 常见坑

| 坑 | 说明 |
| --- | --- |
| 改了前端忘记 `build:go` | 提交的 `webdist/` 是旧的，Go 版跑起来页面没变化 |
| `test:go` 全 ok 但其实没跑 | 检查 `go-backend/dist/OpenShapeBridge.exe` 是否存在（§12.4） |
| 改 Go 没同步 Node | `npm run start:node` 回退时行为不一致 |
| 改了 `config.go` 忘了 `config.mjs`（或反过来） | 两版上限不一致，README 的描述只对一个版本成立 |
| Windows 上删除正在被写的文件失败 | 子进程被 kill 后句柄释放有延迟；`runWorker` 在 `cmd.Wait()` 后有兜底清理，别把它删掉 |
| `gofmt -w` 直接跑 | 整文件变 LF，diff 爆炸（§12.5） |
| 把 `text/`、`*.miora` 提交进去 | 个人数据；已在 `.gitignore`，但 `git add -A` 之前看一眼 `git status` |
| DLL 与 exe 分开分发 | Go 版运行期需要 142 个 DLL 在同目录，少一个就起不来 |
| 发行包里没有 `7za.exe` | ZIP 导入照常，但 RAR / 7Z 会报 `E_ARCHIVE_ENGINE`。开发环境靠 `node_modules/7zip-bin` 兜底，**独立分发的发行包需要把 `7za.exe` 放到 exe 同目录或 `tools/`**，或让用户设 `CX_7ZA_CMD` |

---

## 13. 常见任务导航

| 任务 | 步骤 |
| --- | --- |
| **从零把项目跑起来（开发）** | `npm install` → `npm run build` → `npm run build:go`（首次需要 Go / MinGW / OCCT 工具链，见 `docs/go-backend.md`）→ `npm start` → 打开 `http://127.0.0.1:5178`。只想改前端：`npm run dev`（Node 版后端 + Vite 热更新）。 |
| **只是用，不开发** | 已构建的 `go-backend/dist/` 整个目录拷走，双击 `OpenShapeBridge.exe`（或仓库根的 `start-openshapebridge.bat`）。 |
| **转 SLDPRT / X_T 等原生格式** | 读 `docs/bridge-engine.md`，配置 `CX_BRIDGE_CMD` 或 `CX_CROSSMANAGER_CMD`，重启服务。 |
| **提交前自检** | `git status` 确认没有个人数据 → `npm run build` → `npm run test:go` → `npm test` → （界面有改动）`npm run e2e` → `gofmt`（按 §12.5 的方式）。 |
| **发新版** | 更新 `package.json` 与 `go-backend/internal/config/config.go` 的版本号（两处）→ 更新 `NOTICE` 年份（如需）→ `build:go` → `assemble-runtime.py` 装配 DLL → 验证 `dist/` 能独立运行 → 打包。 |

---

*本文随代码演进持续更新。发现描述与实际不符时，以代码为准并修正本文。*
