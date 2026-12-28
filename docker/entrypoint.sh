#!/bin/sh
# 容器入口：设置服务器部署的默认值后启动 OpenShapeBridge 单二进制。
#
# 安全约定：容器内监听 0.0.0.0 以便端口映射访问；此时二进制会强制要求 CX_AUTH_TOKEN
# （见 cmd/openshapebridge/main.go 的启动前检查），未设置时服务拒绝启动而不是裸奔。
set -e

: "${CX_HOST:=0.0.0.0}"
: "${CX_DATA_DIR:=/data}"
export CX_HOST CX_DATA_DIR

if [ -z "${CX_AUTH_TOKEN:-}" ]; then
  echo "错误：服务器部署必须设置 CX_AUTH_TOKEN 访问令牌。" >&2
  echo "示例：docker run -e CX_AUTH_TOKEN=\$(openssl rand -hex 32) -p 5178:5178 openshapebridge" >&2
  exit 1
fi

exec /app/OpenShapeBridge
