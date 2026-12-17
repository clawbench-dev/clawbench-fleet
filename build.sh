#!/usr/bin/env bash
# Build clawbench-fleet: frontend (Vue 3 + Vite) then backend (Go) with the
# frontend embedded into the single binary.
#
#   ./build.sh                     # 只构建
#   ./build.sh --restart           # 构建后重启本地开发实例（--dev，默认 127.0.0.1:30000）
#   ./build.sh --restart-skip-build # 不重新编译，只重启
set -euo pipefail
cd "$(dirname "$0")"

DO_RESTART=""
SKIP_BUILD=""
LISTEN="${FLEET_LISTEN:-127.0.0.1:30000}"

for arg in "$@"; do
  case "$arg" in
    --restart) DO_RESTART=1 ;;
    --restart-skip-build) DO_RESTART=1; SKIP_BUILD=1 ;;
    -h|--help)
      echo "用法: ./build.sh [--restart] [--restart-skip-build]"
      echo "  --restart              构建后重启本地开发实例（./clawbench-fleet --dev，监听 ${LISTEN}）"
      echo "  --restart-skip-build   不重新编译，只重启"
      echo "  环境变量 FLEET_LISTEN 可改监听地址，默认 ${LISTEN}"
      exit 0
      ;;
    *)
      echo "未知参数: $arg（./build.sh --help 看用法）" >&2
      exit 1
      ;;
  esac
done

if [ -z "$SKIP_BUILD" ]; then
  FLEET_VERSION="${FLEET_VERSION:-$(git describe --tags --always 2>/dev/null || echo 'dev')}"

  echo "==> building frontend"
  (cd web && npm ci --no-audit --no-fund 2>/dev/null || npm install --no-audit --no-fund)
  (cd web && npm run build)

  echo "==> embedding frontend"
  rm -rf internal/web/dist
  mkdir -p internal/web/dist
  cp -r web/dist/. internal/web/dist/
  # Keep the embed pattern valid for a clean checkout that has not been built.
  touch internal/web/dist/.gitkeep

  echo "==> building backend (static, no glibc dependency)"
  CGO_ENABLED=0 go build -ldflags "-X clawbench-fleet/internal/version.Version=${FLEET_VERSION}" \
    -o clawbench-fleet ./cmd/fleet

  echo "==> done: $(pwd)/clawbench-fleet (version ${FLEET_VERSION})"
fi

if [ -z "$DO_RESTART" ]; then
  exit 0
fi

if [ -f /etc/systemd/system/clawbench-fleet.service ]; then
  echo "这台机器装的是系统服务，请用: sudo systemctl restart clawbench-fleet" >&2
  exit 1
fi

PORT="${LISTEN##*:}"
LOG=".fleet-dev/fleet.log"
mkdir -p .fleet-dev

echo "==> restarting on ${LISTEN}"

# 先停掉占着这个端口的旧进程。只认 clawbench-fleet 自己的进程，端口被别人占了
# 就报错退出，不能顺手把别的程序杀了。
OLD_PID=""
if command -v ss >/dev/null 2>&1; then
  OLD_PID=$(ss -ltnp 2>/dev/null | grep ":${PORT} " | grep -o 'pid=[0-9]*' | head -1 | cut -d= -f2 || true)
fi
if [ -n "$OLD_PID" ]; then
  OLD_CMD=$(ps -o cmd= -p "$OLD_PID" 2>/dev/null || true)
  if [[ "$OLD_CMD" != *clawbench-fleet* ]]; then
    echo "端口 ${PORT} 被别的程序占着（pid ${OLD_PID}），不敢动它: ${OLD_CMD}" >&2
    exit 1
  fi
  echo "  停止旧进程 pid ${OLD_PID}"
  kill "$OLD_PID" 2>/dev/null || true
  for _ in $(seq 1 15); do
    kill -0 "$OLD_PID" 2>/dev/null || break
    sleep 1
  done
  if kill -0 "$OLD_PID" 2>/dev/null; then
    echo "  旧进程没退出，强制结束"
    kill -9 "$OLD_PID" 2>/dev/null || true
    sleep 1
  fi
else
  echo "  没有在跑的旧进程"
fi

# 重启后要能在当前终端退出后继续活着，所以放到新会话里跑。
if command -v setsid >/dev/null 2>&1; then
  setsid ./clawbench-fleet --dev --listen "${LISTEN}" >> "$LOG" 2>&1 &
else
  nohup ./clawbench-fleet --dev --listen "${LISTEN}" >> "$LOG" 2>&1 &
fi
NEW_PID=$!
echo "  新进程 pid ${NEW_PID}，日志 ${LOG}"

for _ in $(seq 1 30); do
  if ! kill -0 "$NEW_PID" 2>/dev/null; then
    echo "启动失败，进程已退出。日志最后几行:" >&2
    tail -n 20 "$LOG" >&2
    exit 1
  fi
  if curl -fsS -m 2 "http://${LISTEN}/api/health" >/dev/null 2>&1; then
    echo "==> 已重启: http://${LISTEN} ($(curl -fsS -m 2 "http://${LISTEN}/api/health" | sed 's/.*"version":"\([^"]*\)".*/\1/'))"
    exit 0
  fi
  sleep 1
done

echo "等了 30 秒端口还没起来，日志最后几行:" >&2
tail -n 20 "$LOG" >&2
exit 1
