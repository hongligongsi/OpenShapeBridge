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
