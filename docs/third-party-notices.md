# 第三方依赖清单与许可证声明

依据需求文档 §21 建立。本清单记录项目直接依赖的组件名称、版本、来源、许可证、修改情况与用途；对应许可证文本随发布包保存在 `licenses/` 与 `server/engine/vendor/` 目录下。

项目自身许可证：**Apache License 2.0**（见根目录 `LICENSE`，版权声明见 `NOTICE`）。开源发布不免除对第三方组件许可证的遵守义务。

---

## 1. 运行时依赖与随包组件

| 组件 | 版本 | 许可证 | 来源 | 用途 | 修改情况 | 许可证文本 |
| --- | --- | --- | --- | --- | --- | --- |
| OpenCascade.js / OCCT | 1.1.1 / OCCT 7.4 | LGPL-2.1 + Open CASCADE Exception 1.0 | opencascade.js / Open CASCADE SAS | IGES/IGS 读取并转写 STEP AP214 | `opencascade.cjs` 仅将 ESM 的 `export default` 改写为 `module.exports`（适配 Node CommonJS 加载），未修改内核逻辑 | `server/engine/vendor/OPEN_CASCADE_JS_LICENSE.txt`、`OPEN_CASCADE_EXCEPTION.txt` |
| express | 4.21.2 | MIT | npm / expressjs.com | 本机回环 HTTP 服务与路由 | 无 | `licenses/express-LICENSE` |
| react | 18.3.1 | MIT | npm / reactjs.org | 界面组件框架 | 无 | `licenses/react-LICENSE` |
| react-dom | 18.3.1 | MIT | npm / reactjs.org | DOM 渲染 | 无 | `licenses/react-dom-LICENSE` |
| react-router-dom | 6.30.1 | MIT | npm | 模型格式转换 / 任务工作记录 / 隐私页路由 | 无 | `licenses/react-router-dom-LICENSE.md` |
| three | 0.170.0 | MIT | npm / threejs.org | STL 三维本地预览 | 无 | `licenses/three-LICENSE` |
| lucide-react | 0.468.0 | ISC | npm / lucide.dev | 界面图标 | 无 | `licenses/lucide-react-LICENSE` |
| fflate | 0.8.4 | MIT | npm / github.com/101arrowz/fflate | ZIP 压缩包生成与导入（测试及验收辅助） | 无 | `licenses/fflate-LICENSE` |
| 7zip-bin | 5.2.0 | MIT | npm / github.com/7zip-bin | 随包提供本机 `7za` 二进制，用于 ZIP / 7Z 解包 | 无 | `licenses/7zip-bin-LICENSE.txt` |
| node-unrar-js | 2.0.2 | MIT（封装层）；内含 unrar C++ 源码编出的 WASM | npm / github.com/YuJianrong/node-unrar.js | RAR 压缩包只读解压 | 无 | `licenses/node-unrar-js-LICENSE.md` |
| OpenCascade（Go 版，CGO 动态库） | 7.9.3（Windows：MSYS2 UCRT 构建；Docker 镜像：源码构建同 tag V7_9_3） | LGPL-2.1 + Open CASCADE Exception 1.0 | MSYS2 `mingw-w64-ucrt-x86_64-opencascade` / github.com/Open-Cascade-SAS/OCCT | Go 版 `go-backend/dist` 下的 `libTK*.dll`（Docker 镜像内 `/usr/local/lib/libTK*.so`）：IGES→STEP 与 STEP 回读校验 | 无（仅按需复制/构建动态库，未修改源码） | `server/engine/vendor/OPEN_CASCADE_JS_LICENSE.txt`、`OPEN_CASCADE_EXCEPTION.txt` |
| openNURBS（Go 版，CGO 静态库） | v9.2.26342.13001（McNeel 官方 tag） | openNURBS License（MIT 风格宽松许可，无 copyleft 义务） | github.com/mcneel/opennurbs | 内置 Rhino 3DM 解码：NURBS / B-rep / 挤出 / 网格 / 块实例 / SubD 转 OCCT 拓扑与 STEP AP214 | 源码与静态库不入库；Windows 编译时使用 `go-backend/third_party/opennurbs/opennurbs_mingw_compat.h` 兼容头，并对 `opennurbs_internal_defines.h` 做 1 行 MSVC 私有预处理语法替换；Linux/Docker 走上游 CMake（`scripts/build-linux.sh`，含 vendored freetype / zlib / android_uuid），同样仅 1 行预处理替换 | `licenses/opennurbs-LICENSE.txt` |
| openNURBS 自带 zlib | 随 openNURBS v9.2 | zlib License | openNURBS 仓库 `zlib/` | 3DM 解压，随 `libopennurbs.a` 一起静态链接 | 仅以 `Z_PREFIX` / `MY_ZCALLOC` 编译选项重编，无源码改动 | `licenses/opennurbs-LICENSE.txt`（含 zlib 条款说明） |
| IfcOpenShell（Go 版，CGO 静态库，可选编译） | v0.7.1（官方 tag ed8cbff） | LGPL-3.0 | github.com/IfcOpenShell/IfcOpenShell | 内置 IFC 精确几何内核：IFC2x3–IFC4x3 参数化构件逐实体求解为 OCCT 拓扑后转 STEP / 预览（未启用时 IFC 走内置轻量面片解析器回退） | 无（未修改源码；构建配方见 `scripts/build-ifcopenshell.ps1`；Docker / 未提供 IFCO_ROOT 的构建以 `OSB_NO_IFCOPENSHELL` stub 编译，不链接该库） | `licenses/ifcopenshell-COPYING.LESSER.txt` |
| Boost（IfcOpenShell 链接依赖，静态库） | 1.83.0 | Boost Software License 1.0 | archives.boost.io | IfcOpenShell 静态库的 C++ 基础设施（system / thread / program_options / regex / date_time） | 无 | `licenses/boost-LICENSE.txt` |
| OpenCascade 运行期传递依赖 | 随 MSYS2 仓库快照 | 各自上游许可证（含 LGPL-2.1、GPL-2.0-or-later、BSD、MIT、zlib 等） | MSYS2 UCRT64 仓库（`repo.msys2.org/mingw/ucrt64`） | Go 版 `go-backend/dist` 下与 OCCT 同目录的 DLL（如 freeimage、freetype、ffmpeg/x264/x265、tbb 等，由 `scripts/assemble-runtime.py` 按导入表裁剪） | 无 | 各上游包的许可证随 MSYS2 包分发，再分发前需逐项复核 |
| Docker 运行时基础件（镜像专用） | debian:bookworm-slim 快照；p7zip 16.02；libx11 / freetype / fontconfig 随 Debian | Debian 各包许可证（p7zip 为 LGPL-2.1，freetype 为 FTL/GPL-2.0-or-later 双许可等） | deb.debian.org | 镜像运行时层：`7za`（ZIP/7Z/RAR4 解包）与 OCCT 动态库的系统依赖 | 无；镜像内 `/app/licenses` 附本文件与上游许可证文本 | Debian 包元数据（`apt-get license` / 各 `/usr/share/doc/*/copyright`） |
| Go 标准库 | 1.22+（本项目用 1.27.5 构建） | BSD-3-Clause | go.dev | Go 版后端运行时与 HTTP/SSE/压缩包等实现 | 无 | https://go.dev/LICENSE |

