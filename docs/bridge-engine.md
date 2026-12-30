# 原生 CAD 格式桥接引擎接入指南

STL、OBJ、PLY、GLB、GLTF、IGES / IGS、STEP / STP、3DM、IFC 由内置引擎离线完成；而 **SLDPRT、SLDASM、PRT、X_T、JT、SAT** 等原生 CAD 格式需要商业 CAD 解码器。本软件**不捆绑、不破解**任何商业内核，只提供与用户自备、合法授权的本机命令行转换器对接的桥接层。

未配置桥接时，这些格式会明确失败并给出 `E_BRIDGE_REQUIRED` 与指引；配置后可在本机直接转换，文件仍不离开设备。

---

## 1. 方案 A：DATKIT CrossManager Advanced CLI

CrossManager 的命令行接口属于 **Advanced 版**功能，免费版仅提供图形界面。请先确认你已拥有合法授权与 Advanced CLI 组件（`dtk_CrossManagerCmd_x64.exe`、`dtkConfig.dtk`、`schema/`）。

### Windows PowerShell 设置（当前会话）

```powershell
$env:CX_CROSSMANAGER_CMD = 'C:\Program Files\DATKIT\CrossManager\dtk_CrossManagerCmd_x64.exe'
$env:CX_CROSSMANAGER_CONFIG = 'C:\Program Files\DATKIT\CrossManager\dtkConfig.dtk'
$env:CX_CROSSMANAGER_SCHEMA = 'C:\Program Files\DATKIT\CrossManager\schema'
npm start
```

若 CLI 已在 `PATH` 中，且 `dtkConfig.dtk` 与 `schema` 与可执行文件同目录，则无需设置任何环境变量，软件会自动探测。

### 永久设置（Windows 用户级）

```powershell
[Environment]::SetEnvironmentVariable('CX_CROSSMANAGER_CMD', 'C:\Program Files\DATKIT\CrossManager\dtk_CrossManagerCmd_x64.exe', 'User')
```

重启终端后生效。

### 调用参数顺序

软件按 DATKIT 文档记载的顺序调用：

```text
[CLI] [输入文件] [输出文件] [dtkConfig.dtk] [schema 目录] [输入格式] STEP
```

输入格式映射（以你实际安装版本的格式列表为准）：

| 扩展名 | 传入格式名 |
| --- | --- |
| `.sldprt` / `.sldasm` | `SOLIDWORKS` |
| `.prt` | `CREO`（默认；可通过 `CX_BRIDGE_PRT_FORMAT=UNIGRAPHICS` 切换为 NX） |
| `.x_t` | `PARASOLID` |
| `.jt` | `JT` |
| `.sat` | `ACIS` |
| `.3dm` | `RHINO` |
| `.stl` / `.igs` / `.iges` / `.step` / `.stp` | 内置引擎优先，不经桥接 |

---

## 2. 方案 B：自定义桥接命令 `CX_BRIDGE_CMD`

任何支持「输入文件 → 输出 STEP」的本机命令行转换器都可接入。优先级高于 CrossManager。

```powershell
$env:CX_BRIDGE_CMD = '"C:\Tools\cadconv.exe" --in {input} --out {output} --format {format}'
npm start
```

`CX_BRIDGE_CMD` 会按引号分词后**直接 `spawn`（不经过 shell）**，因此含空格的可执行文件路径必须用双引号包裹。

### 可用占位符

| 占位符 | 含义 |
| --- | --- |
| `{input}` | 临时纯英文短路径输入文件，如 `C:\...\cx_bridge_1234_ab12cd34\input.x_t` |
| `{output}` | 同目录下的 `output.stp` |
| `{format}` | 输入格式名（`SOLIDWORKS` / `CREO` / `UNIGRAPHICS` / `PARASOLID` / `JT` / `ACIS` / …） |
| `{ext}` | 小写扩展名（不含点） |
| `{sourceFormat}` | 界面显示名，如 `X_T` |
| `{dir}` | 桥接临时工作目录 |

模板必须包含可执行程序，并同时包含 `{input}` 与 `{output}`，否则状态会显示配置错误。

### PowerShell 调用自带脚本的示例

```powershell
$env:CX_BRIDGE_CMD = 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File "C:\Tools\my-convert.ps1" -Input {input} -Output {output} -Format {format}'
```

---

## 3. 其他环境变量

| 变量 | 说明 |
| --- | --- |
| `CX_BRIDGE_PRT_FORMAT` | `.prt` 的输入格式名，默认 `CREO`，可设 `UNIGRAPHICS` |
| `CX_BRIDGE_TMP` | 桥接临时目录的父目录，默认系统临时目录 |

---

## 4. 稳定性设计与故障排查

桥接执行时：

1. 输入被复制到 `os.tmpdir()/cx_bridge_<pid>_<rand>/input.<ext>` —— **纯英文短路径**，规避部分 CAD 转换器对中文路径、空格或长路径的兼容问题。
2. 输出必须是 `output.stp` 且大于 200 字节，否则视为失败。
3. 整个 worker 受桥接超时（默认 300 秒）保护，超时强制结束；失败不会中断队列中的其他文件。
4. 工作目录在 `finally` 中删除，不残留中间文件。

常见错误：

| 错误码 | 原因与处理 |
| --- | --- |
| `E_BRIDGE_REQUIRED` | 未配置桥接；按上文设置 `CX_CROSSMANAGER_CMD` 或 `CX_BRIDGE_CMD` |
| `E_BRIDGE_CONFIG` | 命令模板引号未闭合，或缺少 `{input}` / `{output}` |
| `E_BRIDGE_FAILED` | 转换器退出码非 0，或未生成有效 STEP；核对许可、格式名、Advanced 版 CLI 与安装目录 |
| `E_TIMEOUT` | 超过 300 秒；复杂装配体可使用 `CX_BRIDGE_TIMEOUT_MS` 延长 |

> **合规提醒**：桥接进程由你在自己设备上安装与授权。请仅接入可信的本机转换器；第三方桥接的网络与许可行为由接入方负责。本软件不提供破解、注册机或授权绕过。
