# Docker 服务器部署指南（docs/docker-deployment.md）

把 OpenShapeBridge 部署到 Docker 服务器，供团队或公网访问。镜像内是 **Go 完整链路**（OCCT 7.9.3 + openNURBS 静态库），功能与 Windows 单二进制一致；Node 回退后端不包含在镜像里。

> 隐私模型变化：本地模式承诺「零上传」；服务器部署后，需要 OCCT / openNURBS / IfcOpenShell 解码的文件（STEP、IGES、3DM、IFC 等）会**上传到你部署的这台服务器**处理，按保留期自动清理。查看器中浏览器直读格式（STL / OBJ / 3MF / PLY / GLB / GLTF / DXF）只在浏览器内解析、不经过服务器；在模型格式转换将这些网格转换为 STEP 时，仍需上传到服务器由内置引擎处理。界面文案会随部署模式自动切换，如实反映这一点。

## 1. 前置条件

- **方式 A（直接拉镜像，推荐）**：macOS（Intel / Apple Silicon）、Linux、Windows 均可；Docker 24+ 与 Docker Compose v2，≥ 2 GB 内存（大模型建议 4 GB+）。无需编译、无需访问 GitHub/npm。
- **方式 B（本地源码构建）**：x86_64 或 arm64 Linux / macOS，≥ 4 GB 内存（OCCT 编译期），约 5 GB 磁盘；构建机需可访问 GitHub（拉取 OCCT / openNURBS 源码）与 npm registry。

## 2. 快速开始

### 方式 A：直接拉取官方多架构镜像（推荐，macOS / Linux / Windows 通用）

Docker 容器运行的是 Linux，因此 **macOS 不需要 `.dmg` / `.app` 安装包，也不需要 Windows 的 zip/DLL 包**；直接拉取 `ghcr.io/hongligongsi/openshapebridge` 即可，镜像同时包含 `linux/amd64` 与 `linux/arm64`，Apple Silicon（M 系列）原生运行、无需 Rosetta / QEMU 模拟。

```bash
# 1) 在 docker-compose.yml 同目录写 .env（二选一）
echo "CX_ALLOW_NO_TOKEN=1" > .env       # 无登录公开部署：无需登录、任何人可上传
# 或：echo "CX_AUTH_TOKEN=$(openssl rand -hex 32)" > .env   # 鉴权部署（推荐给公网）

# 2) 拉取与本机架构匹配的镜像并启动（秒级，无需编译）
docker compose pull && docker compose up -d

# 3) 浏览器打开 http://localhost:5178（远程服务器换 http://<服务器>:5178）
#    鉴权部署输入 .env 里的 CX_AUTH_TOKEN 登录；无登录公开部署直接进入。
```

裸 `docker run` 等价写法：

```bash
docker run -d --name osb --restart unless-stopped \
  -e CX_ALLOW_NO_TOKEN=1 \
  -v osb-data:/data \
  -p 5178:5178 \
  ghcr.io/hongligongsi/openshapebridge:latest
```

> 若 `docker pull` 报 401 / `denied`：GHCR 包首次发布可能仍是私有，需在 GitHub 仓库右侧 **Packages → openshapebridge → Package settings → Change visibility → Public** 点一次公开（工作流会尝试自动公开，但失败不影响镜像推送）。

### 方式 B：本地从源码构建（离线 / 自定义 Dockerfile）

```bash
# 1) .env 配置同上（CX_ALLOW_NO_TOKEN=1 或 CX_AUTH_TOKEN=...）

# 2) 首次构建 20–40 分钟（OCCT 7.9.3 源码编译占大头；Apple Silicon 建议 ≥ 6 GB 内存）
docker compose up -d --build
```

裸 `docker run` 等价写法：

```bash
docker build -f docker/Dockerfile -t openshapebridge .
docker run -d --name osb --restart unless-stopped \
  -e CX_ALLOW_NO_TOKEN=1 \
  -v osb-data:/data \
  -p 5178:5178 \
  openshapebridge
```

未设置 `CX_AUTH_TOKEN` 且未设置 `CX_ALLOW_NO_TOKEN=1` 时，入口脚本与二进制都会**拒绝启动**——非回环监听不配令牌是不可接受的默认值；设了豁免开关则放行为无登录公开部署（启动时打醒目警告）。

## 3. 访问控制与安全

OpenShapeBridge 支持三种部署姿态，按「是否设置令牌 / 豁免开关」自动切换：

| 姿态 | 配置 | 行为 |
|---|---|---|
| 本地模式（默认） | 什么都不设 | 仅监听 127.0.0.1，零上传，无登录页 |
| 鉴权服务器模式（推荐） | 设 `CX_AUTH_TOKEN` | 全 API 需令牌，前端登录门；文件仅上传到你的服务器 |
| 无登录公开部署 | 设 `CX_ALLOW_NO_TOKEN=1`，不设令牌 | 无任何鉴权对外开放，任何人可上传；启动时打醒目警告 |

> 非回环监听 + 无令牌 + 无豁免开关 = 拒绝启动（二进制与入口脚本双重兜底）。「无登录公开部署」必须显式设 `CX_ALLOW_NO_TOKEN=1`，不会有任何静默裸奔路径。

