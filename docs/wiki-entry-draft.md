# OpenShapeBridge（维基百科风格草稿）

> **投稿前必读**：维基百科要求「关注度」（WP:N）——需有独立于主题的可靠二手来源（媒体报道、学术论文、评测文章）覆盖，且不能是原创研究或个人项目自述。若暂无此类来源，此草稿**无法通过存废讨论**，建议作为项目介绍或百科站词条使用，不要直接提交至条目命名空间。以下按维基百科体例撰写，宣传性表述已尽量剔除。

---

**OpenShapeBridge** 是一款开源的三维模型格式转换软件，采用本地优先架构：解析、拓扑重建、写出与预览全部在用户本机完成，模型文件不经过网络传输。项目以 Apache License 2.0 发布，首个可用版本于 2026 年 12 月完成。

项目采取先桌面、后网页的路线：先以本机 HTTP 服务 + 浏览器界面的形态验证转换效果与 CAD 兼容性，再计划扩展为网页版本。软件的核心方向是将 STL 三角网格转换为 STEP（AP214）B-Rep 实体，同时支持 IGES 与 STEP 的规范化重写，并可输出 IGES、STL、VRML、DXF 等格式。其几何保真度与可编辑性取决于源模型及转换路径；STL 转换不会恢复原始 CAD 的参数与设计特征。

## 功能

- **STL 转 STEP**：使用自研的流式网格处理引擎，读入二进制或 ASCII 编码的 STL 三角网格，经顶点焊接、边拓扑重建、共面三角面合并与封闭流形判定后，按 STEP AP214 写出 `MANIFOLD_SOLID_BREP`（封闭网格）或 `OPEN_SHELL`（开放网格）。共面合并可将大量相邻共面三角形归并为单个平面多边形面；据项目文档记载，一个 342,250 面的样本经合并后输出体积由 246.9 MB 降至 68.3 MB，写出耗时由 12.8 秒降至 4.4 秒。
- **IGES / STEP 转 STEP**：通过 CGO 直接调用 Open CASCADE Technology（OCCT）7.9 的动态链接库完成读取与写出，几何保持不变，用于统一文件结构与校验源文件可读性。
- **多种输出格式**：以 STEP 为中间格式，可经 OCCT 写出 IGES 5.3、二进制 STL、VRML 2.0 与 DXF R12（3DFACE）；Parasolid（X_T）、ACIS（SAT）、Rhino（3DM）与 Cinema 4D（C4D）等商业专有格式需用户自行提供经授权的本机桥接引擎。
- **原生 CAD 格式**：对 SolidWorks（SLDPRT / SLDASM）、Creo 与 NX（PRT）、Parasolid（X_T）、JT、ACIS（SAT）、Rhino（3DM）等专有格式不内置解析器，需用户自行提供经授权的商业桥接引擎（如 DATKIT CrossManager Advanced）或自定义外部命令；未配置时返回明确错误码 `E_BRIDGE_REQUIRED`，不生成任何输出文件。
- **批处理与本地化**：串行任务队列、单任务独立子进程隔离、超时强制终止、单个或整批取消、失败项批量重试、ZIP / RAR / 7Z 压缩包导入，以及输入输出文件的定时自动清理（默认 24 小时）。单文件上限 100 MB，STL 默认最多 2,000,000 个三角面。

## 技术架构

服务端以 Go 语言编写并编译为单一可执行文件，通过 CGO 链接 Open CASCADE Technology 7.9.3（MSYS2 UCRT 构建）。前端界面使用 React 与 TypeScript 构建，产物经 `go:embed` 内嵌于可执行文件中。服务仅监听 `127.0.0.1` 回环地址，并实施 Host 白名单与内容安全策略（CSP），不提供局域网或公网访问。

每个转换任务在独立子进程中执行：主服务经标准输入传入任务描述，子进程经标准输出回报进度与结果。该设计使引擎崩溃或超时不影响主服务与其他排队任务。项目同时保留一套功能对应的 Node.js 实现（使用 opencascade.js 的 WebAssembly 构建）作为回退方案。

发行包包含可执行文件（约 8.5 MB）与 142 个运行时动态链接库（约 203 MB，含 OCCT 及其依赖），总体积约 212 MB。

## 隐私与安全设计

软件不包含遥测、崩溃上报或外部资源引用；输入文件在转换成功后立即删除，其余文件按保留期自动清除，用户可随时一键彻底清除全部本地数据。界面提供「隐私与安全」页展示运行时姿态、策略上限与本地数据占用。项目按 ISO/IEC 27001 与 ISO/IEC 27701 的控制域进行了自评，但**未取得任何第三方认证**，界面如实显示「待认证机构签发」。

## 许可与合规

项目以 **Apache License 2.0** 发布。对 Open CASCADE Technology 的使用遵循 GNU LGPL 2.1 及其附加的 Open CASCADE Exception：项目未修改 OCCT 动态库，仅按依赖闭包裁剪后原样再分发；许可证全文、第三方依赖清单与版权声明随仓库提供（`LICENSE`、`NOTICE`、`licenses/`、`docs/third-party-notices.md`）。随包分发的其他第三方运行库（FreeType、FreeImage、FFmpeg 等）的许可义务在 `docs/third-party-notices.md` 中逐项列明。软件名称与 SolidWorks、Creo、NX、Parasolid、JT、ACIS、DATKIT CrossManager 等商标无隶属关系。

## 参见

- STEP（ISO 10303-21）
- STL（文件格式）
- IGES
- Open CASCADE Technology
- B-Rep（边界表示）

## 来源

（待补：需独立可靠二手来源。下列位置仅供后续查证，当前均不构成有效引用。）

## 外部链接

- 项目仓库：https://github.com/hongligongsi/OpenShapeBridge
