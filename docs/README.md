# OpenShapeBridge 文档中心

这里是项目全部文档的索引。按你的角色找到对应的阅读路线，不必从头读到尾。

> 项目主页与快速开始见仓库根目录的 [`README.md`](../README.md)；英文 / 中文双语版见 [`README.bilingual.md`](../README.bilingual.md)；面向使用者的 [GitHub Wiki](https://github.com/hongligongsi/OpenShapeBridge/wiki) 是独立仓库，首页跟随本页与 README 同步（见下方维护约定第 6 条）。
> 发现文档与代码不一致时，以代码为准，并顺手修正文档。

---

## 按角色阅读

### 我是使用者，只想把模型转成 STEP

1. [`../README.md`](../README.md) —— 支持的格式、大小限制、快速开始。
2. [`../SECURITY.md`](../SECURITY.md) —— 文件会不会离开本机、保留多久、怎么彻底删除。
3. [`format-matrix.md`](format-matrix.md) —— 我的「输入 → 输出」组合到底支不支持、有什么限制。
4. 需要转 SolidWorks / Creo / Parasolid 等原生格式？→ [`bridge-engine.md`](bridge-engine.md)。
5. 转出来在 CAD 里打开有问题？→ [`test-baseline.md`](test-baseline.md) 看已知限制与验收结论。

### 我是开发者，第一次接手这个项目

1. [`project-structure.md`](project-structure.md) —— **先读这个。** 每个文件 / 目录是干什么的、谁依赖谁、改东西该动哪里。
2. [`../README.md`](../README.md) 第 3、5、6 节 —— 快速开始、目录结构、API。
3. [`go-backend.md`](go-backend.md) —— Go 后端的关键设计、构建步骤、与 Node 版的差异。
4. 需要加一种格式？→ `project-structure.md` §10.3「扩展点」给了完整清单。
5. 需要理解「为什么这样设计」？→ `project-structure.md` §12「设计逻辑与注意事项」。
6. [`../需求文档.md`](../需求文档.md) —— 产品需求文档。代码注释里大量 `§x.y` 引用的就是它的章节号。

### 我负责测试与验收

1. [`test-baseline.md`](test-baseline.md) —— 测试基线、代表性样本、通过标准、验收结论。
2. [`acceptance-results.json`](acceptance-results.json) —— 验收脚本的机器可读原始数据。
3. [`folder-test-report.md`](folder-test-report.md) —— 真实样本批量转换测试报告。
4. 怎么跑测试：`../README.md` 第 8 节；`project-structure.md` §12.4 有「改了什么至少要跑什么」的对照表。

### 我负责合规、法务或对外发布

1. [`../SECURITY.md`](../SECURITY.md) —— 安全设计与隐私承诺。
2. [`compliance-self-assessment.md`](compliance-self-assessment.md) —— ISO/IEC 27001 & 27701 控制域自评。
3. [`../compliance/certificate.json`](../compliance/certificate.json) —— 认证状态的唯一数据源（当前 `not_certified`）。
4. [`third-party-notices.md`](third-party-notices.md) —— 第三方依赖清单与许可证；全文在 [`../licenses/`](../licenses/)。
5. [`../NOTICE`](../NOTICE) —— 版权、Open CASCADE LGPL 声明、商标与认证声明。
6. 对外文案：[`about.md`](about.md)（一页纸项目总览）、[`promotion-copy.md`](promotion-copy.md)（仓库 About / Release 导语 / 社区推广文案与口径红线）、[`official-readme.md`](official-readme.md)（官网 / 发行页）、[`wiki-entry-draft.md`](wiki-entry-draft.md)（百科条目）、[`../README.bilingual.md`](../README.bilingual.md)（英文 / 中文双语 README）。
7. [`opensource-benchmark.md`](opensource-benchmark.md) —— 参考了哪些开源项目、如何避免许可证污染。

---

## 全部文档一览

| 文档 | 一句话说明 | 主要读者 | 什么时候必须更新 |
| --- | --- | --- | --- |
| [`about.md`](about.md) | 关于本项目：定位、能力、架构、部署姿态、许可合规与诚实的边界（一页纸总览） | 所有人 / 对外发布 | 版本发布、能力或部署姿态变化时 |
| [`promotion-copy.md`](promotion-copy.md) | 对外简介与推广文案：GitHub About、Release 导语、社区短文与口径红线 | 对外发布 | 功能、边界或版本变化时 |
| [`../README.md`](../README.md) | 项目主页：功能、格式、限制、快速开始、API | 所有人 | 功能、格式、限制、API 有任何变化 |
| [`../README.bilingual.md`](../README.bilingual.md) | 英文 / 中文双语版 README：概述、功能、快速开始、安装、使用、配置、API、贡献指南、许可证 | 国际用户 / 对外发布 | **与 `README.md` 同步**：功能、格式、限制、配置项、API 变化时两种语言一起改 |
| [`../SECURITY.md`](../SECURITY.md) | 安全设计与隐私承诺 | 用户 / 合规 | 安全机制或数据策略变化 |
| [`../需求文档.md`](../需求文档.md) | 产品需求文档（PRD），章节号被代码注释引用 | 开发者 / 产品 | 需求变更时（历史文档，一般不改） |
| [`project-structure.md`](project-structure.md) | 项目结构说明：每个文件的作用、依赖、扩展点 | 开发者 | **新增 / 删除 / 移动任何文件或目录** |
| [`go-backend.md`](go-backend.md) | Go 后端设计、构建、运行期依赖、与 Node 版差异 | 开发者 | Go 后端架构或构建方式变化 |
| [`bridge-engine.md`](bridge-engine.md) | 原生 CAD 桥接引擎接入指南 | 用户 / 开发者 | 桥接配置方式、占位符、支持的格式变化 |
| [`format-matrix.md`](format-matrix.md) | 输入 × 输出格式兼容矩阵 | 用户 / 开发者 | 任何格式的支持状态变化 |
| [`test-baseline.md`](test-baseline.md) | 测试基线与验收报告 | 测试 / 验收 | 测试样本、通过标准、验收结论变化 |
| [`acceptance-results.json`](acceptance-results.json) | 验收脚本原始数据 | 测试 | 每次运行 `npm run acceptance` 后 |
| [`folder-test-report.md`](folder-test-report.md) | 真实样本批量转换测试报告 | 测试 | 新一轮真实样本测试后 |
| [`compliance-self-assessment.md`](compliance-self-assessment.md) | ISO 控制域自评 | 合规 | 安全 / 隐私机制变化 |
| [`third-party-notices.md`](third-party-notices.md) | 第三方依赖与许可证清单 | 合规 / 发布 | 任何依赖的增减或版本变化 |
| [`opensource-benchmark.md`](opensource-benchmark.md) | 开源借鉴清单 | 开发者 | 新参考了某个开源项目时 |
| [`official-readme.md`](official-readme.md) | 对外展示版 README（官网 / 发行页） | 用户 | 功能与格式矩阵变化 |
| [`wiki-entry-draft.md`](wiki-entry-draft.md) | 维基百科风格条目草稿（含站内链接目标与规则页的核对记录） | 对外发布 | 功能、许可、架构等基本事实变化；**每次投稿前**按文末「核对记录」重新核对条目名与规则页（它们会随维基百科的编辑而变化） |

仓库根目录的合规文件（不在本目录）：[`LICENSE`](../LICENSE)（Apache 2.0）、[`NOTICE`](../NOTICE)（版权与第三方声明）、[`compliance/certificate.json`](../compliance/certificate.json)（认证登记）、[`licenses/`](../licenses/)（第三方许可证全文）。

---

## 文档维护约定

1. **代码改动带动文档更新**：改了格式表就更新 `format-matrix.md` 与 `README.md` 的格式表；改了文件结构就更新 `project-structure.md`；改了安全机制就更新 `SECURITY.md`。上表「什么时候必须更新」一列是硬要求。
2. **不写没落实的承诺**：隐私页与 `SECURITY.md` 的每一条都应当是可核验的。认证状态只认 `compliance/certificate.json`，不展示虚构证书。
3. **数字要有来源**：体积、耗时、面数等实测数据注明测试条件（见 `test-baseline.md`、`README.md` 已知限制一节）。
4. **中文为主，英文对照**：全部面向用户的文档使用中文；代码标识符、命令、格式名保持原文。`README.bilingual.md` 是唯一的英文对照版，先写中文再写英文，两半的章节编号、表格行数与数字必须一一对应，不要只改一种语言。
5. **行尾**：与仓库其他文件一致，工作区 CRLF（`core.autocrlf=true`）。
6. **GitHub Wiki 同步**：<https://github.com/hongligongsi/OpenShapeBridge/wiki> 不在本仓库里，而在独立仓库 `https://github.com/hongligongsi/OpenShapeBridge.wiki.git`（`master` 分支），克隆后直接提交推送。`Home.md` 是面向使用者的精简首页：功能、格式、限制、环境变量或文档索引变化时一并更新，并把页末「最后核对」日期改成当天。它与 `wiki-entry-draft.md`（写给维基百科 Wikipedia 的投稿底稿）不是一回事。
