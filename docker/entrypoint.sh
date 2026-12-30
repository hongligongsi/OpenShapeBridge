#!/bin/sh
# 容器入口：设置服务器部署的默认值后启动 OpenShapeBridge 单二进制。
#
# 安全约定：容器内监听 0.0.0.0 以便端口映射访问；此时二进制强制要求 CX_AUTH_TOKEN，
# 或显式设置 CX_ALLOW_NO_TOKEN=1（无登录公开部署，任何人可上传）才放行。
# 这里只做一层提前报错（fail fast），真正的策略判定在 main.go 的启动前检查里。
set -e

: "${CX_HOST:=0.0.0.0}"
: "${CX_DATA_DIR:=/data}"
export CX_HOST CX_DATA_DIR

if [ -z "${CX_AUTH_TOKEN:-}" ] && [ -z "${CX_ALLOW_NO_TOKEN:-}" ]; then
  echo "错误：服务器部署必须设置 CX_AUTH_TOKEN 访问令牌（或显式设 CX_ALLOW_NO_TOKEN=1 选择无登录公开部署）。" >&2
  echo "示例：docker run -e CX_AUTH_TOKEN=\$(openssl rand -hex 32) -p 5178:5178 openshapebridge" >&2
  exit 1
fi

exec /app/OpenShapeBridge
