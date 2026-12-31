# OpenShapeBridge

[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/Platform-Windows%20x64-0078D6.svg)](docs/go-backend.md)

**简体中文** · [English](#openshapebridge-english)

> **把三维模型与二维图纸留在本机，直接查看或转成你需要的格式。**
>
> OpenShapeBridge 是一款**本地优先、零上传**的 3D 模型 / 2D 图纸查看与格式转换工具：内置查看器（`/viewer`）可打开 STEP / STP / STL / OBJ / 3MF / PLY / GLB / IGS / X_T / SAT / 3DM / GLTF / JT / PRT / SLDPRT / SLDASM / IFC / DWG / DXF 及 ZIP / RAR / 7Z 压缩包；模型格式转换把 STL / OBJ / PLY / GLB / GLTF 网格转为 STEP（AP214），支持 IFC（IfcOpenShell 精确内核）与 IGES / STEP / 3DM 重写，并可输出 IGES、STL、VRML、DXF 等格式。解析、三角化、渲染、拓扑重建与写出全部在你的电脑上完成，模型文件不会离开本机。

![OpenShapeBridge 模型格式转换](screenshots/01-workbench.png)

## 目录

1. [项目概述](#1-项目概述)
2. [功能特性](#2-功能特性)
3. [快速开始](#3-快速开始)
4. [安装步骤](#4-安装步骤)
5. [使用说明](#5-使用说明)
6. [配置选项](#6-配置选项)
7. [API 参考](#7-api-参考)
8. [项目结构](#8-项目结构)
9. [常见问题](#9-常见问题)
10. [参与贡献](#10-参与贡献)
11. [许可证与第三方组件](#11-许可证与第三方组件)

## 1. 项目概述

OpenShapeBridge 面向「手里只有 STL / IGES，却要在 CAD 或仿真软件里继续建模、装配、出图」的场景，尤其适合模型涉密、不能把文件上传到在线转换网站的工程师与团队。

| 要点 | 说明 |
| --- | --- |
| 本地优先 | 服务只监听 `127.0.0.1`，严格 CSP 与 Host 白名单，无外链、无遥测；输入副本在转换成功后即删除，其余文件 24 小时后自动清理 |
| 默认后端 | 纯 Go 单二进制：转换引擎、HTTP 服务、串行队列、SSE 与前端页面都在同一个 exe 里，通过 CGO 直连本机 OpenCascade 动态库。旧的 Node.js 后端保留在 `server/`，可随时回退 |
| 诚实的引擎 | 不捆绑、不破解任何商业 CAD 内核。未接入桥接引擎时明确报错，绝不伪造转换结果；未取得认证就如实显示未认证 |
| 稳定优先 | 严格串行队列、每个任务独立子进程、超时强制终止、损坏文件隔离后继续、失败项一键重试 |

工作流程：

```text
浏览器（src/）                    本机服务（go-backend/）                转换子进程（同一 exe --worker）
──────────────                    ────────────────────                ────────────────────────────
Workbench ──► api.ts ──► HTTP ──► │ 安全中间件（Host 白名单 + CSP） │
                │                 │ Manager：串行队列 / 历史 / 清理 │ ──exec──► engine/worker.go
AppContext ◄──SSE── /api/events ◄─│ SSE 广播                      │           ├─ STL/OBJ/PLY/GLB/GLTF ──► 网格读取 ──► 自研 B-Rep 写出器 + 共面合并
                                  └──────────────────────────────┘           ├─ IFC ──► IfcOpenShell 精确内核 / 轻量回退
                                                                              ├─ IGES / STEP ──► CGO ──► OpenCascade DLL
                                                                              ├─ 原生 CAD ──► 本机桥接命令
                                                                              └─ 非 STP 输出 ──► 中间 STEP ──► OCCT 转写
```

三个关键设计：

- **每个任务是一个独立子进程**：引擎崩溃、死循环或吃光内存只影响这一个任务；超时直接终止；主服务与队列不受波及。
- **所有输出都先经过 STEP**：「输入 → STEP」与「STEP → 目标格式」拆成两段，新增输出格式只需写后半段。
- **前端内嵌进 Go 二进制**：双击 exe 就能用，不需要 Node，也不需要先构建前端。

## 2. 功能特性

- **模型查看器（`/viewer`）**：支持 STEP / STP / STL / OBJ / 3MF / PLY / GLB / IGS / X_T / SAT / 3DM / GLTF / JT / PRT / SLDPRT / SLDASM / IFC / DWG / DXF 与 ZIP / RAR / 7Z 压缩包（单文件 ≤ 200 MB、包内 ≤ 50 个文件）；画布内置单行胶囊浮动工具栏（回到原点、测量 M、平移、缩放、背景色、隐藏标注、图层、区域识别、基本信息、包围盒、全屏、设置、分享、收起；收起后精简为常用工具与「更多 »」，容器不够宽时横向滚动），三维模型下方另有底部悬浮 ↺ / ↻ 旋转按钮（点击步进旋转 45°），默认平移（左键平移 / 右键旋转），测量两点距离、框选缩放、区域识别统计（3D 顶点命中率 / 2D 图元与图层分布），2D 图纸另有文档图层列表；设置面板与装配体拆分共用并本地持久化（`osb.viewer.settings.v1`）。
- **内置网格转 STEP**：STL / OBJ / PLY / GLB / GLTF 读出三角面后共用同一套焊点、边拓扑重建、共面合并与封闭流形判定。封闭网格输出实体（`MANIFOLD_SOLID_BREP`），开放网格如实输出曲面壳体并给出质量提示。OBJ / PLY 默认按毫米处理，GLB / GLTF 按 glTF 2.0 规范的米 ×1000 换算为毫米。
- **内置 IFC 精确转换**：链接 IfcOpenShell 0.7.1（本机构建编译 IFC2x3 / IFC4 两个精确几何实现），参数化构件逐实体求解为 B-Rep 并多线程并行；其他 schema 或未编译精确内核时回退轻量 IFC-SPF 解析器（仅面片几何，无面片时明确报错）。
- **9 种输出格式**：STP、IGES、STL、WRL、DXF 由内置引擎直接写出；X_T、SAT、3DM、C4D 通过本机授权桥接引擎写出。
- **IGES / STEP 规范化**：OpenCascade 读取后按 AP214 重新写出，几何不变，顺带校验源文件可读性。
- **内置 3DM 解码**：内置 openNURBS 读取 Rhino 3DM 的 NURBS / B-rep / 挤出 / 网格 / SubD 并转 STEP AP214，无需桥接引擎。
- **原生 CAD 格式**：SLDPRT、SLDASM、PRT、X_T、JT、SAT 由用户自备的合法授权桥接引擎（如 DATKIT CrossManager Advanced）转换，未接入时明确报 `E_BRIDGE_REQUIRED` 并提供接入指引。
- **批量与压缩包导入**：一次最多 24 个文件，支持整个文件夹拖入；ZIP / RAR / 7Z 压缩包自动解包入列（包内不超过 50 个文件）。
- **实时进度与三维预览**：SSE 推送每个任务的阶段与进度；STL 结果可在浏览器内三维预览（three.js）。
- **装配体拆分（`/split`）**：上传 STEP / STP（按产品结构树）或 3MF / OBJ / STL（按可拆解连通壳体）装配体（≤ 150 MB，免费不限次数），一键拆出独立零件文件并逐件预览 / 下载；拆分过程中画布显示整个装配体预览，完成后进入**装配体联动画布**（`OSBPART1` 整体网格 + 每件包围盒 / 质心 / 体积 / 面积）：零件列表、结构树与画布双向联动（选中高亮定位、显示/隐藏、隔离），内置 20 项画布工具（回到原点、旋转、平移、测量 M、模型属性、剖切、结构树、爆炸 NEW、包围盒 OBB/AABB、拖动、局部放大、自由上色、批注 NEW、实时位置、坐标轴、基本信息、模型效果、显示/隐藏、截图、全屏）与「分享」；「爆炸」「批注」带 NEW 角标，收起后精简条为回到原点、旋转、测量 M、结构树、爆炸、批注、分享与「更多 »」；「模型效果」为单行弹层（撤销 + 透明 / 轮廓线 / 线框模式 / 无阴影），画布底部另有悬浮 ↺ / ↻ 旋转按钮（点击步进旋转 45°，与打印风险、查看器三画布一致），「批注」点击模型放置编号标注（可先输入说明文字，支持撤销 / 清空 / 完成）与完整设置面板（背景色、模型颜色、语言、单位、测量小数位（2–5 位）、原点模式、缩放中心、菜单自定义、圆心距显示（d / dmin / dmax）、包围盒默认、预设材料、恢复默认，设置本地持久化）；「模型属性」弹窗分基础属性（体积 / 表面积 / 包围盒 / 包围盒体积 / 预设材料 / 重量，数值可复制）与场景属性（实体数 / 顶点数 / 线条数 / 三角面数），预设材料含 7 种常用材料、切换即重算重量）。
- **单位换算**：STL 源坐标单位可选 mm / cm / m / in，输出统一为毫米。
- **打印风险分析与薄壁检测结果**：`/print-risk` 上传 STEP / STL / 3MF / OBJ（≤ 100 MB），对每个三角面做 BVH 射线壁厚检测并着色低 / 中 / 高风险面片；「薄壁检测结果」给出有无风险、三档壁厚区间数量（`(0, 0.5)` / `(0.5, 1.2)` / `(1.2, 以上)` mm，单位 pcs）、最大 / 最小壁厚与面积 > 1 mm² 的薄壁区域数量；「薄壁区间设置」可调整三档边界与颜色并保存重算（基于壁厚快照，无需重跑射线），结果同步至自包含 HTML 报告。分析完成后的**风险画布**与装配体拆分共用同一套外壳：顶部工具栏（回到原点、旋转、平移、色标图示、测量 M、模型属性、剖切、包围盒、结构树、局部放大、实时位置、坐标轴、基本信息、模型效果、显示/隐藏、截图、全屏；单行胶囊可「« 收起」为常用工具 +「更多 »」）＋画布底部悬浮 ↺ / ↻ 旋转按钮（点击步进旋转 45°，与装配体、查看器三画布一致）＋设置面板（背景色、语言、单位、测量小数位（2–5 位）、原点模式、缩放中心、菜单自定义、圆心距显示（d / dmin / dmax）、包围盒默认、预设材料、恢复默认）＋色标图示（风险三档面数与薄壁区间 pcs）＋按高/中/低风险逐档显隐的风险分层。
- **任务管理**：单个或整批取消、失败项重试（暂存副本已清理的会自动重新上传）、输出目录定位、打包下载 ZIP、任务工作记录。
- **隐私与数据留存**：24 小时自动清理，随时可「一键彻底清除」。
- **稳定不中断**：严格串行队列、每任务独立子进程、180 秒（桥接 300 秒）超时强制终止、损坏文件隔离后继续。

### 输入格式

| 输入格式 | 扩展名 | 引擎 | 说明 |
| --- | --- | --- | --- |
| STL | `.stl` | 内置流式网格转 B-Rep | 二进制 / ASCII；焊点、边拓扑重建、共面合并、封闭流形判定 |
| IGES / IGS | `.igs` `.iges` | OpenCascade 7.9（CGO 直连） | 按源文件的曲面 / 壳体原样转写 |
| STEP / STP | `.step` `.stp` | OpenCascade 7.9（CGO 直连） | 按 AP214 规范化重写 |
| 3DM | `.3dm` | 内置 openNURBS | Rhino NURBS / B-rep / 挤出 / 网格 / SubD |
| OBJ / PLY / GLB / GLTF | `.obj` `.ply` `.glb` `.gltf` | 内置网格读取（OCCT DE / 自研 PLY 解析） | 与 STL 共用网格→STEP 链路；OBJ/PLY 默认毫米，GLB/GLTF 按规范米→毫米；PLY 点云不可转换 |
| IFC | `.ifc` | 内置 IfcOpenShell 精确内核（IFC2x3 / IFC4） | 精确 B-Rep 求解并多线程并行；其他 schema 回退轻量面片解析 |
| 原生 CAD | `.sldprt` `.sldasm` `.prt` `.x_t` `.jt` `.sat` | 本机桥接引擎 | SolidWorks / Creo / NX / Parasolid / JT / ACIS；需已授权的桥接引擎 |
| 压缩包 | `.zip` `.rar` `.7z` | 内置解包 | 包内受支持的模型逐个入列；拒绝加密、嵌套、路径穿越 |

### 输出格式

| 输出格式 | 扩展名 | 方式 | 说明 |
| --- | --- | --- | --- |
| STP | `.stp` | 内置 | STEP AP214；STL 输出为共面合并后的平面 B-Rep |
| IGES | `.igs` | 内置 | OpenCascade 写出 IGES 5.3，单位 mm |
| STL | `.stl` | 内置 | OpenCascade 三角化后写出二进制 STL |
| WRL | `.wrl` | 内置 | VRML 2.0 场景 |
| DXF | `.dxf` | 内置 | 三角网格写出 DXF R12 `3DFACE` 实体 |
| X_T / SAT / 3DM / C4D | `.x_t` `.sat` `.3dm` `.c4d` | 本机授权桥接 | 未接入桥接时明确报错，不生成文件 |

非 STP 输出统一先生成中间 STEP 再转写目标格式；网格类输出按三角面表达，不恢复原始 CAD 的参数化曲面与特征历史。

### 大小与稳定性约束

| 约束 | 默认值 | 行为 |
| --- | --- | --- |
| 单文件上限 | 200 MB | 前端预检 + 服务端流式字节计数双重拦截，超限返回 `413 E_FILE_TOO_LARGE` |
| 大文件提醒 | ≥ 20 MB | 转换前弹出确认框 |
| 三角面上限（STL / OBJ / PLY / GLB / GLTF） | 4,000,000 面 | 可用 `CX_MAX_STL_TRIANGLES` 调整 |
| 单批文件数 | 24 个 | 一次可拖入多个文件或整个文件夹 |
| 压缩包 | 单包 ≤ 200 MB、包内 ≤ 50 个文件、解压总量 ≤ 600 MB | 拒绝加密、嵌套、路径穿越与不支持的格式 |
| 单任务超时 | 180 秒（桥接 300 秒） | 到时强制终止独立子进程，不波及其他任务 |
| 本地数据保留 | 24 小时 | 到期自动清除输入副本、输出与临时文件 |

## 3. 快速开始

不想编译？下载 [v1.1.4 Windows 发行包](https://github.com/hongligongsi/OpenShapeBridge/releases/download/v1.1.4/OpenShapeBridge-v1.1.4-win64.zip)（含 exe 与全部运行期 DLL），解压后双击 `start-openshapebridge.bat` 即可；[全部 Release](https://github.com/hongligongsi/OpenShapeBridge/releases)。

三步完成第一次转换：

1. **启动**：运行 `go-backend/dist/OpenShapeBridge.exe`（或仓库根目录的 `start-openshapebridge.bat`），浏览器打开 <http://127.0.0.1:5178>。端口被占用时会自动顺延，以控制台打印的地址为准。
2. **添加模型**：在「模型格式转换」点击「点击此处」选择文件，或直接拖入 `.stl` / `.igs` / `.step` 等文件；没有现成文件可点内置示例「直齿轮 STL」。
3. **下载结果**：转换自动开始，完成后点击该行的「下载」按钮即可得到 STEP；也可用「输出目录」在文件管理器中定位，或「打包下载 ZIP」。

还没有可执行文件？见下一节「安装步骤」。

## 4. 安装步骤

### 4.1 系统要求

| 项目 | 预编译发行包 | 从源码构建 |
| --- | --- | --- |
| 操作系统 | Windows x64（Windows 10 及以上） | Windows x64（Windows 10 及以上） |
| 运行时 | 无需安装：exe 与同目录的 OpenCascade 运行库 DLL 一起分发 | 不适用 |
| Node.js | 不需要 | 18+（推荐 22），仅用于构建前端与运行测试脚本 |
| Go | 不需要 | 1.22+ |
| C++ 工具链 | 不需要 | MinGW-w64 (UCRT) 的 `g++` |
| OpenCascade | 随包附带运行库 | 7.9 开发包：`include/opencascade` 头文件与 `lib/libTK*.dll.a` 导入库（MSYS2 包 `mingw-w64-ucrt-x86_64-opencascade`） |

### 4.2 获取预编译版本

预编译发行包发布后放在仓库的 [Releases](https://github.com/hongligongsi/OpenShapeBridge/releases) 页面。解压后请保持 `OpenShapeBridge.exe` 与同目录的全部 DLL 在一起，双击即可运行，无需安装任何运行时。

> `go-backend/dist/` 是本机构建产物，不纳入 Git；全新克隆的仓库需要按下一小节从源码构建。

### 4.3 从源码构建

```bash
git clone https://github.com/hongligongsi/OpenShapeBridge.git
cd OpenShapeBridge
npm install          # 安装前端构建与测试依赖
npm run build        # 构建前端（tsc --noEmit && vite build）
npm run build:go     # 同步前端产物到 webdist，编译 go-backend/dist/OpenShapeBridge.exe 并汇集运行库 DLL
npm start            # 启动 Go 版，访问 http://127.0.0.1:5178
```

`build:go` 默认从 `PATH` 查找 `go`；OpenCascade 与 MinGW 的路径可用环境变量覆盖：`GO_EXE`（Go 可执行文件）、`OCCT_ROOT`（OpenCascade 开发包根目录）、`MINGW_BIN`（MinGW-w64 UCRT 的 bin 目录）。构建细节见 [`docs/go-backend.md`](docs/go-backend.md)。

### 4.4 开发模式

修改前端时使用 Vite 热更新 + 旧 Node 后端：

```bash
npm run dev          # Vite：http://127.0.0.1:5173，/api 代理到 127.0.0.1:5178
```

`npm run start:node` 可单独启动 Node 版后端做对照。

### 4.5 Docker 服务器部署

把 Go 完整链路（OCCT + openNURBS 内置）部署到 macOS / Linux / Windows 供团队或公网访问；官方镜像为 `linux/amd64` + `linux/arm64` 多架构，Apple Silicon Mac 原生运行，无需本地编译：

```bash
echo "CX_ALLOW_NO_TOKEN=1" > .env   # 无登录公开部署；或改用 CX_AUTH_TOKEN=随机令牌
docker compose pull && docker compose up -d

# 想从源码自行构建：docker compose up -d --build（首次约 20–40 分钟，OCCT 编译占大头）
```

浏览器打开 `http://localhost:5178`（远程服务器换 `http://<服务器>:5178`），鉴权部署输入 `.env` 里的令牌登录。此时隐私模型如实切换为「文件仅上传到你的服务器处理」，界面文案同步变化；公网开放访问须加 HTTPS 反代并收紧 `CX_ALLOWED_HOSTS`。完整指南（环境变量、备份升级、已知限制）见 [`docs/docker-deployment.md`](docs/docker-deployment.md)。

## 5. 使用说明

> 界面文案目前为简体中文，下文在按钮与栏目名称后的括号内给出英文释义。

### 5.1 模型格式转换

1. **选择设置**：在顶部选择「STL 源坐标单位」（source unit，默认毫米）与「输出格式」（output format，默认 STP）。
2. **添加文件**：点击「点击此处」选择文件，或把文件 / 整个文件夹拖入上传区；也可拖入 ZIP / RAR / 7Z 压缩包。单次最多 24 个文件，单文件不超过 200 MB。
3. **自动转换**：文件上传完成后自动进入串行队列逐个转换，无需再点「开始」。达到 20 MB 的文件会先弹出确认框，可选择「继续转换」或「仅转换较小的文件」。
4. **查看结果**：每一行显示等待 / 转换 / 成功 / 失败 / 已取消状态与进度；成功后可「下载」，STL 结果还可三维「预览」。
5. **不合规的文件**：格式、体积、面数等不满足要求的文件在添加阶段就被拦下，显示在「未加入队列」面板并说明原因，一个字节都不会发给服务端。

![三维预览](screenshots/03-preview.png)

### 5.2 单位与结果类型

- STL 不携带单位。请按建模时使用的单位选择「STL 源坐标单位」；输出统一为毫米并按比例换算（选英寸时坐标放大 25.4 倍）。
- STL 转出的 STEP 是**平面片 B-Rep**：相邻共面三角面合并为一个多边形面，几何与网格一致，但不还原原始参数化 NURBS 曲面与特征历史。
- 封闭网格输出实体；存在开放边、非流形边或法向不一致的网格输出曲面壳体，并附带质量提示。
- IGES / STEP 输入沿用源文件的单位与几何，原样重写。

### 5.3 批量操作

「转换队列」（queue）面板顶部提供：

| 操作 | 说明 |
| --- | --- |
| 取消全部 | 取消所有排队中与转换中的任务，已完成的结果保留；单行也可单独取消 |
| 重试失败项 | 重新排队全部失败任务；服务端暂存副本已被清理的，会用浏览器内存中的源文件自动重新上传 |
| 输出目录 | 在系统文件管理器中打开输出文件所在的目录 |
| 打包下载 ZIP | 把所有已完成任务的输出打成一个 ZIP 下载（至少 2 个结果时显示） |
| 继续转换 | 清掉已结束的条目、清空「未加入队列」提示并回到文件选择状态，准备转换下一批 |
| 清空列表 | 同样清掉已结束的条目，但保留「未加入队列」提示，只是整理列表 |

### 5.4 任务工作记录与隐私页

- **任务工作记录**（`/history`）：全部任务的状态、时间、面数与耗时，可筛选并重新下载。
- **隐私与安全**（`/privacy`）：运行时安全姿态、本地数据占用、认证状态，以及「彻底清除本机数据」——立即删除全部输入副本、输出、临时文件与任务工作记录。

## 6. 配置选项

### 6.1 环境变量

「适用后端」一栏：**两者** = Go 版与 Node 版都读取；**仅 Go** / **仅 Node** = 只有对应后端读取。

| 变量 | 说明 | 默认值 | 适用后端 |
| --- | --- | --- | --- |
| `PORT` | 服务端口；被占用时自动顺延 | `5178` | 两者 |
| `CX_HOST` | 监听地址；服务器 / 容器部署设 `0.0.0.0`，此时必须设置 `CX_AUTH_TOKEN` 或显式豁免 `CX_ALLOW_NO_TOKEN=1` | `127.0.0.1` | 仅 Go |
| `CX_AUTH_TOKEN` | 访问令牌；非空即进入服务器部署模式，API 需携带令牌 | 未设置 | 仅 Go |
| `CX_ALLOW_NO_TOKEN` | 显式无登录公开部署豁免（`1` / `true` / `yes` / `y`）；仅在「非回环监听 + 未设令牌」时生效，启动时打印风险警告 | 关 | 仅 Go |
| `CX_ALLOWED_HOSTS` | Host 头白名单（逗号分隔，支持 `*`）；空 = 仅本机回环 | 空 | 仅 Go |
| `CX_DWG_CONVERTER_CMD` | 外部 DWG 转换器命令模板（需含 `{input}` `{output}`）；未配置时自动探测 PATH 中的 `dwg2dxf` | 自动探测 | 仅 Go |
| `CX_DATA_DIR` | 本地数据目录（输入副本、输出、历史） | 可执行文件同级 `.openshapebridge/` | 两者 |
| `CX_MAX_STL_TRIANGLES` | STL 三角面上限 | `4000000` | 两者 |
| `CX_RETENTION_HOURS` | 数据保留小时数 | `24` | 两者 |
| `CX_CONVERT_TIMEOUT_MS` | 单任务转换超时（毫秒），到时强制终止子进程 | `180000` | 两者 |
| `CX_BRIDGE_TIMEOUT_MS` | 桥接任务超时（毫秒） | `300000` | 两者 |
| `CX_COPLANAR_MERGE` | 设为 `0` 时关闭共面三角面合并 | 开启 | 仅 Go |
| `CX_COPLANAR_COS` | 共面判定：法向夹角余弦阈值，取值 0 到 1，越接近 1 越严格 | `0.9999995` | 仅 Go |
| `CX_COPLANAR_DIST_RATIO` | 共面判定：顶点离公共平面的距离 / 包围盒对角线 | `1e-6` | 仅 Go |
| `CX_BRIDGE_CMD` | 自定义桥接命令模板，必须含 `{input}` `{output}` 占位符 | 未配置 | 两者 |
| `CX_CROSSMANAGER_CMD` | DATKIT CrossManager Advanced CLI 路径；不设则在 `PATH` 中查找 | 未配置 | 两者 |
| `CX_CROSSMANAGER_CONFIG` | CrossManager 的 `dtkConfig.dtk` 文件 | 可执行文件同目录 | 两者 |
| `CX_CROSSMANAGER_SCHEMA` | CrossManager 的 schema 目录 | 可执行文件同目录 | 两者 |
| `CX_BRIDGE_PRT_FORMAT` | `.prt` 文件的来源：`CREO` 或 `UNIGRAPHICS` | `CREO` | 两者 |
| `CX_BRIDGE_TMP` | 桥接临时工作目录的父目录 | 系统临时目录 | 两者 |
| `CX_7ZA_CMD` | 7-Zip `7za.exe` 路径，解 RAR / 7Z 时使用（ZIP 不需要） | 自动查找 | 仅 Go |
| `CX_CERT_FILE` | 认证登记 JSON 的替代路径 | `compliance/certificate.json` | 仅 Go |
| `CX_OPEN` | 设为 `1` 时启动后自动打开浏览器 | 关 | 仅 Node |
| `CX_DEBUG` | 设为非空值时在控制台输出 API 与引擎子进程的调试日志 | 关 | 仅 Node |

### 6.2 桥接引擎

原生 CAD 格式以及 X_T / SAT / 3DM / C4D 输出依赖用户自备、合法授权的本机转换引擎，有两种接入方式：

- `CX_BRIDGE_CMD`：任意自定义命令模板，必须包含 `{input}` 与 `{output}` 占位符；
- `CX_CROSSMANAGER_CMD`：DATKIT CrossManager Advanced CLI，配合 `CX_CROSSMANAGER_CONFIG` / `CX_CROSSMANAGER_SCHEMA`。

完整步骤、占位符与格式映射见 [`docs/bridge-engine.md`](docs/bridge-engine.md)。

## 7. API 参考

### 7.1 基础约定

- Base URL 为 `http://127.0.0.1:5178`（端口以实际启动为准）。默认只绑定回环地址，**不启用 CORS**，并校验 `Host` 请求头（只接受 `127.0.0.1` / `localhost`），因此只能从本机访问。服务器部署模式（`CX_HOST=0.0.0.0`）须配 `CX_AUTH_TOKEN` 令牌，或显式设 `CX_ALLOW_NO_TOKEN=1` 开放无登录上传；配合 `CX_ALLOWED_HOSTS` 与 HTTPS 反代使用，详见 [`docs/docker-deployment.md`](docs/docker-deployment.md)。
- 请求与响应均为 JSON（文件上传、下载与 SSE 除外）。响应都带 `ok` 字段：成功为 `true`；失败为 `false` 并附带 `code` / `message` / `hint`。
- 上传接口的请求体就是文件的原始字节（不是 multipart），文件名通过 `?name=` 查询参数传递。

### 7.2 接口列表

| 方法与路径 | 用途 | 成功状态码 |
| --- | --- | --- |
| `GET /api/health` | 健康检查，返回应用名与版本 | 200 |
| `GET /api/capabilities` | 格式矩阵、各项限额、可选单位、引擎与桥接状态 | 200 |
| `POST /api/files?name=<文件名>` | 流式上传单个文件（≤ 200 MB），返回暂存记录与 SHA-256 | 201 |
| `DELETE /api/files/{id}` | 移除尚未转换的暂存文件 | 200 |
| `POST /api/archive?name=<包名>` | 导入 ZIP / RAR / 7Z 压缩包并逐项校验 | 201 |
| `GET /api/preview?fileId=<文件ID>` | 本机解码并输出预览网格（STL）或 DXF 图纸，失败时返回明确错误码 | 200 |
| `POST /api/convert` | 提交文件 ID 列表、单位与输出格式，创建串行转换任务 | 202 |
| `GET /api/jobs` | 全部任务与队列快照 | 200 |
| `GET /api/jobs/{id}` | 查询单个任务 | 200 |
| `POST /api/jobs/{id}/cancel` | 取消单个任务 | 200 |
| `POST /api/jobs/cancel-all` | 取消整个批次 | 200 |
| `GET /api/jobs/{id}/download` | 下载输出文件（`model/step` 等 MIME，RFC 5987 文件名） | 200 |
| `POST /api/jobs/{id}/reveal` | 在系统文件管理器中定位输出文件 | 200 |
| `GET /api/events` | SSE 实时进度与队列事件 | 200 |
| `GET /api/stats` | 任务统计、实时队列状态与本地数据概览 | 200 |
| `GET /api/security/posture` | 运行时安全姿态、证书状态与本地数据概览 | 200 |
| `POST /api/maintenance/clear` | 一键彻底清除本机输入、输出、临时文件与历史 | 200 |
| `POST /api/print-risk/{id}/thin-wall` | 保存薄壁区间设置（三档边界/颜色与面积阈值），基于壁厚快照重算薄壁检测结果并写回任务结果 | 200 |
| `GET /api/split/{id}/assembly` | 获取拆分整体联动网格（`OSBPART1` 二进制：按零件分组的三角面，供多零件画布联动；旧记录或超限时返回 410 `E_SPLIT_NO_ASSEMBLY`） | 200 |
| `GET /api/work-records` | 聚合格式转换 / 装配体拆分 / 打印风险 / CNC 四类任务记录，按创建时间倒序返回（仅 Go；Node 回退版返回 501） | 200 |

### 7.3 调用示例

上传文件：

```bash
curl -X POST "http://127.0.0.1:5178/api/files?name=part.stl" --data-binary @part.stl
# → {"ok":true,"file":{"id":"<fileId>","name":"part.stl","ext":"stl","size":12345,"sha256":"…"}}
```

提交转换：

```bash
curl -X POST http://127.0.0.1:5178/api/convert \
  -H "Content-Type: application/json" \
  -d '{"fileIds":["<fileId>"],"unit":"mm","outputFormat":"STP"}'
# → 202 {"ok":true,"jobs":[{"id":"<jobId>","status":"queued"}]}
```

`unit` 取 `mm` / `cm` / `m` / `in`；`outputFormat` 取 `STP` / `IGES` / `STL` / `WRL` / `DXF` / `X_T` / `SAT` / `3DM` / `C4D`（可用值以 `GET /api/capabilities` 返回的 `outputFormats` 为准）。

订阅进度并下载：

```bash
curl -N http://127.0.0.1:5178/api/events               # SSE：type 为 hello / job / queue / reset
curl -OJ http://127.0.0.1:5178/api/jobs/<jobId>/download
```

### 7.4 SSE 事件

| `type` | 载荷 | 含义 |
| --- | --- | --- |
| `hello` | `queue`、`serverTime` | 连接建立时推送的第一条，附带队列快照 |
| `job` | `job` | 单个任务的状态更新，按 `id` 合并进本地列表 |
| `queue` | `activeId`、`queued`、`converting` | 队列快照变化 |
| `reset` | 无 | 服务端执行了「彻底清除」，本地列表应全部清空 |

任务状态机：`queued` → `converting` → `done` 或 `error`；任意非终态都可变为 `cancelled`；服务重启后未完成的任务标记为 `error`（`E_INTERRUPTED`）。

### 7.5 错误处理

失败响应统一为 `{"ok":false,"code":"E_XXX","message":"…","hint":"…"}`。HTTP 层常见错误：

| 状态码 | 错误码 | 场景 |
| --- | --- | --- |
| 400 | `E_BAD_REQUEST` / `E_EMPTY_FILE` / `E_UNIT_INVALID` | 请求体不合法、空文件、不支持的单位 |
| 403 | `E_FORBIDDEN_HOST` | `Host` 头不是本机回环地址 |
| 404 | `E_FILE_NOT_FOUND` / `E_JOB_NOT_FOUND` | 暂存文件或任务不存在（可能已被清理） |
| 409 | `E_FILE_IN_USE` / `E_JOB_NOT_CANCELLABLE` | 文件正在队列中不能删除；任务已结束不能取消 |
| 413 | `E_FILE_TOO_LARGE` | 超过 200 MB 上限 |
| 415 | `E_UNSUPPORTED_FORMAT` / `E_ARCHIVE_UNSUPPORTED` | 不支持的文件或压缩包类型 |

转换过程中的失败（如 `E_STL_FORMAT`、`E_MESH_TOO_DENSE`、`E_TIMEOUT`、`E_ENGINE_CRASHED`、`E_BRIDGE_REQUIRED`）不以 HTTP 错误返回，而是写在任务的 `error` 字段里（`code` / `message` / `hint`），通过 SSE 或查询接口获取。错误码一经发布即保持稳定，客户端应按 `code` 分支处理。

## 8. 项目结构

```text
OpenShapeBridge/
├── go-backend/               Go 后端（默认）：纯 Go 单二进制 + CGO OpenCascade
│   ├── cmd/openshapebridge/  主入口：默认启动 HTTP 服务，--worker 进入单任务子进程模式
│   ├── internal/engine/      STL 解析、焊点与边拓扑、共面合并、流式 STEP 写出、校验、IGES（CGO）、桥接
│   ├── internal/server/      路由、Host 白名单与 CSP、流式上传、串行队列、SSE、历史与清理、压缩包
│   └── dist/                 构建产物：OpenShapeBridge.exe + OpenCascade 运行库 DLL（不入库）
├── server/                   旧 Node.js 后端（可回退）
├── src/                      React + TypeScript 前端（pages / components / lib / state）
├── compliance/               认证状态数据源 certificate.json
├── docs/                     全部文档，入口是 docs/README.md
├── public/samples/           内置示例（直齿轮 STL、安装块 IGES）
├── tests/                    Node 版引擎与 API 单元测试 + 固定样本
├── scripts/                  构建 / 启动 / 测试 / 验收脚本
├── screenshots/              端到端测试产生的界面截图
├── licenses/                 第三方依赖许可证全文
├── LICENSE · NOTICE          Apache-2.0 许可证与版权声明
└── 需求文档.md               产品需求文档
```

每个文件与目录的职责、依赖关系与扩展点见 [`docs/project-structure.md`](docs/project-structure.md)。

## 9. 常见问题

**转出来的 STEP 在 CAD 里是一堆三角面，不能改尺寸？**
这是预期行为。STL 只保存三角网格，不含原始 CAD 的曲面、约束与特征历史；本软件把网格封装为 B-Rep 实体，不是从网格重建参数化模型。需要可编辑特征请回到原始 CAD 文件。

**STL 导入后尺寸不对？**
STL 不携带单位。请按建模时使用的单位选择「STL 源坐标单位」；输出统一为毫米并按比例换算。

**为什么 SLDPRT / X_T 转不了？**
这些是商业 CAD 的专有格式，开源内核无法解码。需要在本机接入拥有合法授权的转换引擎，方法见 [`docs/bridge-engine.md`](docs/bridge-engine.md)。本软件不捆绑也不破解任何商业内核。

**转出的 STEP 是「曲面壳体」而不是「实体」？**
源网格有开放边、非流形边或法向不一致的面，无法构成封闭实体。软件如实输出壳体并给出提示，请在建模软件中修补网格后重试。

**能部署到服务器给团队用吗？**
可以。本地运行默认只监听 `127.0.0.1`；团队共享可用 Docker Compose 部署（`CX_HOST=0.0.0.0`），推荐配合 `CX_AUTH_TOKEN` 与 HTTPS 反代；刻意完全公开的部署需显式设置 `CX_ALLOW_NO_TOKEN=1`，启动时会有风险警告。无令牌且无豁免时服务拒绝以非回环地址启动，详见 [`docs/docker-deployment.md`](docs/docker-deployment.md)。

更多问题见 [`README.md`](README.md) 的「常见问题」与「已知限制」两节。

## 10. 参与贡献

欢迎提交 Issue 与 Pull Request。提交前请阅读本节约定。

### 10.1 报告问题

请在 [Issues](https://github.com/hongligongsi/OpenShapeBridge/issues) 中提供：

- 软件版本（`GET /api/health` 返回的 `version`）与操作系统版本；
- 输入文件的格式与大小（**请勿附上涉密模型**，描述格式与面数即可）；
- 复现步骤、界面提示或错误码（`E_XXX`）、浏览器控制台与服务端的输出；
- 期望结果与实际结果。

### 10.2 提交代码

1. Fork 仓库并新建分支（`feat/xxx`、`fix/xxx`、`docs/xxx`）。
2. 修改代码并补齐对应测试，在本地运行全部检查（见下表）。
3. 提交信息沿用现有约定：`feat:` / `fix:` / `docs:` / `chore:` 前缀加中文摘要，例如 `fix(engine): 修复 occt.go 的 CGO 前言编译错误`。
4. 向 `main` 发起 Pull Request，说明改动动机、验证方式与结果。项目目前没有 CI，请在 PR 中贴出测试输出。

| 检查项 | 命令 | 说明 |
| --- | --- | --- |
| 类型检查 + 前端构建 | `npm run build` | `tsc --noEmit && vite build` |
| Go 二进制 | `npm run build:go` | 编译 exe；`test:go` 的接口测试依赖它 |
| Go 单测 + 接口回归 | `npm run test:go` | 引擎单测 + HTTP 接口（子进程转换、上传限额、取消、压缩包、桥接） |
| Node 版单测 | `npm test` | Node 版引擎与 API 测试 |
| 浏览器端到端 | `npm run e2e` | 界面流程测试，默认拉起 Go 版 |
| 代表性样本验收 | `npm run acceptance` | 生成 `docs/acceptance-results.json` |

### 10.3 开发约定

- **契约同步**：后端改了任何接口字段，必须同步修改 `src/types.ts`（前后端唯一的接口契约文件），`npm run build` 会在编译期暴露不一致。
- **安全姿态不可削弱**：本地默认只绑定 `127.0.0.1`，不开 CORS、不加遥测、不引入外部资源；非回环监听必须配 `CX_AUTH_TOKEN` 或显式 `CX_ALLOW_NO_TOKEN=1` 豁免，绝不静默裸奔；不得伪造转换结果或认证状态。
- **不捆绑、不破解商业内核**：新格式只有在完成识别、实现、验证、错误提示与兼容性测试之后，才能在界面中呈现为可用。
- **注释与文档**：核心模块、公共函数与关键逻辑要有中文注释；新增或移动文件、格式支持变化时，同步更新 `docs/project-structure.md` 与 `docs/format-matrix.md`（文档索引见 [`docs/README.md`](docs/README.md)）。
- **个人数据不入库**：本机测试模型（`text/`）与会话文件（`*.miora`）已列入 `.gitignore`，请勿提交。
- **行尾**：仓库使用 `core.autocrlf=true`，工作区为 CRLF；格式化 Go 文件时先转 LF、再 `gofmt`、再转回，避免整文件的行尾噪音。

## 11. 许可证与第三方组件

- 项目自身采用 **[Apache License 2.0](LICENSE)**，版权声明见 [`NOTICE`](NOTICE)。
- 第三方组件（OpenCascade、React、Vite、three.js 等）的清单与许可证见 [`docs/third-party-notices.md`](docs/third-party-notices.md) 与 [`licenses/`](licenses/)。其中 OpenCascade 依据 **LGPL 2.1 + Open CASCADE Exception 1.0** 使用，本项目未修改其二进制，仅按依赖闭包裁剪后原样再分发。
- SolidWorks、Creo、NX、Parasolid、JT、ACIS、DATKIT CrossManager 等均为各自权利人的商标或产品名称，本项目与之无隶属关系。
- 本软件按 ISO/IEC 27001 与 ISO/IEC 27701 的控制域设计并完成自评，但**尚未取得第三方认证证书**；认证状态以 [`compliance/certificate.json`](compliance/certificate.json) 为唯一数据源。详见 [`SECURITY.md`](SECURITY.md)。

---

# OpenShapeBridge (English)

[简体中文](#openshapebridge) · **English**

> **Keep your 3D models on your own machine and turn them into the format you need.**
>
> OpenShapeBridge is a **local-first, zero-upload** 3D model format converter. Its core direction is converting STL meshes to STEP (AP214); it also normalizes IGES / STEP files and can export IGES, STL, VRML, DXF and other formats. Parsing, topology rebuilding, writing and previewing all happen on your computer — model files never leave it.

## Contents

1. [Overview](#1-overview)
2. [Features](#2-features)
3. [Quick Start](#3-quick-start)
4. [Installation](#4-installation)
5. [Usage](#5-usage)
6. [Configuration](#6-configuration)
7. [API Reference](#7-api-reference)
8. [Project Structure](#8-project-structure)
9. [FAQ](#9-faq)
10. [Contributing](#10-contributing)
11. [License and Third-Party Components](#11-license-and-third-party-components)

## 1. Overview

OpenShapeBridge is built for the situation of "all I have is an STL / IGES file, but I need to keep modeling, assembling and drafting in CAD or simulation software". It is especially suited to engineers and teams whose models are confidential and must not be uploaded to online conversion websites.

| Highlight | Details |
| --- | --- |
| Local-first | The service binds to `127.0.0.1` only, with a strict CSP and Host allow-list — no external links, no telemetry. The input copy is deleted as soon as a conversion succeeds; remaining files are cleaned up automatically after 24 hours |
| Default backend | A single Go binary: the conversion engine, HTTP service, serial queue, SSE and the web UI all live in one exe, talking to the local OpenCascade shared libraries through CGO. The legacy Node.js backend is kept in `server/` as a fallback |
| An honest engine | No commercial CAD kernel is bundled or cracked. Without a bridge engine the software fails explicitly instead of faking a result; without a certificate it says so |
| Stability first | A strict serial queue, an isolated subprocess per task, forced termination on timeout, corrupt files quarantined while the batch continues, one-click retry for failed items |

How it works:

```text
Browser (src/)                      Local service (go-backend/)             Worker subprocess (same exe, --worker)
──────────────                      ──────────────────────────             ────────────────────────────────────
Workbench ──► api.ts ──► HTTP ──►   │ Security middleware (Host + CSP) │
                │                   │ Manager: serial queue / history │ ──exec──► engine/worker.go
AppContext ◄──SSE── /api/events ◄── │ SSE broadcast                   │           ├─ STL/OBJ/PLY/GLB/GLTF ──► mesh reader ──► built-in B-Rep writer + coplanar merge
                                    └────────────────────────────────┘           ├─ IFC ──► IfcOpenShell exact kernel / lightweight fallback
                                                                                 ├─ IGES / STEP ──► CGO ──► OpenCascade DLL
                                                                                 ├─ Native CAD ───► local bridge command
                                                                                 └─ Non-STP out ──► intermediate STEP ──► OCCT
```

Three key design decisions:

- **Every task runs as an isolated subprocess.** A crashing engine, an infinite loop or exhausted memory affects only that one task; on timeout the process is simply killed; the main service and the queue are unaffected.
- **Every output goes through STEP first.** "Input → STEP" and "STEP → target format" are two separate stages, so adding an output format only means writing the second half.
- **The web UI is embedded in the Go binary.** Double-click the exe and it works — no Node.js, no separate frontend build.

## 2. Features

- **Model viewer (`/viewer`)**: opens STEP / STP / STL / OBJ / 3MF / PLY / GLB / IGS / X_T / SAT / 3DM / GLTF / JT / PRT / SLDPRT / SLDASM / IFC / DWG / DXF and ZIP / RAR / 7Z archives (≤ 200 MB per file, ≤ 50 files per archive). The canvas ships a single-row pill toolbar (home, measure M, pan, zoom, background colour, hide annotations, layers, region inspect, basic info, bounding box, fullscreen, settings, share, collapse; collapsing keeps the key tools plus “More »”, and the pill scrolls horizontally when the container is narrow). Pan is the default tool (left-drag pans, right-drag orbits); measure shows the distance between two picked points, zoom box-selects an area, region inspect reports 3D vertex hit rate or 2D entity and layer distribution, and 2D drawings add a document layer list. The settings panel is shared with the assembly split page and persisted locally (`osb.viewer.settings.v1`).
- **Built-in mesh → STEP**: STL / OBJ / PLY / GLB / GLTF read triangles and share the same vertex welding, edge-topology rebuilding, coplanar merging and watertight-manifold detection. A closed mesh yields a solid (`MANIFOLD_SOLID_BREP`); an open mesh honestly yields a surface shell plus a quality hint. OBJ / PLY are treated as millimetres by default; GLB / GLTF follow the glTF 2.0 metre convention and are scaled ×1000 to millimetres.
- **Built-in exact IFC conversion**: links IfcOpenShell 0.7.1 (this build compiles the IFC2x3 / IFC4 exact geometry implementations); parametric elements are solved to B-Rep per entity in parallel across threads. Other schemas or builds without the exact kernel fall back to the lightweight IFC-SPF parser (faceted geometry only; parametric files without facets fail explicitly).
- **9 output formats**: STP, IGES, STL, WRL and DXF are written by the built-in engine; X_T, SAT, 3DM and C4D are written through a locally licensed bridge engine.
- **IGES / STEP normalization**: OpenCascade reads the file and rewrites it as AP214 with unchanged geometry, verifying along the way that the source file is readable.
- **Built-in 3DM decoding**: openNURBS reads Rhino NURBS / B-rep / extrusions / meshes / SubD from `.3dm` and writes STEP AP214 without any bridge engine.
- **Native CAD formats**: SLDPRT, SLDASM, PRT, X_T, JT and SAT are converted by a bridge engine you own and are licensed to use (for example DATKIT CrossManager Advanced). Without one, the task fails explicitly with `E_BRIDGE_REQUIRED` and a setup guide.
- **Batch and archive import**: up to 24 files at a time, including whole folders; ZIP / RAR / 7Z archives are unpacked and queued automatically (at most 50 files per archive).
- **Live progress and 3D preview**: SSE pushes the stage and progress of every task; STL results can be previewed in 3D in the browser (three.js).
- **Assembly splitting (`/split`)**: upload a STEP / STP assembly (split by product structure tree) or a 3MF / OBJ / STL model (split by connected shells) up to 150 MB, free and unlimited; one click produces independent part files with per-part preview and download. While splitting, the canvas previews the whole assembly; afterwards it switches to the linked **assembly canvas** (`OSBPART1` whole-assembly mesh plus per-part bounding box / centroid / volume / area): the part list, structure tree and canvas are linked both ways (select to highlight and focus, show/hide, isolate), with 20 canvas tools (home, rotate, pan, measure M, model properties, section plane, structure tree, explode NEW, bounding box OBB/AABB, drag, area zoom, free painting, annotate NEW, live coordinates, axes, basic info, model effects, show/hide, screenshot, fullscreen) plus “Share”; explode and annotate carry NEW badges, collapsing keeps home / rotate / measure / structure tree / explode / annotate / share plus “More »”; the model-effects popup offers undo + transparent / outline / wireframe / no shading, and annotate drops numbered pins on the model (type an optional note first; undo / clear / finish supported) and a full settings panel (background colour, model colour, language, unit, measurement decimals (2–5), origin mode, zoom centre, toolbar mode, center-distance display (d / dmin / dmax), default bounding box, material preset, restore defaults) persisted locally. The **Model properties** dialog has two groups: basic properties (volume, surface area, bounding box, bounding-box volume, material preset, weight — each value copyable) and scene properties (solids, vertices, lines, triangles); the material preset dropdown ships 7 common materials (aluminium, carbon steel, stainless steel, copper, brass, ABS, nylon PA12) and recalculates weight on change.
- **Unit conversion**: choose the STL source unit from mm / cm / m / in; output is always in millimetres.
- **Print-risk analysis and thin-wall results**: `/print-risk` accepts STEP / STL / 3MF / OBJ (≤ 100 MB), measures per-triangle wall thickness with BVH ray casting and colours low / medium / high-risk faces. The "thin-wall results" card reports risk presence, region counts (`pcs`) in three bands `(0, 0.5)` / `(0.5, 1.2)` / `(1.2, above)` mm, maximum / minimum wall thickness and the number of thin-wall regions with area > 1 mm². Band boundaries and colours can be edited in the "thin-wall interval settings" dialog and recomputed instantly from a saved thickness snapshot without re-running ray casting; results are mirrored in the self-contained HTML report. The completed **risk canvas** shares the same shell as the assembly split page: top toolbar (home, rotate, pan, colour legend, measure M, model properties, section plane, bounding box, structure tree, area zoom, live coordinates, axes, basic info, model effects, show/hide, screenshot, fullscreen; the single-row pill can be collapsed to the key tools + “More »”), settings panel (background colour, language, unit, measurement decimals (2–5), origin mode, zoom anchor, toolbar mode, center-distance display (d / dmin / dmax), default bounding box, material preset, restore defaults), a colour legend (face counts per risk band and pcs per thin-wall band) and risk layers that can be shown or hidden band by band.
- **Task management**: cancel a task or the whole batch, retry failed items (automatically re-uploading files whose staged copy was already cleaned up), reveal the output folder, download all outputs as a ZIP, and a conversion history.
- **Privacy and data retention**: automatic cleanup after 24 hours, plus a one-click "erase everything" action at any time.
- **Uninterrupted batch runs**: strict serial queue, an isolated subprocess per task, forced termination after 180 s (300 s for bridged tasks), corrupt files quarantined while the batch continues.

### Input formats

| Input | Extensions | Engine | Notes |
| --- | --- | --- | --- |
| STL | `.stl` | Built-in streaming mesh-to-B-Rep | Binary / ASCII; vertex welding, edge-topology rebuilding, coplanar merge, watertight-manifold detection |
| IGES / IGS | `.igs` `.iges` | OpenCascade 7.9 (direct CGO binding) | Surfaces / shells are rewritten as they appear in the source |
| STEP / STP | `.step` `.stp` | OpenCascade 7.9 (direct CGO binding) | Normalized rewrite as AP214 |
| 3DM | `.3dm` | Built-in openNURBS | Rhino NURBS / B-rep / extrusions / meshes / SubD |
| OBJ / PLY / GLB / GLTF | `.obj` `.ply` `.glb` `.gltf` | Built-in mesh readers (OCCT DE / own PLY parser) | Share the mesh → STEP pipeline with STL; OBJ / PLY default to millimetres, GLB / GLTF use the glTF metre convention; PLY point clouds cannot be converted |
| IFC | `.ifc` | Built-in IfcOpenShell exact kernel (IFC2x3 / IFC4) | Exact B-Rep solving with multi-threaded iterator; other schemas fall back to the lightweight faceted parser |
| Native CAD | `.sldprt` `.sldasm` `.prt` `.x_t` `.jt` `.sat` | Local bridge engine | SolidWorks / Creo / NX / Parasolid / JT / ACIS; requires a licensed bridge engine |
| Archives | `.zip` `.rar` `.7z` | Built-in unpacking | Supported models inside are queued one by one; encrypted, nested and path-traversal entries are rejected |

### Output formats

| Output | Extension | Method | Notes |
| --- | --- | --- | --- |
| STP | `.stp` | Built-in | STEP AP214; STL input becomes a planar B-Rep after coplanar merge |
| IGES | `.igs` | Built-in | Written by OpenCascade as IGES 5.3, unit mm |
| STL | `.stl` | Built-in | Triangulated by OpenCascade and written as binary STL |
| WRL | `.wrl` | Built-in | VRML 2.0 scene |
| DXF | `.dxf` | Built-in | Triangle mesh written as DXF R12 `3DFACE` entities |
| X_T / SAT / 3DM / C4D | `.x_t` `.sat` `.3dm` `.c4d` | Locally licensed bridge | Fails explicitly without a bridge engine; no file is produced |

Every non-STP output is produced by first generating an intermediate STEP and then rewriting it into the target format. Mesh-type outputs are expressed as triangles and do not restore the parametric surfaces or feature history of the original CAD.

### Size and stability limits

| Limit | Default | Behaviour |
| --- | --- | --- |
| Max file size | 200 MB | Enforced twice — a front-end pre-check and a streaming byte count on the server; oversized files get `413 E_FILE_TOO_LARGE` |
| Large-file prompt | ≥ 20 MB | A confirmation dialog is shown before converting |
| Max triangle count (STL / OBJ / PLY / GLB / GLTF) | 4,000,000 | Adjustable with `CX_MAX_STL_TRIANGLES` |
| Files per batch | 24 | Several files or a whole folder can be dropped at once |
| Archives | ≤ 200 MB per archive, ≤ 50 files inside, ≤ 600 MB extracted | Encrypted, nested, path-traversal and unsupported entries are rejected |
| Per-task timeout | 180 s (300 s for bridged tasks) | The isolated subprocess is force-terminated; other tasks are unaffected |
| Local data retention | 24 hours | Input copies, outputs and temporary files are removed when the period expires |

## 3. Quick Start

Prefer not to build? Download the [v1.1.4 Windows release package](https://github.com/hongligongsi/OpenShapeBridge/releases/download/v1.1.4/OpenShapeBridge-v1.1.4-win64.zip) (executable plus all runtime DLLs), unzip and double-click `start-openshapebridge.bat`; [all releases](https://github.com/hongligongsi/OpenShapeBridge/releases).

Three steps to your first conversion:

1. **Start** `go-backend/dist/OpenShapeBridge.exe` (or `start-openshapebridge.bat` in the repository root) and open <http://127.0.0.1:5178> in your browser. If the port is taken the service moves to the next free one — the console prints the actual address.
2. **Add a model**: on the workbench click 「点击此处」 to pick a file, or simply drop `.stl` / `.igs` / `.step` files onto the page. No file at hand? Try the built-in sample 「直齿轮 STL」 (spur gear).
3. **Download the result**: conversion starts automatically. Once the row shows as done, click its 「下载」 (download) button to get the STEP file; you can also use 「输出目录」 to reveal the output folder or 「打包下载 ZIP」 to download everything as a ZIP.

No executable yet? See Installation below.

## 4. Installation

### 4.1 Requirements

| Item | Prebuilt package | Build from source |
| --- | --- | --- |
| OS | Windows x64 (Windows 10 or later) | Windows x64 (Windows 10 or later) |
| Runtime | None to install: the exe ships together with the OpenCascade runtime DLLs in the same folder | Not applicable |
| Node.js | Not required | 18+ (22 recommended), only for building the frontend and running the test scripts |
| Go | Not required | 1.22+ |
| C++ toolchain | Not required | `g++` from MinGW-w64 (UCRT) |
| OpenCascade | Runtime libraries included | 7.9 development package: `include/opencascade` headers and `lib/libTK*.dll.a` import libraries (MSYS2 package `mingw-w64-ucrt-x86_64-opencascade`) |

### 4.2 Getting the prebuilt package

Prebuilt packages, once published, are available on the repository's [Releases](https://github.com/hongligongsi/OpenShapeBridge/releases) page. After unpacking, keep `OpenShapeBridge.exe` together with all the DLLs in the same folder, then double-click it. No runtime needs to be installed.

> `go-backend/dist/` is a local build artifact and is not committed to Git; a fresh clone must be built from source as described next.

### 4.3 Build from source

```bash
git clone https://github.com/hongligongsi/OpenShapeBridge.git
cd OpenShapeBridge
npm install          # frontend build and test dependencies
npm run build        # build the frontend (tsc --noEmit && vite build)
npm run build:go     # sync the frontend into webdist, compile go-backend/dist/OpenShapeBridge.exe and gather the runtime DLLs
npm start            # start the Go build and open http://127.0.0.1:5178
```

`build:go` looks for `go` on `PATH` by default. The OpenCascade and MinGW locations can be overridden with environment variables: `GO_EXE` (the Go executable), `OCCT_ROOT` (root of the OpenCascade development package) and `MINGW_BIN` (the bin directory of MinGW-w64 UCRT). See [`docs/go-backend.md`](docs/go-backend.md) for build details.

### 4.4 Development mode

When working on the frontend, use Vite hot reload together with the legacy Node backend:

```bash
npm run dev          # Vite at http://127.0.0.1:5173, proxying /api to 127.0.0.1:5178
```

`npm run start:node` starts the Node backend on its own for side-by-side comparison.

## 5. Usage

> The interface is currently available in Simplified Chinese only. English glosses for buttons and panels are given in parentheses below.

### 5.1 Workbench

1. **Choose your settings**: at the top, pick the 「STL 源坐标单位」 (STL source unit, millimetres by default) and the 「输出格式」 (output format, STP by default).
2. **Add files**: click 「点击此处」 to pick files, or drop files / a whole folder onto the upload area. ZIP / RAR / 7Z archives work too. Up to 24 files at a time, 200 MB each.
3. **Automatic conversion**: as soon as a file has uploaded it enters the serial queue and is converted in turn — there is no separate "Start" button. Files of 20 MB or more trigger a confirmation dialog first, where you can choose 「继续转换」 (continue) or convert only the smaller files.
4. **Check the results**: each row shows its state — waiting, converting, done, failed or cancelled — along with progress. Finished rows offer 「下载」 (download); STL results also offer a 3D 「预览」 (preview).
5. **Rejected files**: files that fail the format, size or triangle-count checks are stopped at the add stage, listed in the 「未加入队列」 (not queued) panel with the reason, and never sent to the service.

![3D preview](screenshots/03-preview.png)

### 5.2 Units and result types

- STL carries no unit. Pick the 「STL 源坐标单位」 that matches the unit the model was drawn in; output is always in millimetres with coordinates scaled accordingly (choosing inches scales coordinates by 25.4).
- A STEP produced from STL is a **planar-facet B-Rep**: adjacent coplanar triangles are merged into one polygonal face. The geometry matches the mesh, but the original parametric NURBS surfaces and feature history are not restored.
- A closed mesh yields a solid. A mesh with open edges, non-manifold edges or inconsistent normals yields a surface shell together with a quality hint.
- IGES / STEP input keeps the source file's units and geometry and is rewritten as is.

### 5.3 Batch actions

The header of the 「转换队列」 (queue) panel offers:

| Action | What it does |
| --- | --- |
| 「取消全部」 (cancel all) | Cancels every queued and converting task; finished results are kept. Individual rows can be cancelled on their own |
| 「重试失败项」 (retry failed) | Re-queues every failed task. If the server-side staged copy has already been cleaned up, the source file still held in browser memory is uploaded again automatically |
| 「输出目录」 (output folder) | Opens the folder that holds the output files in the system file manager |
| 「打包下载 ZIP」 (download as ZIP) | Packs the outputs of all finished tasks into one ZIP (shown once there are at least 2 results) |
| 「继续转换」 (continue converting) | Removes finished rows, clears the "not queued" panel and returns to the file-selection state, ready for the next batch |
| 「清空列表」 (clear list) | Also removes finished rows, but keeps the "not queued" panel — it only tidies the list |

### 5.4 History and privacy pages

- **History** (`/history`): state, time, face count and duration of every task, with filtering and re-download.
- **Privacy and security** (`/privacy`): the runtime security posture, local disk usage and certification status, plus 「彻底清除本机数据」 (erase local data) — immediately deletes every input copy, output, temporary file and history record.

## 6. Configuration

### 6.1 Environment variables

The "Backend" column: **both** = read by the Go build and the Node build alike; **Go only** / **Node only** = read by that backend alone.

| Variable | Description | Default | Backend |
| --- | --- | --- | --- |
| `PORT` | Service port; moves to the next free port if taken | `5178` | both |
| `CX_HOST` | Bind address; use `0.0.0.0` for server/container deployments, which then requires `CX_AUTH_TOKEN` or the explicit opt-out `CX_ALLOW_NO_TOKEN=1` | `127.0.0.1` | Go only |
| `CX_AUTH_TOKEN` | Access token; setting it enables server deployment mode and requires the token on API calls | not set | Go only |
| `CX_ALLOW_NO_TOKEN` | Explicit opt-out for public no-login deployment (`1` / `true` / `yes` / `y`); effective only with a non-loopback bind and no token, prints a risk warning at startup | off | Go only |
| `CX_ALLOWED_HOSTS` | Host header allow-list (comma-separated, `*` supported); empty = loopback only | empty | Go only |
| `CX_DWG_CONVERTER_CMD` | External DWG converter template (needs `{input}` and `{output}`); if unset, auto-detects `dwg2dxf` on `PATH` | auto-detected | Go only |
| `CX_DATA_DIR` | Local data directory (input copies, outputs, history) | `.openshapebridge/` next to the executable | both |
| `CX_MAX_STL_TRIANGLES` | Maximum STL triangle count | `4000000` | both |
| `CX_RETENTION_HOURS` | Data retention in hours | `24` | both |
| `CX_CONVERT_TIMEOUT_MS` | Per-task conversion timeout in milliseconds; the subprocess is force-terminated when it elapses | `180000` | both |
| `CX_BRIDGE_TIMEOUT_MS` | Timeout in milliseconds for bridged tasks | `300000` | both |
| `CX_COPLANAR_MERGE` | Set to `0` to disable coplanar triangle merging | enabled | Go only |
| `CX_COPLANAR_COS` | Coplanarity test: cosine threshold for the angle between normals, from 0 to 1 — closer to 1 is stricter | `0.9999995` | Go only |
| `CX_COPLANAR_DIST_RATIO` | Coplanarity test: vertex distance from the shared plane ÷ bounding-box diagonal | `1e-6` | Go only |
| `CX_BRIDGE_CMD` | Custom bridge command template; must contain the `{input}` and `{output}` placeholders | not set | both |
| `CX_CROSSMANAGER_CMD` | Path to the DATKIT CrossManager Advanced CLI; if unset it is looked up on `PATH` | not set | both |
| `CX_CROSSMANAGER_CONFIG` | CrossManager's `dtkConfig.dtk` file | next to the executable | both |
| `CX_CROSSMANAGER_SCHEMA` | CrossManager's schema directory | next to the executable | both |
| `CX_BRIDGE_PRT_FORMAT` | Origin of `.prt` files: `CREO` or `UNIGRAPHICS` | `CREO` | both |
| `CX_BRIDGE_TMP` | Parent directory for bridge temporary work directories | system temp directory | both |
| `CX_7ZA_CMD` | Path to 7-Zip's `7za.exe`, used for RAR / 7Z (not needed for ZIP) | auto-detected | Go only |
| `CX_CERT_FILE` | Alternative path to the certification registry JSON | `compliance/certificate.json` | Go only |
| `CX_OPEN` | Set to `1` to open the browser automatically after start | off | Node only |
| `CX_DEBUG` | Set to any non-empty value to print API and engine-subprocess debug logs to the console | off | Node only |

### 6.2 Bridge engine

Native CAD formats and the X_T / SAT / 3DM / C4D outputs rely on a local conversion engine that you own and are licensed to use. There are two ways to hook one up:

- `CX_BRIDGE_CMD`: any custom command template that contains the `{input}` and `{output}` placeholders;
- `CX_CROSSMANAGER_CMD`: the DATKIT CrossManager Advanced CLI, together with `CX_CROSSMANAGER_CONFIG` / `CX_CROSSMANAGER_SCHEMA`.

Full steps, placeholders and the format mapping are in [`docs/bridge-engine.md`](docs/bridge-engine.md).

## 7. API Reference

### 7.1 Conventions

- The base URL is `http://127.0.0.1:5178` (the port is whatever the service actually started on). By default the service binds to the loopback address only, **enables no CORS**, and validates the `Host` header (only `127.0.0.1` / `localhost` are accepted), so it is reachable from the local machine only. Server deployment (`CX_HOST=0.0.0.0`) requires `CX_AUTH_TOKEN`, or an explicit `CX_ALLOW_NO_TOKEN=1` opt-out for public no-login uploads; combine with `CX_ALLOWED_HOSTS` and an HTTPS reverse proxy — see [`docs/docker-deployment.md`](docs/docker-deployment.md).
- Requests and responses are JSON (except file upload, download and SSE). Every response carries an `ok` field: `true` on success; `false` on failure, accompanied by `code` / `message` / `hint`.
- The upload endpoints take the raw file bytes as the request body (not multipart); the file name is passed in the `?name=` query parameter.

### 7.2 Endpoints

| Method and path | Purpose | Success status |
| --- | --- | --- |
| `GET /api/health` | Health check; returns the app name and version | 200 |
| `GET /api/capabilities` | Format matrix, every limit, available units, engine and bridge status | 200 |
| `POST /api/files?name=<file name>` | Stream-upload a single file (≤ 200 MB); returns the staged record with its SHA-256 | 201 |
| `DELETE /api/files/{id}` | Remove a staged file that has not been converted yet | 200 |
| `POST /api/archive?name=<archive name>` | Import a ZIP / RAR / 7Z archive and validate it entry by entry | 201 |
| `GET /api/preview?fileId=<file id>` | Decode locally and return a preview mesh (STL) or DXF drawing; failures carry explicit error codes | 200 |
| `POST /api/convert` | Submit file IDs, the unit and the output format; creates serial conversion jobs | 202 |
| `GET /api/jobs` | All jobs plus a queue snapshot | 200 |
| `GET /api/jobs/{id}` | Query a single job | 200 |
| `POST /api/jobs/{id}/cancel` | Cancel a single job | 200 |
| `POST /api/jobs/cancel-all` | Cancel the whole batch | 200 |
| `GET /api/jobs/{id}/download` | Download the output file (`model/step` and similar MIME types, RFC 5987 file name) | 200 |
| `POST /api/jobs/{id}/reveal` | Reveal the output file in the system file manager | 200 |
| `GET /api/events` | SSE stream of live progress and queue events | 200 |
| `GET /api/stats` | Job statistics, live queue state and a local data overview | 200 |
| `GET /api/security/posture` | Runtime security posture, certificate status and local data overview | 200 |
| `POST /api/maintenance/clear` | Erase all local inputs, outputs, temporary files and history in one go | 200 |
| `POST /api/print-risk/{id}/thin-wall` | Save thin-wall interval settings (three band boundaries/colours and area threshold), recompute thin-wall results from the saved thickness snapshot and persist them into the job result | 200 |
| `GET /api/split/{id}/assembly` | Fetch the whole-assembly linked mesh (`OSBPART1` binary: triangles grouped by part for the multi-part canvas; legacy records or over-limit meshes return 410 `E_SPLIT_NO_ASSEMBLY`) | 200 |
| `GET /api/work-records` | Aggregate task records from conversion, assembly splitting, print-risk and CNC analysis in reverse chronological order (Go only; the Node fallback returns 501) | 200 |

### 7.3 Examples

Upload a file:

```bash
curl -X POST "http://127.0.0.1:5178/api/files?name=part.stl" --data-binary @part.stl
# → {"ok":true,"file":{"id":"<fileId>","name":"part.stl","ext":"stl","size":12345,"sha256":"…"}}
```

Submit a conversion:

```bash
curl -X POST http://127.0.0.1:5178/api/convert \
  -H "Content-Type: application/json" \
  -d '{"fileIds":["<fileId>"],"unit":"mm","outputFormat":"STP"}'
# → 202 {"ok":true,"jobs":[{"id":"<jobId>","status":"queued"}]}
```

`unit` is one of `mm` / `cm` / `m` / `in`; `outputFormat` is one of `STP` / `IGES` / `STL` / `WRL` / `DXF` / `X_T` / `SAT` / `3DM` / `C4D` (the authoritative list is `outputFormats` from `GET /api/capabilities`).

Follow progress and download:

```bash
curl -N http://127.0.0.1:5178/api/events               # SSE: type is hello / job / queue / reset
curl -OJ http://127.0.0.1:5178/api/jobs/<jobId>/download
```

### 7.4 SSE events

| `type` | Payload | Meaning |
| --- | --- | --- |
| `hello` | `queue`, `serverTime` | The first event pushed when the connection opens, carrying a queue snapshot |
| `job` | `job` | A state update for one job; merge it into the local list by `id` |
| `queue` | `activeId`, `queued`, `converting` | The queue snapshot changed |
| `reset` | none | The server ran "erase everything"; the local list should be cleared |

Job state machine: `queued` → `converting` → `done` or `error`; any non-terminal state may become `cancelled`; jobs that were unfinished when the service restarted are marked `error` (`E_INTERRUPTED`).

### 7.5 Errors

Failure responses all have the form `{"ok":false,"code":"E_XXX","message":"…","hint":"…"}`. Common HTTP-level errors:

| Status | Codes | Situation |
| --- | --- | --- |
| 400 | `E_BAD_REQUEST` / `E_EMPTY_FILE` / `E_UNIT_INVALID` | Malformed request body, empty file, unsupported unit |
| 403 | `E_FORBIDDEN_HOST` | The `Host` header is not the local loopback address |
| 404 | `E_FILE_NOT_FOUND` / `E_JOB_NOT_FOUND` | Staged file or job does not exist (it may have been cleaned up) |
| 409 | `E_FILE_IN_USE` / `E_JOB_NOT_CANCELLABLE` | File is in the queue and cannot be removed; job has already finished and cannot be cancelled |
| 413 | `E_FILE_TOO_LARGE` | Over the 200 MB limit |
| 415 | `E_UNSUPPORTED_FORMAT` / `E_ARCHIVE_UNSUPPORTED` | Unsupported file or archive type |

Failures during conversion (such as `E_STL_FORMAT`, `E_MESH_TOO_DENSE`, `E_TIMEOUT`, `E_ENGINE_CRASHED`, `E_BRIDGE_REQUIRED`) are not returned as HTTP errors. They are written into the job's `error` field (`code` / `message` / `hint`) and delivered through SSE or the query endpoints. Error codes are stable once released; clients should branch on `code`.

## 8. Project Structure

```text
OpenShapeBridge/
├── go-backend/               Go backend (default): single Go binary + CGO OpenCascade
│   ├── cmd/openshapebridge/  Entry point: HTTP service by default, --worker for the single-job subprocess mode
│   ├── internal/engine/      STL parsing, welding and edge topology, coplanar merge, streaming STEP writer,
│   │                         verification, IGES (CGO), bridge
│   ├── internal/server/      Routing, Host allow-list and CSP, streaming upload, serial queue, SSE,
│   │                         history and cleanup, archives
│   └── dist/                 Build output: OpenShapeBridge.exe + OpenCascade runtime DLLs (not committed)
├── server/                   Legacy Node.js backend (fallback)
├── src/                      React + TypeScript frontend (pages / components / lib / state)
├── compliance/               Certification status source of truth: certificate.json
├── docs/                     All documentation; start at docs/README.md
├── public/samples/           Built-in samples (spur gear STL, mounting block IGES)
├── tests/                    Node-build engine and API unit tests + fixed fixtures
├── scripts/                  Build / start / test / acceptance scripts
├── screenshots/              UI screenshots produced by the end-to-end tests
├── licenses/                 Full texts of third-party licenses
├── LICENSE · NOTICE          Apache-2.0 license and copyright notice
└── 需求文档.md               Product requirements document (Chinese)
```

The responsibility of every file and directory, the dependency graph and the extension points are documented in [`docs/project-structure.md`](docs/project-structure.md).

## 9. FAQ

**The STEP file is just a pile of triangles in my CAD software and I cannot change dimensions.**
This is expected. STL stores only a triangle mesh — none of the original CAD surfaces, constraints or feature history. OpenShapeBridge wraps the mesh in a B-Rep solid; it does not rebuild a parametric model from the mesh. For editable features, go back to the original CAD file.

**The STL comes in at the wrong size.**
STL carries no unit. Pick the 「STL 源坐标单位」 matching the unit the model was drawn in; output is always in millimetres with coordinates scaled accordingly.

**Why can't I convert SLDPRT / X_T?**
These are proprietary commercial CAD formats that open-source kernels cannot decode. You need a locally installed conversion engine that you are licensed to use — see [`docs/bridge-engine.md`](docs/bridge-engine.md). This software neither bundles nor cracks any commercial kernel.

**The STEP file is a "surface shell" instead of a "solid".**
The source mesh has open edges, non-manifold edges or inconsistent normals, so it cannot form a closed solid. The software honestly writes a shell and tells you so; repair the mesh in your modeling software and try again.

**Can I deploy it on a server for my team?**
Yes. Local runs bind to `127.0.0.1` by default; for team sharing use Docker Compose (`CX_HOST=0.0.0.0`), preferably with `CX_AUTH_TOKEN` and an HTTPS reverse proxy. A deliberately public no-login deployment requires an explicit `CX_ALLOW_NO_TOKEN=1` and prints a risk warning at startup. Without a token and without the opt-out, the service refuses to start on a non-loopback address — see [`docs/docker-deployment.md`](docs/docker-deployment.md).

More questions in the "常见问题" (FAQ) and "已知限制" (known limitations) sections of [`README.md`](README.md).

## 10. Contributing

Issues and pull requests are welcome. Please read the conventions below before submitting.

### 10.1 Reporting issues

Please include the following in an [Issue](https://github.com/hongligongsi/OpenShapeBridge/issues):

- the software version (the `version` returned by `GET /api/health`) and your operating system version;
- the format and size of the input file (**do not attach confidential models** — describing the format and triangle count is enough);
- the steps to reproduce, the on-screen message or error code (`E_XXX`), and the browser console and server output;
- what you expected and what actually happened.

### 10.2 Submitting code

1. Fork the repository and create a branch (`feat/xxx`, `fix/xxx`, `docs/xxx`).
2. Make your change, add the matching tests, and run every check locally (table below).
3. Follow the existing commit convention: a `feat:` / `fix:` / `docs:` / `chore:` prefix plus a short Chinese summary, for example `fix(engine): 修复 occt.go 的 CGO 前言编译错误`.
4. Open a pull request against `main` describing the motivation, how you verified the change and the results. There is no CI yet, so please paste the test output into the PR.

| Check | Command | Notes |
| --- | --- | --- |
| Type check + frontend build | `npm run build` | `tsc --noEmit && vite build` |
| Go binary | `npm run build:go` | Compiles the exe; the `test:go` API tests depend on it |
| Go unit + API regression | `npm run test:go` | Engine unit tests + HTTP API (subprocess conversion, upload limits, cancel, archives, bridge) |
| Node-build unit tests | `npm test` | Node-build engine and API tests |
| Browser end-to-end | `npm run e2e` | UI flow tests; the Go build is launched by default |
| Representative-sample acceptance | `npm run acceptance` | Writes `docs/acceptance-results.json` |

### 10.3 Development conventions

- **Keep the contract in sync**: whenever the backend changes any API field, update `src/types.ts` — the single contract file between frontend and backend. `npm run build` surfaces any mismatch at compile time.
- **Never weaken the security posture**: local runs bind to `127.0.0.1` only — no CORS, no telemetry, no external assets; a non-loopback bind requires `CX_AUTH_TOKEN` or an explicit `CX_ALLOW_NO_TOKEN=1` opt-out, never a silent open deployment; never fake conversion results or certification status.
- **Do not bundle or crack commercial kernels**: a new format may be shown as available in the UI only after identification, implementation, verification, error messages and compatibility tests are all complete.
- **Comments and docs**: core modules, public functions and key logic need Chinese comments; whenever files are added or moved or format support changes, update `docs/project-structure.md` and `docs/format-matrix.md` (documentation index: [`docs/README.md`](docs/README.md)).
- **No personal data in Git**: local test models (`text/`) and session files (`*.miora`) are listed in `.gitignore` — please do not commit them.
- **Line endings**: the repository uses `core.autocrlf=true` with CRLF in the working tree. To format a Go file, convert to LF, run `gofmt`, then convert back, so the diff is not flooded with line-ending noise.

## 11. License and Third-Party Components

- The project itself is licensed under the **[Apache License 2.0](LICENSE)**; see [`NOTICE`](NOTICE) for the copyright notice.
- The list and licenses of third-party components (OpenCascade, React, Vite, three.js and others) are in [`docs/third-party-notices.md`](docs/third-party-notices.md) and [`licenses/`](licenses/). OpenCascade is used under **LGPL 2.1 + Open CASCADE Exception 1.0**; this project does not modify its binaries and redistributes them unchanged after trimming to the dependency closure.
- SolidWorks, Creo, NX, Parasolid, JT, ACIS, DATKIT CrossManager and others are trademarks or product names of their respective owners; this project is not affiliated with them.
- The software is designed around the ISO/IEC 27001 and ISO/IEC 27701 control domains and has completed a self-assessment, but it **does not yet hold a third-party certificate**; [`compliance/certificate.json`](compliance/certificate.json) is the single source of truth for the certification status. See [`SECURITY.md`](SECURITY.md).
