# 格式兼容矩阵（需求 §19.1）

支持状态按「输入格式 → 输出格式」逐项定义，不由扩展名列表自动推定。验证环境：Windows 10/11 x64、Node.js 22.23.4、OpenCascade 7.4 (WASM)、STEP AP214（`AUTOMOTIVE_DESIGN`）。目标 CAD 软件的交叉兼容验收待确认（见 `docs/test-baseline.md`）。

| 输入格式 | 输出格式 | 支持状态 | 适用范围 / 限制 | 验证环境与版本 |
| --- | --- | --- | --- | --- |
| STL（ASCII / 二进制） | STEP / STP (AP214) | **支持（核心方向）** | 三角面网格型 B-Rep 表达；封闭流形输出 `MANIFOLD_SOLID_BREP`，开放网格输出 `OPEN_SHELL`；单文件 ≤100 MB、≤300,000 面；默认毫米，可选源单位 mm/cm/m/in 换算为 mm 输出；不恢复参数化曲面/特征 | 本机引擎 + OpenCascade 7.4 回读；`scripts/acceptance.mjs` 12 个代表性样本 |
| IGES / IGS | STEP / STP (AP214) | **支持** | OpenCascade 读取并原样转写曲面/壳体，不强行缝合为实体；沿用源文件单位；仅含曲线/点/二维图形时拒绝 | OpenCascade 7.4 (WASM)；`tests/fixtures/mounting_block.igs` 6 面回读通过 |
| SLDPRT | STEP / STP | **有限支持（需桥接）** | 需用户自备合法授权的 CrossManager Advanced CLI 或自定义本机命令；未接入时明确报 `E_BRIDGE_REQUIRED`，不伪造结果 | 依赖用户本机桥接引擎，未内置；以 `tests/api.test.mjs` mock-bridge 验证调度链路 |
| SLDASM | STEP / STP | **有限支持（需桥接）** | 同上；装配层级与组件命名是否保留由桥接引擎决定 | 同上 |
| PRT | STEP / STP | **有限支持（需桥接）** | 同上；可通过 `CX_BRIDGE_PRT_FORMAT` 区分 `CREO` 与 `UNIGRAPHICS` | 同上 |
| X_T | STEP / STP | **有限支持（需桥接）** | 同上（Parasolid） | 同上 |
| JT | STEP / STP | **有限支持（需桥接）** | 同上 | 同上 |
| SAT | STEP / STP | **有限支持（需桥接）** | 同上（ACIS） | 同上 |
| ZIP / RAR / 7Z 压缩包 | 其中受支持的模型文件 → STEP | **支持（容器导入）** | 单包 ≤100 MB、包内 ≤50 文件、单文件 ≤100 MB；拒绝加密包、嵌套压缩包、路径穿越与不支持格式；逐项校验与独立错误提示 | `tests/api.test.mjs`（ZIP、加密、嵌套）+ `scripts/e2e.mjs`（浏览器 ZIP 导入） |
| OBJ / 3MF / PLY / GLB / GLTF / STEP / STP / 3DM / IFC / DWG / DXF | STEP / STP | **规划中 / 未开放** | 需求 §17.1 列为候选输入，尚未逐项实现与验证；界面不展示为可用方向，也不触发上传 | — |

## 输出规格

- 扩展名：`.stp`（STP 与 STEP 指同一类目标交换格式）
- 标准：STEP AP214，`FILE_SCHEMA(('AUTOMOTIVE_DESIGN { 1 0 10303 214 1 1 1 1 }'))`
- 几何表达：三角面网格型 B-Rep（`ADVANCED_FACE` / `PLANE` + `SURFACE_CURVE` + 双面 `PCURVE`），**非参数化 NURBS 曲面重建**
- 单位：STL 路径输出统一 `SI_UNIT(.MILLI.,.METRE.)`（毫米），源坐标按所选单位换算；IGES 与桥接路径沿用源文件单位
- 命名：输出名由源文件名清洗而成并附唯一任务后缀，**不会静默覆盖已有文件**

## 扩展规则

新增转换方向必须：完成文件识别、实现与验证、补充错误提示与兼容性测试、更新本矩阵与回归验证既有方向；未上线能力不得在界面中呈现为可用。
