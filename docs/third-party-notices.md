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
| react-router-dom | 6.30.1 | MIT | npm | 工作台 / 记录 / 隐私页路由 | 无 | `licenses/react-router-dom-LICENSE.md` |
| three | 0.170.0 | MIT | npm / threejs.org | STL 三维本地预览 | 无 | `licenses/three-LICENSE` |
| lucide-react | 0.468.0 | ISC | npm / lucide.dev | 界面图标 | 无 | `licenses/lucide-react-LICENSE` |
| fflate | 0.8.4 | MIT | npm / github.com/101arrowz/fflate | ZIP 压缩包生成与导入（测试及验收辅助） | 无 | `licenses/fflate-LICENSE` |
| 7zip-bin | 5.2.0 | MIT | npm / github.com/7zip-bin | 随包提供本机 `7za` 二进制，用于 ZIP / 7Z 解包 | 无 | `licenses/7zip-bin-LICENSE.txt` |
| node-unrar-js | 2.0.2 | MIT（封装层）；内含 unrar C++ 源码编出的 WASM | npm / github.com/YuJianrong/node-unrar.js | RAR 压缩包只读解压 | 无 | `licenses/node-unrar-js-LICENSE.md` |
| OpenCascade（Go 版，CGO 动态库） | 7.9.3（MSYS2 UCRT 构建） | LGPL-2.1 + Open CASCADE Exception 1.0 | MSYS2 `mingw-w64-ucrt-x86_64-opencascade` | Go 版 `go-backend/dist` 下的 `libTK*.dll`：IGES→STEP 与 STEP 回读校验 | 无（仅按需复制动态库，未修改二进制） | `server/engine/vendor/OPEN_CASCADE_JS_LICENSE.txt`、`OPEN_CASCADE_EXCEPTION.txt` |
| OpenCascade 运行期传递依赖 | 随 MSYS2 仓库快照 | 各自上游许可证（含 LGPL-2.1、GPL-2.0-or-later、BSD、MIT、zlib 等） | MSYS2 UCRT64 仓库（`repo.msys2.org/mingw/ucrt64`） | Go 版 `go-backend/dist` 下与 OCCT 同目录的 DLL（如 freeimage、freetype、ffmpeg/x264/x265、tbb 等，由 `scripts/assemble-runtime.py` 按导入表裁剪） | 无 | 各上游包的许可证随 MSYS2 包分发，再分发前需逐项复核 |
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

## 4. 发布前合规检查清单

- [x] 项目自身许可证文件 `LICENSE`（Apache-2.0）与 `NOTICE`
- [x] 直接运行时依赖第三方许可证文本集中在 `licenses/`
- [x] OCCT 的 LGPL 2.1 与 Open CASCADE Exception 文本及归属声明
- [x] `opencascade.cjs` 的修改记录
- [x] 商业 CAD 桥接引擎（CrossManager 等）明确为外部可选组件，不随包分发、不破解
- [ ] 实际发布仓库/安装包中再次核对完整依赖树（含传递依赖）的许可证文本
- [ ] 如引入 FreeCAD、Assimp 等组件，逐项补充准确版本的许可证与传递依赖审查