| 机制 | 说明 |
|---|---|
| 访问令牌 | `CX_AUTH_TOKEN` 设置后，除 `/api/health` 外全部 API 需携带令牌；前端显示登录门。令牌可从 `Authorization: Bearer`、`X-Auth-Token`、`?token=`（SSE / 下载专用）三处传入 |
| 无令牌豁免 | `CX_ALLOW_NO_TOKEN=1` 显式选择「无需登录、随意上传」的公开姿态。仅当未设令牌时生效；启动横幅与 stderr 均给出风险提示。适合信任网络内共享或刻意完全公开的场景 |
| Host 白名单 | `CX_ALLOWED_HOSTS`（逗号分隔，支持 `*`）控制允许的 Host 头；默认 `*` 便于直接 IP 访问，公网请收紧为实际域名 |
| 非 root 运行 | 容器内以 `osb` 用户运行，数据只写 `/data` 卷 |
| HTTPS | 应用本身不做 TLS；**公网开放访问必须**在前面加 HTTPS 反向代理（见下） |

### HTTPS 反向代理示例

Caddy（自动签发 Let's Encrypt）：

```
converter.example.com {
    reverse_proxy 127.0.0.1:5178
}
```

nginx：

```nginx
server {
    listen 443 ssl;
    server_name converter.example.com;
    ssl_certificate     /etc/letsencrypt/live/converter.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/converter.example.com/privkey.pem;

    client_max_body_size 210m;   # 略大于 200 MB 单文件上限
    proxy_read_timeout 600s;     # 大文件转换等待
    proxy_request_buffering off; # 流式转发上传，避免代理层先落盘一份

    location / {
        proxy_pass http://127.0.0.1:5178;
        proxy_set_header Host $host;
        proxy_http_version 1.1;
        proxy_set_header Connection "";   # SSE 长连接需要
    }
}
```

把 `CX_ALLOWED_HOSTS` 设为 `converter.example.com` 与访问用的域名一致（反代转发的 `Host` 已由上面的 `proxy_set_header Host` 保留）。

## 4. 环境变量

| 变量 | 含义 | 默认 | 说明 |
|---|---|---|---|
| `CX_AUTH_TOKEN` | 访问令牌 | 空 | 非空即进入服务器模式（登录门 + 全 API 校验）；请用长随机串（如 `openssl rand -hex 32`）。无登录公开部署则留空并设 `CX_ALLOW_NO_TOKEN=1` |
| `CX_ALLOW_NO_TOKEN` | 无令牌豁免开关 | 空 | 设 `1` 且未设令牌时，服务无鉴权对外开放（任何人可上传）；`1` / `true` / `yes` / `y` 均可，其余值视为关闭 |
| `CX_HOST` | 监听地址 | 容器内 `0.0.0.0` | 非回环监听时必须设置 `CX_AUTH_TOKEN` 或 `CX_ALLOW_NO_TOKEN=1` |
| `CX_ALLOWED_HOSTS` | Host 头白名单 | compose 里 `*` | 逗号分隔；公网建议收紧为实际域名 |
| `CX_DATA_DIR` | 数据目录 | 容器内 `/data` | 已挂卷，勿改 |
| `CX_RETENTION_HOURS` | 输出保留小时数 | `24` | 越小越隐私安全 |
| `CX_CONVERT_TIMEOUT_MS` | 单任务转换超时 | `180000`（compose 示例 300000） | 到时子进程强杀 |
| `CX_MAX_STL_TRIANGLES` | STL 三角面上限 | `4000000` | 按内存调整 |
| `CX_DWG_CONVERTER_CMD` | 外部 DWG 转换器命令 | 空（自动探测 PATH 中的 dwg2dxf） | 需含 `{input}` 与 `{output}` 占位符；容器版已内置 dwg2dxf，一般无需配置 |
| `OSB_PORT` | 宿主机端口（compose） | `5178` | 端口映射用 |

其余转换相关变量（`CX_BRIDGE_CMD`、`CX_COPLANAR_*` 等）见 `docs/project-structure.md` §11.1，均可通过 compose 的 `environment` 透传。

## 5. 数据、备份与升级

- 数据全在 `osb-data` 卷的 `/data`：`uploads/`（暂存输入，转换成功即删）、`outputs/`（成品，按保留期清理）、`history.json`（任务记录）。
- 备份：`docker run --rm -v osb-data:/data -v $(pwd):/backup debian tar czf /backup/osb-data.tar.gz -C /data .`
- 清空：应用内「隐私与安全 → 彻底清除」，或直接删卷：`docker compose down -v`
- 升级：用官方镜像部署时执行 `docker compose pull && docker compose up -d`；本地源码构建部署时执行 `git pull && docker compose up -d --build`。镜像重建后旧卷数据不受影响。

## 6. 已知限制

