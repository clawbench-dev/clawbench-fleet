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

if [ ! -x ./clawbench-fleet ]; then
  if [ -n "$SKIP_BUILD" ]; then
    echo "找不到可执行的 ./clawbench-fleet，无法 --restart-skip-build；请先运行 ./build.sh" >&2
  else
    echo "构建后没有找到可执行的 ./clawbench-fleet" >&2
  fi
  exit 1
fi

PORT="${LISTEN##*:}"
LOG=".fleet-dev/fleet.log"
mkdir -p .fleet-dev

echo "==> restarting on ${LISTEN}"

# listener_pids prints the PIDs listening on a local TCP port. The port is an
# exact filter (sport = :PORT), so IPv6 and bound-host forms such as
# 127.0.0.1:30000 or [::1]:30000 both work and unrelated ports never match.
listener_pids() {
  local port="$1" out line
  command -v ss >/dev/null 2>&1 || return 0
  out=$(ss -ltnpH "sport = :${port}" 2>/dev/null || true)
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    case "$line" in
      State*) continue ;;
    esac
    printf '%s\n' "$line" | grep -o 'pid=[0-9]*' | cut -d= -f2 || true
  done <<< "$out" | sort -u
}

# is_fleet_pid refuses any PID whose executable name is not clawbench-fleet.
is_fleet_pid() {
  local pid="$1" name=""
  if [ -r "/proc/${pid}/comm" ]; then
    name=$(cat "/proc/${pid}/comm" 2>/dev/null || true)
  elif command -v ps >/dev/null 2>&1; then
    name=$(ps -o comm= -p "$pid" 2>/dev/null | tr -d '[:space:]' || true)
  fi
  [ "$name" = "clawbench-fleet" ]
}

OLD_PIDS=""
if command -v ss >/dev/null 2>&1; then
  mapfile -t OLD_PIDS < <(listener_pids "$PORT")
else
  echo "  没找到 ss 命令，跳过旧进程检查" >&2
fi
for pid in "${OLD_PIDS[@]}"; do
  [ -n "$pid" ] || continue
  if ! is_fleet_pid "$pid"; then
    echo "端口 ${PORT} 被别的程序占着（pid ${pid}），不敢动它" >&2
    exit 1
  fi
  echo "  停止旧进程 pid ${pid}"
  kill "$pid" 2>/dev/null || true
  for _ in $(seq 1 15); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 1
  done
  if kill -0 "$pid" 2>/dev/null; then
    echo "  旧进程没退出，强制结束"
    kill -9 "$pid" 2>/dev/null || true
    sleep 1
  fi
done
if [ ${#OLD_PIDS[@]} -eq 0 ]; then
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
  # setsid can fork, leaving $! as a short-lived wrapper; once the listener
  # appears, wait for the real PID to be healthy and report that PID.
  if command -v ss >/dev/null 2>&1; then
    mapfile -t LISTENING < <(listener_pids "$PORT")
    if [ ${#LISTENING[@]} -gt 0 ] && kill -0 "${LISTENING[0]}" 2>/dev/null &&
       ! is_fleet_pid "${LISTENING[0]}"; then
      echo "端口 ${PORT} 被别的程序重新占用（pid ${LISTENING[0]}），启动失败" >&2
      exit 1
    fi
  fi
  if curl -fsS -m 2 "http://${LISTEN}/api/health" >/dev/null 2>&1; then
    LIVE_PID="$NEW_PID"
    if command -v ss >/dev/null 2>&1; then
      mapfile -t LISTENING < <(listener_pids "$PORT")
      if [ ${#LISTENING[@]} -gt 0 ]; then
        LIVE_PID="${LISTENING[0]}"
      fi
    fi
    echo "==> 已重启: http://${LISTEN} (pid ${LIVE_PID}, $(curl -fsS -m 2 "http://${LISTEN}/api/health" | sed 's/.*"version":"\([^"]*\)".*/\1/'))"
    exit 0
  fi
  sleep 1
done

echo "等了 30 秒端口还没起来，日志最后几行:" >&2
tail -n 20 "$LOG" >&2
exit 1
