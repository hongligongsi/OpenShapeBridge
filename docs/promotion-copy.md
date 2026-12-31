# 对外简介与推广文案

供仓库 About、Release 导语、社区发帖与快速介绍复用。所有文案与 [`about.md`](about.md) 保持同一口径：**本地优先、诚实标注限制、不宣称未取得的认证**。

---

## 1. 一句话定位

- **中文（标准）**：把三维模型留在你本机，变成需要的格式。
- **中文（功能向）**：本地优先的 3D 模型 / 2D 图纸查看、格式转换与制造分析工具，零上传、解压即用。
- **English**：Convert, inspect and analyze 3D models locally — no uploads, no telemetry.

## 2. GitHub 仓库 About（≤ 350 字符）

**中文版**

```
本地优先、零上传的 3D 模型与 2D 图纸查看 / 格式转换工具。STL / OBJ / PLY / GLB / IGES / STEP / 3DM / IFC / DWG 查看与转换，支持装配体拆分、打印风险与 CNC 制造分析。Go 单二进制 + OCCT / openNURBS / IfcOpenShell，Windows 解压即用，亦支持 Docker 部署。Apache-2.0。
```

**English**

```
Local-first, zero-upload 3D model & 2D drawing viewer and converter. Inspect and convert STL / OBJ / PLY / GLB / IGES / STEP / 3DM / IFC / DWG, plus assembly splitting, print-risk and CNC analysis. Single Go binary with OCCT, openNURBS & IfcOpenShell; Windows portable zip and Docker. Apache-2.0.
```

## 3. Release 导语（用于 v1.0.0 及后续版本公告）

> **OpenShapeBridge v1.1.3 正式发布**
>
> 一个把模型留在你本机的 3D 格式转换与查看工具：单个 Windows 可执行文件，解压双击即用，无需安装运行时。
>
> 本版本包含：OpenCascade 7.9.3 直连内核、IfcOpenShell IFC2x3 / IFC4 精确几何、openNURBS 读取 Rhino 3DM、LibreDWG 自动探测预览 DWG；装配体拆分与打印风险分析均配完整三维工作台画布（工具栏、设置面板、测量 / 剖切 / 截图）、可调区间的薄壁检测结果、19 项 CNC 制造分析与统一的任务工作记录；支持本地静默、令牌认证与显式无登录公开部署三种姿态，并提供 macOS / Apple Silicon 可直接拉取的多架构 Docker 镜像。
>
> 模型不上传、无遥测、无外链；200 MB 单文件上限，STL 转 STEP 为平面片 B-Rep（不还原参数化特征），商业 CAD 格式需自备合法桥接引擎，ISO/IEC 认证尚未取得——所有限制都在界面和文档中如实标注。
>
> 下载 `OpenShapeBridge-v1.1.3-win64.zip` 或查看完整 [Release Notes](https://github.com/hongligongsi/OpenShapeBridge/releases/tag/v1.1.3)。

## 4. 社区推广短文案

**中文（适合公众号 / 知乎 / V2EX / GitHub Discussions）**

> 做了个开源工具 OpenShapeBridge（v1.1.3），专门解决「STL 要转 STEP，但模型涉密不能传在线网站」的问题。
>
> - 本地优先：解析、三角化、拓扑重建、渲染、写出全在本机完成；默认只监听 `127.0.0.1`，无遥测、无外链，24 小时自动清理，也可一键彻底删除。
> - 解压即用：Windows 单文件 Go 二进制内嵌前端，附带全部运行期 DLL，双击 `start-openshapebridge.bat` 打开浏览器就能用。
> - 能力：STL / OBJ / PLY / GLB / GLTF → STEP AP214（容差焊点、共面三角面合并、OCCT 回读复核），IGES / STEP / 3DM 读写，IFC2x3 / IFC4 经 IfcOpenShell 精确求解，DWG 预览自动探测 `dwg2dxf`；另有查看器、装配体拆分、打印风险与 CNC 制造分析。
> - 诚实边界：不捆绑商业 CAD 内核，SLDPRT / X_T 等需自备授权桥接引擎；STL 转出的 STEP 是平面片 B-Rep，不会还原参数化特征；ISO/IEC 27001 / 27701 仅完成自评，尚未取得认证。
>
> Apache-2.0 开源，仓库：https://github.com/hongligongsi/OpenShapeBridge

**English（适合 Reddit / Hacker News / GitHub Discussions）**

> I built OpenShapeBridge v1.1.3 — an open-source, local-first 3D model viewer and converter for teams that can't upload CAD files to web converters.
>
> - Everything runs on your machine: parsing, meshing, topology repair, rendering and STEP export. Loopback-only by default, strict CSP, no telemetry, no external assets, 24-hour automatic cleanup.
> - Portable Windows build: one Go binary with the web UI embedded plus runtime DLLs — unzip and double-click.
> - Formats: STL / OBJ / PLY / GLB / GLTF → STEP AP214 (tolerance-aware welding, coplanar face merging, OCCT readback verification), IGES / STEP / 3DM, IFC2x3 / IFC4 via IfcOpenShell, DWG preview via external LibreDWG. Also assembly splitting, print-risk and CNC analysis.
> - Honest limits: no bundled commercial CAD kernels (proprietary formats need your own licensed bridge); mesh-derived STEP is faceted B-Rep, not parametric CAD; ISO/IEC 27001 / 27701 are self-assessed, not certified.
>
> Apache-2.0 · https://github.com/hongligongsi/OpenShapeBridge

## 5. 口径红线（发布前自查）

1. 不写「支持所有 CAD 格式」；明确哪些内置、哪些需授权桥接、哪些仅查看。
2. 不写「完美还原 STL 的参数 / 特征」；只承诺几何一致的平面片 B-Rep。
3. 不写「已通过 ISO/IEC 27001 / 27701 认证」；当前 `compliance/certificate.json` 为 `not_certified`。
4. 不写「完全无上传」而不限定模式；服务器部署模式会把需解码的文件传到用户自己部署的服务器。
5. 提及开源组件时按 [`third-party-notices.md`](third-party-notices.md) 写清许可证（尤其 LGPL-3.0 的 IfcOpenShell 与 GPL-3.0 仅外部进程调用的 LibreDWG）。
