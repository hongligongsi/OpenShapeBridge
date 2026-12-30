# 关于 OpenShapeBridge

> **把三维模型留在你本机，变成需要的格式。**

OpenShapeBridge 是一款开源、本地优先的 3D 模型与 2D 图纸查看、格式转换及制造分析工具。解析、三角化、拓扑重建、渲染与写出全部在运行它的电脑上完成；本地模式下模型文件不会离开本机，没有遥测，也没有第三方外链。

| 项目名片 | |
| --- | --- |
| 当前版本 | **v1.1.1**（2026-12-31 发布） |
| 仓库 | https://github.com/hongligongsi/OpenShapeBridge |
| 发行包 | `OpenShapeBridge-v1.1.1-win64.zip`（单文件 Go 二进制 + 运行期 DLL，解压即用） |
| 许可 | Apache License 2.0；第三方依赖见 [`third-party-notices.md`](third-party-notices.md) |
| 认证状态 | ISO/IEC 27001 & 27701 已按控制域自评，**尚未取得第三方证书**（`not_certified`） |

---

## 为什么做它

工程师常遇到两个现实问题：手里只有 STL / IGES，需要在 CAD 或仿真软件里继续做实体建模；或者模型涉密、受合同约束，不能上传到在线转换网站。

OpenShapeBridge 把转换能力完整搬到本机：单一可执行文件内嵌前端界面，双击即可在浏览器使用；支持单文件与批量处理、压缩包导入、实时进度、取消与失败重试，并如实告知每一项限制，不伪造转换结果，也不展示虚构的安全认证。

## 能做什么

| 模块 | 入口 | 能力 |
| --- | --- | --- |
| 模型格式转换 | `/` | STL / OBJ / PLY / GLB / GLTF / IGES / STEP / 3DM / IFC → STEP AP214，可选 IGES / STL / VRML / DXF 及本机授权桥接输出；容差感知焊点、共面三角面合并、封闭流形判定、OCCT 回读复核 |
| 模型查看器 | `/viewer` | 3D（Three.js）与 2D（Canvas DXF）渲染；浏览器直读网格与 DXF，STEP / IGES / 3DM / IFC / DWG 由本机内核或外部工具解码 |
| 装配体拆分 | `/split` | STEP 按产品结构树、网格按连通壳体拆出独立零件，逐件预览与下载 |
| 打印风险分析 | `/print-risk` | BVH 射线壁厚检测，低 / 中 / 高三档风险着色，薄壁明细与「薄壁检测结果」（三档 pcs、最大/最小壁厚、可调区间与面积阈值，保存后基于快照重算），自包含 HTML 报告 |
| CNC 制造分析 | `/cnc-analysis` | 19 项可加工性检查（尺寸/R角/槽孔/薄壁/尖角边/倒扣/螺纹/Logo/STL网格/相同特征/内部结构），问题位置着色与逐条修改建议 |

另有统一的「任务工作记录」接口（`GET /api/work-records`），把四个模块的任务记录按创建时间倒序聚合成一份可跳转的列表。

## 技术构成

- **主程序**：Go 单二进制，通过 CGO 直连本机 OpenCascade 7.9.3，并行 `BRepMesh` 网格化；STEP 预览走直读通道，跳过无收益的规范化往返。
- **格式内核**：openNURBS 读取 Rhino 3DM；IfcOpenShell 0.7.1（IFC2x3 / IFC4）逐实体求解参数化构件为精确 B-Rep，其他 schema 或未链接精确内核时回退轻量 IFC-SPF 面片解析；GNU LibreDWG 以独立进程调用 `dwg2dxf` 预览 DWG（自动探测 PATH，也可用 `CX_DWG_CONVERTER_CMD` 指定其他转换器）。
- **前端**：React 18 + TypeScript + Vite 6 + Three.js；构建产物由 Go 二进制内嵌，界面遵循 Apple Design 原则（暖白底色、克制的蓝色点缀、清晰层级与即时反馈），兼顾桌面与窄屏。
- **Node 回退服务**：保留 `server/` 下的纯 Node 实现，用于开发对照与轻量部署，不含 CGO 精确内核。
- **运行期依赖**：`scripts/build-go.ps1` 构建后调用 `scripts/resolve-runtime-dlls.ps1`，按 PE 导入表递归收集运行期 DLL，保证 Windows 发行包自包含。