> **关于 Go 版运行库的合规提示**：`go-backend/dist/*.dll` 是 OpenCascade 及其传递依赖的二进制再分发。其中部分组件（如 x264、x265）为 GPL-2.0-or-later，LGPL 组件（OCCT、FreeImage 等）需履行可替换/再链接义务。对外分发安装包时，应按本节清单核对每个 DLL 对应上游包的许可证文本，并随包附带 LGPL/GPL 文本与源码获取方式；内部使用或源码分发不触发再分发义务。

> **关于 RAR 解码器**：`node-unrar-js` 的 JavaScript 封装层为 MIT，其内含的 unrar C++ 源码（rarlab）仅用于**解压**，不允许用于编写 RAR 编码器。本项目只读取用户提供的 RAR 文件，不生成 RAR 文件；若再分发，请同时核对 rarlab unrar 源码的现行许可条款。

---

## 2. 开发 / 测试依赖（不随生产包分发）

| 组件 | 版本 | 许可证 | 用途 | 许可证文本 |
| --- | --- | --- | --- | --- |
| typescript | 5.7.3 | Apache-2.0 | 类型检查 | `licenses/typescript-LICENSE.txt` |
| vite | 6.1.0 | MIT | 前端构建与开发服务器 | `licenses/vite-LICENSE` |
| @vitejs/plugin-react | 4.3.4 | MIT | React 构建插件 | `licenses/@vitejs-plugin-react-LICENSE` |
| concurrently | 9.1.2 | MIT | 并行启动开发服务 | `licenses/concurrently-LICENSE` |
| playwright-core | 1.49.1 | Apache-2.0 | 浏览器端到端测试 | `licenses/playwright-core-LICENSE` |
| @types/react / @types/react-dom / @types/three | 18.3.18 / 18.3.5 / 0.170.0 | MIT | TypeScript 类型声明 | `licenses/@types-*-LICENSE*` |

