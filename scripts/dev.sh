#!/usr/bin/env bash
# Start backend and frontend together. The backend must answer /healthz before
# the frontend starts, so the Vite proxy never points at a dead port.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
backend_port="${BACKEND_PORT:-8020}"
frontend_port="${FRONTEND_PORT:-3020}"
health_path="${HEALTH_PATH:-/healthz}"
backend_url="http://127.0.0.1:${backend_port}"
log_dir="$root/.dev"
mkdir -p "$log_dir"
pids=()

cleanup() {
  for pid in "${pids[@]:-}"; do
    kill "$pid" 2>/dev/null || true
  done
}
trap cleanup EXIT INT TERM

command -v go >/dev/null 2>&1 || { echo "缺少 go，请先安装 Go 工具链" >&2; exit 1; }
command -v pnpm >/dev/null 2>&1 || { echo "缺少 pnpm，请先安装 pnpm" >&2; exit 1; }
if [ ! -d "$root/web/node_modules" ]; then
  echo "前端依赖未安装，请先执行：make install" >&2
  exit 1
fi

echo "启动后端 :${backend_port}（日志 $log_dir/backend.log）"
( cd "$root" && exec env HTTP_ADDR=":${backend_port}" DATA_DIR="$root/data" go run ./cmd/preview-deployer ) \
  >"$log_dir/backend.log" 2>&1 &
pids+=("$!")

ready=""
for _ in $(seq 1 100); do
  if curl -fsS "${backend_url}${health_path}" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.3
done
if [ -z "$ready" ]; then
  echo "后端在 30s 内未就绪，日志末尾：" >&2
  tail -n 50 "$log_dir/backend.log" >&2 || true
  exit 1
fi

echo "启动前端 :${frontend_port}（/api -> ${backend_url}）"
( cd "$root/web" && exec env BACKEND_URL="$backend_url" pnpm dev --port "$frontend_port" ) &
pids+=("$!")

wait
