# 桌面版测试基线与代表性样本验收报告（需求 §18）

> 本报告由 `node scripts/acceptance.mjs` 生成，机器可读原始数据保存在 `docs/acceptance-results.json`。同一脚本可重复运行并获得可比较结论。
> **范围说明**：本阶段为桌面本地验证；目标 CAD 软件及版本仍属需求 §10 / §18.5 待确认事项，因此「可由约定 CAD 软件打开」一项尚未完成，以下兼容性结论仅基于 OpenCascade 7.4 (WASM) 独立回读。

## 1. 测试环境

| 项目 | 实测值 |
| --- | --- |
| 操作系统 | Windows 10/11 x64（内核 10.0.26340） |
| CPU | 12th Gen Intel(R) Core(TM) i9-12900H，20 逻辑核心 |
| 内存 | 31.7 GB |
| Node.js | v22.23.4 |
| 转换设置 | STL → STEP AP214；默认源单位 mm；字符集 ASCII 产品名 |
| 回读验证器 | OpenCascade 7.4 (WASM) `STEPControl_Reader`，ShapeType 2 = `TopAbs_SOLID` |
| 目标 CAD 软件 | **待确认**（需求 §18.1 尚未指定） |
| 运行方式 | 启动 `npm start` → 浏览器打开 `http://127.0.0.1:5178`，无需登录 |

## 2. 代表性样本结果

判定口径：通过 = 生成非空 STEP、封闭样本经 OpenCascade 回读为 SOLID、包围盒尺寸与输入（乘单位系数）一致；开放样本如实输出曲面壳体；异常样本按预期拒绝且不误报成功。

| 样本 | 类别 | 面数 | 输入大小 | STEP 大小 | 写出耗时 | 校验耗时 | OCCT 回读 | 表达 | 最大尺寸偏差 | 结论 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- | ---: | --- |
| ascii_box | ASCII STL · 简单平面 | 4 | 391 B | 7,178 B | 8 ms | 1 ms | 746 ms | SOLID | 0 mm | 通过 |
| binary_box | 二进制 STL · 简单平面 | 12 | 684 B | 18,003 B | 14 ms | 2 ms | 72 ms | SOLID | 0 mm | 通过 |
| cylinder | 二进制 STL · 圆柱面 | 128 | 6,484 B | 190,474 B | 11 ms | 3 ms | 455 ms | SOLID | 0 mm | 通过 |
| cone | 二进制 STL · 圆锥面 | 64 | 3,284 B | 95,827 B | 5 ms | 1 ms | 187 ms | SOLID | 0 mm | 通过 |
| spur_gear | 二进制 STL · 细密齿形 | 576 | 28,884 B | 893,510 B | 20 ms | 2 ms | 1,507 ms | SOLID | 0 mm | 通过 |
| torus | 二进制 STL · 圆环面 | 2,304 | 115,284 B | 3,722,758 B | 59 ms | 6 ms | 5,869 ms | SOLID | 0 mm | 通过 |
| threaded_cylinder | 二进制 STL · 螺纹起伏 | 9,312 | 465,684 B | 15,599,193 B | 198 ms | 23 ms | 23,238 ms | SOLID | 0 mm | 通过 |
| sphere_64x32 | 二进制 STL · 高面数自由曲面 | 3,968 | 198,484 B | 6,560,552 B | 106 ms | 9 ms | 9,939 ms | SOLID | 0 mm | 通过 |
| unit_inch_box | 二进制 STL · 英寸单位换算 | 12 | 684 B | 18,220 B | 14 ms | 1 ms | 31 ms | SOLID | 0 mm | 通过 |
| open_single_triangle | 异常 · 开放网格 | 1 | 134 B | 3,528 B | 4 ms | 1 ms | — | OPEN_SHELL | 0 mm | 通过（如实输出曲面壳体） |
| empty_file | 异常 · 空文件 | — | 0 B | — | — | — | — | — | — | 按预期拒绝 `E_STL_FORMAT` |
| garbage | 异常 · 扩展名与内容不符 | — | 28 B | — | — | — | — | — | — | 按预期拒绝 `E_STL_FORMAT` |

说明：
- **写出耗时**为自研流式 STEP 写出器耗时（毫秒级），**OCCT 回读耗时**仅用于验收验证，不属于用户实际转换流程。
- 单位换算样本中，源坐标 10×10×10 英寸（×25.4）输出包围盒为 254×254×254 mm，尺寸偏差 0 mm。
- 复杂几何（螺纹、圆环面、高面数球面）均能成功生成 STEP 并通过 SOLID 回读，但输出仍是**三角面网格型 STEP**，不会自动变成可编辑的螺纹特征或参数化 NURBS 曲面；文件体积与下游 CAD 打开耗时随面数显著增长。

