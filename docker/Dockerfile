# syntax=docker/dockerfile:1
# OpenShapeBridge 完整功能镜像（Go 单二进制，CGO 链接 OpenCascade 7.9.3 + openNURBS 静态库）。
#
# 多阶段构建：前端 → OCCT 7.9.3 → openNURBS + Go → 精简运行时。
# OCCT 编译占大头，首次构建约 20–40 分钟（视服务器 CPU 而定），之后走层缓存。
#
# 合规：镜像内 /app/NOTICE 与 /app/licenses 含 Apache-2.0 声明、LGPL-2.1 + Open CASCADE Exception
# （OCCT，动态链接）与 openNURBS 许可证全文，对应 docs/third-party-notices.md 的声明。

# ---------- 阶段 1：前端（Vite 构建，产物由 Go 二进制 go:embed 内嵌） ----------
FROM node:22-bookworm-slim AS frontend
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY tsconfig.json vite.config.ts index.html ./
COPY public ./public
COPY src ./src
RUN npm run build

# ---------- 阶段 2：OpenCascade 7.9.3（与 Windows 版 MSYS2 包同版本，仅关 Draw/文档） ----------
FROM debian:bookworm-slim AS occt
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential cmake git ca-certificates \
      libx11-dev libfreetype-dev libfontconfig1-dev \
      libgl1-mesa-dev libxmu-dev libxi-dev \
    && rm -rf /var/lib/apt/lists/*
ARG OCCT_REF=V7_9_3
RUN git clone --depth 1 --branch "$OCCT_REF" https://github.com/Open-Cascade-SAS/OCCT.git /tmp/occt
RUN cmake -S /tmp/occt -B /tmp/occt/build \
      -DCMAKE_BUILD_TYPE=Release \
      -DCMAKE_INSTALL_PREFIX=/opt/occt \
      -DBUILD_MODULE_Draw=OFF \
      -DBUILD_DOC_Overview=OFF \
 && cmake --build /tmp/occt/build -j"$(nproc)" \
 && cmake --install /tmp/occt/build \
 && find /opt/occt/lib -name '*.so*' -exec strip --strip-unneeded {} + \
 && rm -rf /tmp/occt

# ---------- 阶段 3：openNURBS 静态库 + Go 单二进制（scripts/build-linux.sh） ----------
FROM golang:1.24-bookworm AS builder
RUN apt-get update && apt-get install -y --no-install-recommends \
      cmake make git ca-certificates \
      libx11-dev libfreetype-dev libfontconfig1-dev \
    && rm -rf /var/lib/apt/lists/*
COPY --from=occt /opt/occt /opt/occt
WORKDIR /src
COPY go-backend ./go-backend
COPY scripts/build-linux.sh ./scripts/build-linux.sh
# 防御性去掉可能的 CRLF（Windows 工作区检出的脚本）；仓库 .gitattributes 已约定 *.sh 为 LF。
RUN sed -i 's/\r$//' scripts/build-linux.sh
COPY --from=frontend /app/dist ./dist
RUN bash scripts/build-linux.sh

# ---------- 阶段 3.5：GNU LibreDWG（dwg2dxf，DWG 预览的外部解码器） ----------
# DWG 是二进制专有格式，唯一合法开源解码器是 GPL-3.0 的 LibreDWG：以独立进程方式安装
# （不与本项目代码链接，Go 服务端在 PATH 中自动探测 dwg2dxf，见 internal/engine/preview.go）。
# GPL 合规：本阶段从 GNU 官方源码构建，构建配方即源码获取说明（对应 docs/docker-deployment.md）。
FROM debian:bookworm-slim AS libredwg
ARG LIBREDWG_VERSION=0.14
# build-essential 提供 gcc / libc6-dev / make：只装 gcc 时 autotools configure
# 会因缺少 C 标准库头文件报「C compiler cannot create executables」；
# pkg-config 是 libredwg 0.14 configure 的硬性依赖（缺少即报 pkg-config not found）。
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential pkg-config ca-certificates curl xz-utils \
    && rm -rf /var/lib/apt/lists/*
# --disable-python：configure 默认会为测试脚本查找 Python 解释器，
# 即使 --disable-bindings 也照样检查；本阶段只需 dwg2dxf，直接禁用以保持镜像精简。
# ftp.gnu.org 偶发连接超时（曾出现 133s 无响应），加自动重试避免整轮 30 分钟编译白跑。
RUN curl -fsSL --connect-timeout 30 --retry 5 --retry-all-errors --retry-delay 5 \
      "https://ftp.gnu.org/gnu/libredwg/libredwg-${LIBREDWG_VERSION}.tar.xz" \
      | tar xJ -C /tmp \
 && cd "/tmp/libredwg-${LIBREDWG_VERSION}" \
 && ./configure --disable-shared --disable-bindings --disable-python --disable-docs \
 && make -j"$(nproc)" \
 && cp programs/dwg2dxf /usr/local/bin/dwg2dxf \
 && /usr/local/bin/dwg2dxf --version

# ---------- 阶段 4：运行时（非 root，数据卷 /data，7za 支持压缩包导入） ----------
FROM debian:bookworm-slim AS runtime
# p7zip-full 提供 7za（ZIP / 7Z / RAR4 导入）；RAR5 需另行安装 p7zip-rar 或改用 ZIP/7Z。
# libx11-6 / libfreetype6 / libfontconfig1 为 OCCT TKService 运行期依赖（字体度量）。
RUN apt-get update && apt-get install -y --no-install-recommends \
      p7zip-full libx11-6 libfreetype6 libfontconfig1 libstdc++6 \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --create-home --home-dir /app --shell /usr/sbin/nologin osb
# OCCT 动态库（LGPL-2.1 + Open CASCADE Exception；动态链接便于接收方替换，声明见 /app/NOTICE）
COPY --from=occt /opt/occt/lib/ /usr/local/lib/
# dwg2dxf（GPL-3.0 的 GNU LibreDWG，独立进程，源码与构建配方见上方 libredwg 阶段）
COPY --from=libredwg /usr/local/bin/dwg2dxf /usr/local/bin/dwg2dxf
RUN ldconfig
COPY --from=builder /src/go-backend/dist/OpenShapeBridge /app/OpenShapeBridge
COPY NOTICE /app/NOTICE
COPY licenses /app/licenses
COPY docs/third-party-notices.md /app/licenses/third-party-notices.md
COPY docker/entrypoint.sh /app/entrypoint.sh
RUN sed -i 's/\r$//' /app/entrypoint.sh && chmod +x /app/entrypoint.sh \
 && mkdir -p /data && chown -R osb:osb /data /app
USER osb
ENV CX_HOST=0.0.0.0 CX_DATA_DIR=/data
EXPOSE 5178
ENTRYPOINT ["/app/entrypoint.sh"]
