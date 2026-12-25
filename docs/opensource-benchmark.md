# 开源项目借鉴清单（Benchmark）

> 目的：为 STL → STEP 引擎的后续迭代选定可借鉴的开源实现。
> 原则：**优先借鉴算法与接口设计，不直接复制代码**；如确需引用代码片段，必须保留原项目版权声明并在 `docs/third-party-notices.md` 登记。
> 调研日期：2026-12-25。参考仓库浅克隆在本机 `.workbuddy/refs/`（不入库）。

## 1. 选定项目

| 项目 | 许可证 | 语言 / 内核 | 我们重点借鉴什么 |
| --- | --- | --- | --- |
| [STL2STP](https://github.com/whyren0324/STL2STP) | MIT | Python + trimesh + OCP (OpenCascade) | ① 每个连通分量各自生成独立实体；② 共享拓扑快路径 + Sewing 兜底；③ JSON 验证报告（尺寸/拓扑/体积/分阶段耗时）；④ 直线/整圆解析边识别 |
| [2STEP-Converter](https://github.com/yaneony/2STEP-Converter) | MIT | Python + OpenCascade | ① Read → Sew → Fix → Refine → Write 流水线；② 拟合结果的自检与回退；③ 批处理与错误隔离 |
| [mesh2cad](https://github.com/emirmrkaljevic/mesh2cad) | MIT | Python + OpenCascade | ① 「拟合不好就回退面片实体，绝不猜」；② 偏差超限直接拒绝并给出退出码/原因；③ 参数化输出（step + py/scad）与命名参数 |
| [mayo](https://github.com/fougue/mayo) | BSD-2-Clause | C++ / Qt / OpenCascade | ① 成熟的格式读写与导出流程（STEP/IGES/STL/OBJ/glTF 等）；② 作为桌面端交互与文件过滤器的参考实现 |

**已核对许可证原文**：前三个仓库根目录均为 `MIT License`（Copyright 2026，作者分别为 Horen / YaneonY / Emir Mrkaljevic）；mayo 根目录 `LICENSE.txt` 为 `BSD 2-Clause`（Copyright 2016 Fougue SAS）。均可用于闭源/开源分发，保留版权与许可声明即可；BSD-2 无广告条款，商用无障碍。

## 2. 当前实现与借鉴点的差距

我们现在的链路（`go-backend/internal/engine/stepwriter.go`）：

```
读 STL → 顶点量化焊接 → 建边表与流形判定 → 每个三角面一个 ADVANCED_FACE → 写 STEP
```

对照四个项目，主要差距：

| 能力 | 现状 | 参考来源 |
| --- | --- | --- |
| 共面三角形合并（面数更少、CAD 里更好选） | 未做，逐三角面输出 | STL2STP / 2STEP / stltostp 的同类思路 |
| 断开网格按连通分量拆成多个实体 | 未做，全部塞进一个 shell | STL2STP |
| 直线/整圆解析边（可选中、可量测） | 未做，全部为折线边 | STL2STP |
| 圆柱/平面等解析面识别与拟合 | 未做（仅平面三角面） | mesh2cad / 2STEP |
| 转换验证报告（尺寸、体积、耗时分段） | 部分：有封闭性、面数、字节数、SHA-256 | STL2STP |
| 拟合失败回退与拒绝阈值 | 不适用（当前为直译，无拟合） | mesh2cad / 2STEP |

## 3. 建议的落地顺序（按投入产出比）

### 第一步（低风险、收益直接）：合并共面三角形

- **做法**：对相邻且法向/平面偏移一致的三角面做区域生长，合并为一个 `ADVANCED_FACE`（`EDGE_LOOP` 由区域边界半边串成，内环作 `FACE_BOUND`）。
- **收益**：平面多的模型（齿轮端面、方块、钣金件）输出面数显著下降，文件更小，在 CAD 中可整面选中；不改变几何形状与保真度语义。
- **代价**：需扩展写出器从「每面三角环」到「多边环 + 多环（带孔）」，并补单测；数值上需谨慎处理共面判定的容差。

### 第二步（中等）：按连通分量输出多个实体

- 参照 STL2STP：对网格做连通分量拆分，每个封闭分量输出独立的 `MANIFOLD_SOLID_BREP`，并在结果中列出分量数量与被跳过的碎片。
- 收益：多零件 STL（装配体导出）不再被错误缝成一个实体，转换结果在 CAD 的装配树里更干净。

### 第三步（中等）：直线 / 完整圆解析边

- 参照 STL2STP 的 `_candidate_feature_chains` / `_fit_line` / `_fit_circle`：对同一平面内的共线边串拟合直线，对共圆闭合边串拟合整圆，拟合成功才输出 `LINE` / `CIRCLE` 解析边，否则保留原折线。
- 收益：圆柱孔的边界在 CAD 中可量测、可选为圆；不改变面片本质。
- 注意：STL2STP 会在多实体 STL 上自动关闭该特性；我们若实现也要有稳定开关与失败回退。

### 第四步（高投入，暂缓）：解析曲面重建

- 平面 → 圆柱 → 圆锥/球/环面的顺序识别并用 OCCT 建解析面；拟合误差超阈即回退面片并给出原因（mesh2cad 的 `refine` / report 思路）。
- 风险：与需求文档 §15「保真度分级」和 §20「置信度」直接相关，必须先有实测阈值，否则只能作为实验特性。

## 4. 合规操作要求

1. **不整段复制上游代码**；借鉴算法步骤后用自己的语言与结构重写。
2. 若确需引用某段实现，在文件头注明来源仓库、提交号、原许可证，并在 `docs/third-party-notices.md` 增补条目；MIT 需保留原版权与许可声明。
3. 不引入 AGPL 项目（如 Mesh Mix-S2C）的代码；只可阅读其设计文档。
4. 上游 README 中的效果声明（例如某版本输出可在 NX 打开）只能作为参考，**不能写成我们的验收结论**；我们的兼容性结论以 `docs/test-baseline.md` 的实测记录为准。

## 5. 参考仓库快照（调研时）

| 仓库 | 默认分支 HEAD | 最近提交日期 |
| --- | --- | --- |
| emirmrkaljevic/mesh2cad | `0106ac4` | 2026-12-25 |
| whyren0324/STL2STP | `77be955` | 2026-08-03 |
| yaneony/2STEP-Converter | `c67af48` | 2026-10-02 |
| fougue/mayo | `6bc23c0` | 2026-12-02 |