- **压缩包格式**：ZIP / 7Z / RAR4 可直接导入（镜像内 p7zip）；**RAR5 需另行安装 `p7zip-rar`** 或改用 ZIP / 7Z。
- **原生 CAD 桥接**（SLDPRT / PRT / X_T / JT / SAT 等）：需要你拥有合法授权的转换引擎，镜像内不含。可在 compose 里挂载后设 `CX_BRIDGE_CMD`（见 `docs/bridge-engine.md`），否则这些格式按设计报「需授权桥接」。
- **DWG**：容器镜像内置 GNU LibreDWG 的 `dwg2dxf`（GPL-3.0，独立进程，源码在镜像构建阶段从 GNU 官方下载），DWG 预览开箱即用；R2021 及更高版本的 DWG 不支持（LibreDWG 上游限制）。Windows 本机运行时请执行 `scripts/build-libredwg.ps1` 构建并把 `programs` 目录加入 PATH，或用 `CX_DWG_CONVERTER_CMD` 指向 ODA File Converter。
- **IFC**：容器镜像不含 IfcOpenShell 精确几何内核（构建时长与体积权衡；LGPL-3.0 静态链接需另行履行合规义务）。镜像构建以 `OSB_NO_IFCOPENSHELL` stub 编译，IFC 转换与预览自动回退内置轻量 IFC-SPF 解析器——只认三角化 / 面片几何（`IfcTriangulatedFaceSet` / `IfcPolygonalFaceSet` / `IfcFacetedBrep`），纯参数化 IFC 会明确报 `E_IFC_NO_GEOMETRY`，不伪造几何。需要精确链路时，在源码构建（`scripts/build-ifcopenshell.ps1` + `scripts/build-go.ps1`）里提供 `IFCO_ROOT`。
- 本地源码构建需能访问 GitHub 与 npm；内网离线构建请直接拉取 GHCR 预构建镜像，或自行镜像这两个源。
- **镜像架构**：GHCR 官方镜像为 `linux/amd64` + `linux/arm64` 多架构 manifest，x86_64 服务器与 Apple Silicon Mac 均原生运行；本地 `--build` 时按宿主机架构构建（ARM 上 OCCT 编译时间更长）。
- **镜像与 Windows 发行包的差异**：镜像不含 IfcOpenShell 精确 IFC 内核（IFC 走轻量面片回退），但内置 GNU LibreDWG `dwg2dxf` 与 p7zip；Windows 发行包正好相反（含 IfcOpenShell，DWG 需另装 LibreDWG）。详见上文与 `format-matrix.md`。

## 7. 构建与发布原理（docker/Dockerfile 四阶段 + GitHub Actions）

1. **frontend**：`node:22` 构建 Vite 产物（由 Go 二进制 `go:embed` 内嵌）；
2. **occt**：源码编译 OpenCascade **V7_9_3**（与 Windows 版 MSYS2 包同版本，关闭 Draw），安装到 `/opt/occt` 并 strip；
3. **builder**：`golang:1.24` 调 `scripts/build-linux.sh` —— CMake 构建 openNURBS 静态库（含 vendored freetype / Z_PREFIX zlib / android_uuid，统一 `-fno-strict-aliasing`）后 CGO 链接出单二进制；
4. **runtime**：`debian:bookworm-slim` + p7zip + OCCT 动态库（LGPL + Open CASCADE Exception，声明见 `/app/NOTICE` 与 `/app/licenses`）。

Linux 主机不走 Docker 也可直接 `bash scripts/build-linux.sh`（需自备 OCCT，`OCCT_ROOT` 指定前缀）。

自动化发布由 `.github/workflows/docker-publish.yml` 完成：推送 `v*` tag 或手动触发 Actions 的「Publish Docker images」后，amd64（`ubuntu-24.04`）与 arm64（`ubuntu-24.04-arm`）在各自原生 runner 并行构建，再合并为同一个多架构 manifest 推送到 `ghcr.io/hongligongsi/openshapebridge:latest`（及版本标签）。这样 Mac 用户无需本地编译 OCCT 即可获得与本机芯片匹配的镜像。

## 8. 故障排查

| 现象 | 处理 |
|---|---|
| `docker compose pull` 报 401 / `denied` | GHCR 包尚未公开：在 GitHub Packages 页面把 `openshapebridge` 可见性改为 Public，再重试 |
| 容器启动即退出，日志报「必须设置 CX_AUTH_TOKEN」 | `.env` 里补上 `CX_AUTH_TOKEN` 后 `docker compose up -d`；或确实要无登录公开部署就设 `CX_ALLOW_NO_TOKEN=1` |
| 401「需要访问令牌」 | 登录页输入 `.env` 中的令牌；换过令牌需退出登录（侧栏）后重登 |
| 403「该 Host 不在允许列表内」 | `CX_ALLOWED_HOSTS` 没包含实际访问域名；补上或临时用 `*` |
| 上传大文件被代理拒绝 | nginx 补 `client_max_body_size 210m`（见上文示例） |
| SSE 进度不推送 | 反代需支持长连接（nginx 示例已含 `Connection ""` 与 `proxy_http_version 1.1`） |
| RAR 导入报不支持 | RAR5 需 `p7zip-rar`；或改用 ZIP / 7Z |
