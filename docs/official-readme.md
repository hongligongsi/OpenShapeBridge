# OpenShapeBridge

**把三维模型，留在你本机变成需要的格式。**

> **项目简介**：OpenShapeBridge（v1.0.0）是一款开源 3D 模型与 2D 图纸查看、格式转换及制造分析软件，本地优先、零上传——解析、转换、预览全部在你自己的电脑上完成。核心方向是把 STL / OBJ / PLY / GLB / GLTF 网格转为 STEP（AP214），同时支持 IGES / STEP / 3DM / IFC 的读取与重写，并可选择 IGES、STL、VRML、DXF 等多种输出；另有装配体拆分、打印风险分析、CNC 制造分析与统一的任务工作记录。软件支持单文件与批量转换、压缩包导入、实时进度与批量重试，并如实告知每一项限制。转换结果的几何保真度与可编辑性取决于源模型及所经转换路径；STL 不会自动恢复原始 CAD 的参数与设计特征。

*本文件为官网 / 对外展示版 README。开发与构建细节见文末指引。*

---

## 为什么是它

| | |
| --- | --- |
| **模型不出本机** | 本地模式只监听 `127.0.0.1`，严格 CSP 与 Host 白名单，无外链、无遥测；输入文件在转换成功后即删除，其余文件 24 小时后自动清理，也可随时一键彻底清除。需要团队共享时可自行部署服务器版（令牌认证或显式无登录豁免），文件只上传到你自己部署的服务器。 |
| **双击即用** | 单一可执行文件，前端界面内嵌其中；[v1.0.0 Windows 发行包](https://github.com/hongligongsi/OpenShapeBridge/releases/download/v1.0.0/OpenShapeBridge-v1.0.0-win64.zip)附带全部运行库，解压后无需安装任何运行时。 |
| **诚实的引擎** | 不捆绑、不破解任何商业 CAD 内核。没有桥接引擎时明确告知，绝不伪造转换结果；未认证就显示未认证。 |
| **稳定优先于炫技** | 串行队列、每个任务独立子进程、超时强制终止、大文件先提醒、损坏文件隔离后继续、失败项一键重试。 |

## 支持的格式

### 输入

| 输入 | 引擎 | 说明 |
| --- | --- | --- |
| `.stl`（二进制 / ASCII） | 内置流式网格引擎 | 焊点、边拓扑重建、共面三角面合并、封闭流形判定；封闭网格输出实体，开放网格如实输出曲面壳体 |
| `.igs` / `.iges` | OpenCascade 7.9（本机动态库直连） | 按源文件的曲面 / 壳体结构原样转写，不强行缝合为实体 |
| `.step` / `.stp` | OpenCascade 7.9 | 读取后按 AP214 规范化重写，几何不变，顺带校验源文件可读性 |
| `.sldprt` / `.sldasm` / `.prt` / `.x_t` / `.jt` / `.sat` | 本机授权桥接引擎 | SolidWorks / Creo / NX / Parasolid / JT / ACIS 的专有格式；未接入时明确提示 `E_BRIDGE_REQUIRED` 并给出接入指引 |
| `.3dm` | 内置 openNURBS + OpenCascade | Rhino NURBS / B-rep / 挤出 / 网格 / SubD 转 STEP AP214，无需桥接引擎 |
| `.obj` / `.ply` / `.glb` / `.gltf` | 内置网格读取（OCCT DE / 自研 PLY 解析） | 读出三角面后与 STL 共用焊点、共面合并、封闭修复与流式写出；OBJ / PLY 默认毫米，GLB / GLTF 按 glTF 2.0 规范米→毫米；PLY 点云不可转换；glTF 外链 `.bin` 请改用 GLB |
| `.ifc` | 内置 IfcOpenShell 精确内核（IFC2x3 / IFC4） | 参数化构件逐实体求解为精确 B-Rep，多线程并行；其他 schema 或未编译精确内核时回退轻量面片解析 |
| `.dwg` | 本机外部 `dwg2dxf`（GNU LibreDWG，独立进程） | 仅查看：自动探测 PATH 中的转换器并转为 DXF 渲染，容器镜像已内置；R2021+ 不支持；也可用 `CX_DWG_CONVERTER_CMD` 指定其他转换器 |
| `.zip` / `.rar` / `.7z` | 内置解包 | 包内受支持的模型逐个入列；拒绝加密、嵌套、路径穿越与超限 |

### 输出（模型格式转换「选择输出格式」）

| 输出 | 方式 | 说明 |
| --- | --- | --- |
| `.stp` | 内置 | STEP AP214。STL / OBJ / PLY / GLB / GLTF 输出为共面合并后的平面 B-Rep；IGES / STEP 经 OpenCascade 规范化写出 |
| `.igs` | 内置 | OpenCascade 写出 IGES 5.3，单位 mm |
| `.stl` | 内置 | OpenCascade 三角化后写出二进制 STL，单位 mm |
| `.wrl` | 内置 | OpenCascade 写出 VRML 2.0 场景 |
| `.dxf` | 内置 | 三角网格写出 DXF R12 `3DFACE` 实体 |
| `.x_t` / `.sat` / `.3dm` / `.c4d` | 本机授权桥接 | Parasolid / ACIS / Rhino / Cinema 4D 商业格式；未接入时明确失败，不生成错误文件 |

> 非 STP 输出统一先生成中间 STEP 再转写目标格式；网格类输出按三角面表达，不恢复原始 CAD 参数化曲面与特征历史。
> 接入桥接引擎的方法见 [`docs/bridge-engine.md`](docs/bridge-engine.md)。

## 适合谁

- 手里只有 STL / IGES，却要在 CAD 或仿真软件里继续做实体建模、装配与出图的人。
- 模型涉密或受合同约束，**不能上传到在线转换网站**的工程师与团队。
- 需要批量把一堆网格文件转成 STEP、又不想逐个点网页的人。

## 路线图

| 阶段 | 目标 | 状态 |
| --- | --- | --- |
| 第一阶段：桌面版 | 验证 STL → STEP 的转换效果与在 CAD 中的兼容性，跑通单文件与批量转换流程 | 已可用 |
| 格式扩展 | IGES / STEP 输入、共面合并、9 种输出格式、压缩包导入、批量重试 | 已可用 |
| 第二阶段：网页与服务器版 | 内置 `/viewer` 3D / 2D 查看器、装配体拆分、打印风险与 CNC 制造分析；Docker Compose 服务器部署（令牌认证 / 显式无登录豁免） | 已可用 |
| 更多格式 | OBJ / PLY / GLB / GLTF 网格内置转 STEP、IFC2x3 / IFC4 精确内核、3DM（openNURBS）、DWG 外部转换预览均已开放；3MF 仍为仅查看 | 部分可用 |

## 开始使用

**方式一：直接运行（推荐）**

下载 [v1.0.0 Windows 发行包](https://github.com/hongligongsi/OpenShapeBridge/releases/download/v1.0.0/OpenShapeBridge-v1.0.0-win64.zip)并解压，保持可执行文件与依赖库在同一目录，双击 `start-openshapebridge.bat`（或 `go-backend/dist/OpenShapeBridge.exe`）。控制台会打印访问地址，默认 **http://127.0.0.1:5178**；端口被占用时会自动顺延。

**团队 / 服务器部署**：提供官方多架构 Docker 镜像 `ghcr.io/hongligongsi/openshapebridge:latest`（`linux/amd64` + `linux/arm64`，macOS 含 Apple Silicon 与 Linux 均可直接 `docker compose pull && docker compose up -d`，无需本地编译 OCCT）；`CX_HOST=0.0.0.0` 时必须设置 `CX_AUTH_TOKEN`（推荐），或在确认风险后显式设 `CX_ALLOW_NO_TOKEN=1` 开放无登录上传；公网访问须加 HTTPS 反代并收紧 `CX_ALLOWED_HOSTS`。详见 [`docker-deployment.md`](docker-deployment.md)。

**方式二：从源码启动**

```bash
npm install
npm run build      # 构建前端
npm run build:go   # 编译 Go 二进制并同步前端产物（需要 Go / MinGW / OpenCascade 工具链）
npm start          # 打开 http://127.0.0.1:5178
```

可用环境变量（完整列表见 [`docs/project-structure.md`](docs/project-structure.md) §11.1）：

| 变量 | 作用 | 默认值 |
| --- | --- | --- |
| `PORT` | 服务端口 | `5178` |
| `CX_HOST` / `CX_AUTH_TOKEN` / `CX_ALLOW_NO_TOKEN` | 监听地址、访问令牌与显式无登录公开部署豁免；非回环监听须二选一，不存在静默裸奔 | `127.0.0.1` / 未设置 / 关 |
| `CX_DWG_CONVERTER_CMD` | 外部 DWG 转换器命令模板；未配置时自动探测 PATH 中的 `dwg2dxf` | 自动探测 |
| `CX_DATA_DIR` | 本地数据目录（输入副本、输出与历史） | 可执行文件同级 `.openshapebridge/` |
| `CX_RETENTION_HOURS` | 文件保留时长 | `24` |
| `CX_MAX_STL_TRIANGLES` | STL 三角面上限 | `4000000` |
| `CX_COPLANAR_MERGE` | 设为 `0` 关闭共面三角面合并 | 开启 |
| `CX_CONVERT_TIMEOUT_MS` / `CX_BRIDGE_TIMEOUT_MS` | 单任务 / 桥接任务超时 | `180000` / `300000` |
| `CX_BRIDGE_CMD` / `CX_CROSSMANAGER_CMD` | 原生 CAD 桥接引擎 | 未配置 |

## 边界与限制

- 单文件上限 **200 MB**，STL 默认最多 **4,000,000 个三角面**（与 200 MB 上限对齐）；达到 20 MB 会先提醒耗时更长。
- STL / OBJ / PLY / GLB / GLTF 转出的 STEP 是**平面片 B-Rep**：相邻且共面的三角面会合并为多边形面，几何与网格一致，但不还原原始 NURBS 曲面；封闭网格输出实体，开放网格输出曲面壳体并给出质量提示。
- 原生 CAD 格式转换后的装配层级与特征是否保留，取决于你所用的桥接引擎。
- 压缩包支持 ZIP / RAR / 7Z，单包不超过 50 个文件；拒绝加密包、嵌套包与不支持格式。
- 支持单个任务或整批取消，超时（默认单任务 180 秒、桥接 300 秒）自动终止；已取消的任务可以重试。
- 目标 CAD 软件的交叉兼容验收尚未由第三方确认，请在你的 CAD 中复核关键尺寸。

## 隐私与合规

软件按 ISO/IEC 27001 与 ISO/IEC 27701 的管理与技术控制域设计并完成自评，但**尚未取得第三方认证证书**——界面如实显示「待认证机构签发」，不展示虚构证书编号。认证须由认可的认证机构对运营组织审核后签发。

安全设计、数据留存与清除方式见 `SECURITY.md` 与 `docs/compliance-self-assessment.md`；认证状态以 `compliance/certificate.json` 为唯一数据源。

## 开源

项目以 **Apache License 2.0** 发布。第三方依赖见 `docs/third-party-notices.md` 与 `licenses/`：OpenCascade 7.9.3（LGPL-2.1+ with Open CASCADE Exception）、openNURBS（zlib / BSD 类）、IfcOpenShell 0.7.1（LGPL-3.0，静态链接保障可替换）、Boost 1.83（BSL-1.0）、GNU LibreDWG（GPL-3.0，仅独立进程调用）。对外分发前请按许可证条款复核相应义务。

## 进一步了解

- **关于本项目**（一页纸总览）：[`docs/about.md`](docs/about.md)；**对外简介与推广文案**：[`docs/promotion-copy.md`](docs/promotion-copy.md)
- **全部文档索引**：[`docs/README.md`](docs/README.md)
- 项目结构与「改东西该动哪里」：[`docs/project-structure.md`](docs/project-structure.md)
- 架构与 Go 后端：[`docs/go-backend.md`](docs/go-backend.md)
- 原生格式桥接指南：[`docs/bridge-engine.md`](docs/bridge-engine.md)
- 格式兼容矩阵：[`docs/format-matrix.md`](docs/format-matrix.md)
- 测试基线与验收报告：[`docs/test-baseline.md`](docs/test-baseline.md)
- 完整 API 与目录结构：项目仓库主 `README.md`