## 部署与安全姿态

| 姿态 | 条件 | 行为 |
| --- | --- | --- |
| 本地静默（默认） | `CX_HOST=127.0.0.1`、未设令牌 | 仅本机回环访问，无认证；严格 CSP 与 Host 白名单防 DNS 重绑定 |
| 服务器令牌认证 | `CX_HOST=0.0.0.0` + `CX_AUTH_TOKEN` | API 需携带令牌；界面如实切换为「服务器部署」隐私文案 |
| 显式公开部署 | `CX_HOST=0.0.0.0` + `CX_ALLOW_NO_TOKEN=1` | 无需登录、任何人可上传；启动向 stderr 打风险警告，默认仍拒绝无令牌裸奔 |

Dockerfile 与 `docker-compose.yml` 提供四阶段源码构建（源码编译 OCCT / openNURBS / LibreDWG / Go），容器镜像内置 `dwg2dxf`；IFC 在容器中以 `OSB_NO_IFCOPENSHELL` stub 编译，自动回退轻量解析器。官方镜像以 `linux/amd64` + `linux/arm64` 多架构发布在 `ghcr.io/hongligongsi/openshapebridge:latest`，macOS（含 Apple Silicon）与 Linux 均可直接 `docker compose pull && docker compose up -d`，无需本地编译。公网开放须加 HTTPS 反代并收紧 `CX_ALLOWED_HOSTS`，详见 [`docker-deployment.md`](docker-deployment.md)。

数据默认保留 24 小时，成功任务的输入在转换完成时即删除；「隐私与安全」页可随时一键彻底清除全部输入、输出、临时文件与工作记录。

## 诚实的边界

- 单文件上限 **200 MB**，STL 默认最多 **4,000,000 三角面**；压缩包 ≤ 50 个文件，拒绝加密包与嵌套包。
- STL / OBJ / PLY / GLB / GLTF 转出的 STEP 是**平面片 B-Rep**（相邻共面三角面合并为多边形面），几何与网格一致，但**不会还原原始 CAD 的参数化曲面与特征历史**。
- SLDPRT / SLDASM / PRT / X_T / JT / SAT 是商业专有格式，需用户自备合法授权的本机桥接引擎；未接入时明确报 `E_BRIDGE_REQUIRED`，绝不伪造结果。LibreDWG 支持 R1.4–R2018 的 DWG 读取，R2021+ 不支持。
- ISO/IEC 27001 / 27701 目前为**未认证**，不展示虚构证书编号。

## 许可与合规

项目本体 Apache-2.0（`LICENSE`、`NOTICE`）。第三方组件：OpenCascade 7.9.3（LGPL-2.1+ with Open CASCADE Exception）、openNURBS（zlib / BSD 类）、IfcOpenShell 0.7.1（LGPL-3.0，静态链接并保障可替换）、Boost 1.83（BSL-1.0）、GNU LibreDWG（GPL-3.0，仅独立进程调用）。许可证全文在 `licenses/`，义务说明与合规检查清单见 [`third-party-notices.md`](third-party-notices.md)。

## 验证与快速开始

v1.0.0 发布前回归：Go 全量测试通过、Node 单测 25/25、代表性样本几何验收 12/12（OCCT 回读 Δ0 mm）、浏览器端到端 30/30 且控制台无错误。

```bash
# Windows：解压 v1.1.1 发行包后双击 start-openshapebridge.bat（默认 http://127.0.0.1:5178）
# 或从源码构建：
npm install && npm run build && npm run build:go && npm start
```

**延伸阅读**：[`../README.md`](../README.md)（功能、格式、API 与 FAQ）· [`README.md`](README.md)（文档索引）· [`format-matrix.md`](format-matrix.md)（格式矩阵）· [`docker-deployment.md`](docker-deployment.md)（部署指南）· [`promotion-copy.md`](promotion-copy.md)（对外简介与推广文案）· [`SECURITY.md`](../SECURITY.md)（隐私承诺）