## 3. 边界与错误场景覆盖

| 场景 | 验证方式 | 结果 |
| --- | --- | --- |
| 单文件 >200 MB | `tests/api.test.mjs` + `scripts/e2e.mjs`（201 MB STL） | 前后端双重拦截，413 `E_FILE_TOO_LARGE`，不落盘 |
| 大文件耗时提示（≥20 MB） | `scripts/e2e.mjs`（20.7 MB STL） | 转换前弹窗确认，说明文件越大耗时越长 |
| 空文件 / 不支持扩展名 | `tests/api.test.mjs` + `scripts/e2e.mjs` | 400 / 415，明确中文原因与建议 |
| STL 损坏 / 非流形 / 开放边 | `tests/engine.test.mjs` + 本报告 | 如实输出曲面壳体并给出顶部质量警告，不伪造实体 |
| 压缩包 50 文件上限 / 加密 / 嵌套 / 路径穿越 | `tests/api.test.mjs` | 明确错误码与提示，拒绝整包 |
| 超时 / 子进程崩溃 / 取消任务 | `tests/api.test.mjs` + `JobManager` 设计 | 独立 worker 被 `SIGKILL`，队列继续，已完成结果保留 |
| 下载链接过期（>24 小时） | `tests/api.test.mjs` 与保留策略 | 410 `E_OUTPUT_EXPIRED`，提示重新转换 |
| 重复提交 / 同名输出 | `JobManager.createJobs` 与唯一输出文件名 | 排队中任务去重；输出不静默覆盖 |
| 彻底清除 | `tests/api.test.mjs` + `scripts/e2e.mjs` | 上传、输出、临时文件与历史全部清零 |

## 4. 自动化测试汇总

- `npm test`：25/25 通过（引擎 + API）
- `npm run e2e`：30/30 通过（真实浏览器，含截图 `screenshots/`）
- `npm run test:go`：`go test ./...` 全部通过（引擎单测 + 接口回归）
- `npm run acceptance`：12/12 通过（代表性样本验收）

## 5. 待确认的测试基线（需求 §18.5）

1. 目标 CAD 软件名称与版本（建议至少两种独立软件交叉验证）。
2. Windows 最低支持版本与最低硬件配置（当前仅为开发机基线）。
3. 关键尺寸允许误差与验收用途定义（当前仅在 STEP 文本与 OCCT 回读中核对包围盒，偏差 0 mm）。
4. 桌面版最终最大网格面数与 200 MB 限制的产品确认（当前实现为硬约束）。
5. 可公开发布的代表性测试样本来源与授权。

## 6. Go 后端（默认入口）验证记录

| 项目 | 实测值 |
| --- | --- |
| 后端形态 | 纯 Go 单二进制 `go-backend/dist/OpenShapeBridge.exe`（15.16 MB，前端已内嵌；含静态链接的 openNURBS） |
| 工具链 | Go 1.27.5 + MinGW-w64 (UCRT) g++ 16.2.0，CGO 链接 OpenCascade 7.9.3（MSYS2 UCRT 构建）与 openNURBS v9.2 静态库 |
| 运行期依赖 | `go-backend/dist/` 同级 139 个 DLL（约 200 MB），由 `scripts/assemble-runtime.py` 按导入闭包裁剪；openNURBS 为静态链接，不增加运行期 DLL |
| 引擎单测 | `go test ./internal/engine` 全部通过：STL 解析/单位、封闭与开放网格写出、网格修复准确率回归、OCCT 回读 Go 写出的实体、OCCT 读取 IGES 并写出 STEP、4 个官方 Rhino 3DM 样本的内置解码与错误码 |
| 内置 3DM 解码 | `tests/fixtures/opennurbs/` 覆盖 B-rep / 挤出 / 网格 / SubD 四类几何；转换结果经 OCCT 回读校验，单位统一换算为 mm |
| 接口回归 | `go test ./internal/server` 全部通过（含真实子进程转换，见 `docs/go-backend.md` 第 4 节清单） |
| 浏览器端到端 | `node scripts/e2e.mjs` 默认拉起 Go 版：24/24 通过，截图已更新至 `screenshots/` |
| STL 齿轮样本 | 576 面、封闭实体、下载 STEP 约 872 KB，与 Node 版输出结构一致 |
| IGES 样本 | 6 面、曲面壳体、`OpenCascade (CGO 原生内核)`，输出 STEP 约 28 KB |