---

## 3. OCCT 归属与 LGPL 义务说明

本软件在「IGES → STEP」路径使用 Open CASCADE Technology 设施，按 LGPL 2.1 与 Open CASCADE Exception 1.0 的要求：

1. 在 `NOTICE` 与本文档中显著声明使用了 Open CASCADE Technology 及其许可；
2. 随发布包附带 LGPL 2.1 全文与 Open CASCADE Exception 文本；
3. 保留 `opencascade.cjs` 的修改说明（仅模块导出语法转换）；
4. 若以二进制形式分发，需提供 OCCT 对应源码或书面获取方式，并保证用户可替换/重新链接该 LGPL 组件；本项目推荐以源码形式分发并保留 `npm install` 流程，以便满足再链接要求。

---

## 4. openNURBS 归属与再分发说明

Go 版内置 3DM 解码使用 Robert McNeel & Associates 的 openNURBS Toolkit（v9.2）。
按 `licenses/opennurbs-LICENSE.txt`（含其自带 zlib 的条款）：

1. 该许可为 MIT 风格宽松许可、无 copyleft 义务：允许商用、修改与再分发，
   前提是保留版权与「按现状提供、不作担保」声明；本项目在 `NOTICE` 与本节中保留归属声明。
2. 源码与静态库 `libopennurbs.a` 不随仓库分发，由 `scripts/build-opennurbs.ps1` 在
   本机工具链目录按需拉取与编译；发布包内只有最终可执行文件及其链接进来的目标代码。
3. 源码未被改动：仅通过 `-include` 注入 `go-backend/third_party/opennurbs/opennurbs_mingw_compat.h`
   兼容头补齐 MinGW 缺失的 MSVC 胶水函数，并把 `opennurbs_internal_defines.h` 中
   1 行 MSVC 私有预处理语法 `L#c` 替换为 MinGW 可接受的形式；编译选项增加
   `-fno-strict-aliasing`（避免 GCC 严格别名优化误编译 openNURBS 的类型双关代码）。
4. `tests/fixtures/opennurbs/` 下 4 个 `.3dm` 样本取自 openNURBS 仓库自带的
   `example_files`，用于自动化回归测试；按同一许可随项目分发，归属见上。
5. 「Rhino」「Rhinoceros」为 Robert McNeel & Associates 的商标，本项目与之无隶属关系。

---

## 5. IfcOpenShell 归属与 LGPL 义务说明

Go 版 IFC 精确转换使用 IfcOpenShell v0.7.1（`ifcparse` / `ifcgeom`，LGPL-3.0）。按 LGPL 3.0 的要求：

1. 在 `NOTICE` 与本文档中显著声明使用了 IfcOpenShell 及其许可；随发布包附带 LGPL 3.0 全文（`licenses/ifcopenshell-COPYING.LESSER.txt`）。
2. IfcOpenShell 源码未做任何修改，以静态库形式链接；若以二进制形式分发含 IfcOpenShell 的构建，需提供对应源码或书面获取方式，并保证用户可替换 / 重新链接该 LGPL 组件（推荐随包注明构建配方 `scripts/build-ifcopenshell.ps1` 与官方源码 tag `v0.7.1`）。
3. IfcOpenShell 为**可选编译组件**：Docker 与未提供 `IFCO_ROOT` 的 Linux 构建默认以 stub 编译（不链接），此时 IFC 转换走内置轻量面片解析器回退——这类构建不包含 IfcOpenShell 目标代码，上述第 2 条义务不触发。
4. Boost 1.83 为宽松许可（Boost Software License 1.0），无 copyleft 义务，仅随 IfcOpenShell 链接时引入。

---

## 6. 发布前合规检查清单

- [x] 项目自身许可证文件 `LICENSE`（Apache-2.0）与 `NOTICE`
- [x] 直接运行时依赖第三方许可证文本集中在 `licenses/`
- [x] OCCT 的 LGPL 2.1 与 Open CASCADE Exception 文本及归属声明
- [x] openNURBS 许可文本（`licenses/opennurbs-LICENSE.txt`）与归属、修改记录
- [x] `opencascade.cjs` 的修改记录
- [x] 商业 CAD 桥接引擎（CrossManager 等）明确为外部可选组件，不随包分发、不破解
- [x] Docker 镜像随附 `NOTICE` + `licenses/`（含本文件），OCCT 动态链接、openNURBS 静态链接的归属与修改记录同步
- [ ] 实际发布仓库/安装包中再次核对完整依赖树（含传递依赖）的许可证文本
- [ ] 如引入 FreeCAD、Assimp 等组件，逐项补充准确版本的许可证与传递依赖审查
