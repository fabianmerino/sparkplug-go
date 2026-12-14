#!/usr/bin/env bash
# Starts the end-to-end stack used by the web console tests (web/e2e):
# the Modbus simulator, an Edge Node (remote driver configuration enabled),
# the config server and a Primary Host with the console
# embedded, all against an MQTT broker already listening on localhost:1883.
#
#   make build-web build            # binaries with the console embedded
#   test/e2e/stack.sh start         # prints the working directory
#   (cd web && pnpm e2e)
#   test/e2e/stack.sh stop
#
# Needs python3 with pymodbus (<3.9). E2E_WORKDIR picks the working directory
# (default: a new temporary one); E2E_ADMIN_PASSWORD the first admin password.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
STATE=${E2E_STATE:-$ROOT/build/e2e-stack}

start() {
  local work=${E2E_WORKDIR:-$(mktemp -d)}
  mkdir -p "$work/config" "$work/data" "$(dirname "$STATE")"
  cp "$ROOT/config/config.example.yaml" "$work/config/config.yaml"
  cp "$ROOT/config/modbus_devices.yaml" "$work/config/"
  echo "$work" >"$STATE"
  cd "$work"

  python3 "$ROOT/test/simulators/modbus_server.py" >modbus.log 2>&1 &
  echo $! >modbus.pid
  sleep 1
  # The config server (own port and storage) backs the console's configuration screens.
  HTTP_PORT=8081 SPARKPLUG_SERVER_PORT=8081 SPARKPLUG_STORAGE_PATH="$work/data/config-server.db" \
    "$ROOT/build/config-server" >config-server.log 2>&1 &
  echo $! >config-server.pid
  SPARKPLUG_EDGE_NODE_ENABLED=true SPARKPLUG_EDGE_NODE_REMOTE_CONFIG=write \
    "$ROOT/build/edge-node" >edge.log 2>&1 &
  echo $! >edge.pid
  SPARKPLUG_CONFIG_SERVER_URL=http://localhost:8081 \
    SPARKPLUG_AUTH_ADMIN_PASSWORD=${E2E_ADMIN_PASSWORD:-admin-secret-1} \
    "$ROOT/build/sparkplug-host" serve >host.log 2>&1 &
  echo $! >host.pid

  # Ready once the host has seen the simulator's device metrics.
  local pass=${E2E_ADMIN_PASSWORD:-admin-secret-1}
  for _ in $(seq 1 60); do
    if curl -fsS -u "admin:$pass" http://localhost:8080/api/summary 2>/dev/null | grep -q '"writable":[1-9]'; then
      echo "$work"
      return 0
    fi
    sleep 1
  done
  echo "stack did not become ready; logs in $work" >&2
  tail -n 20 "$work"/*.log >&2
  return 1
}

stop() {
  [ -f "$STATE" ] || return 0
  local work
  work=$(cat "$STATE")
  for p in host edge config-server modbus; do
    if [ -f "$work/$p.pid" ]; then kill "$(cat "$work/$p.pid")" 2>/dev/null || true; fi
  done
  rm -f "$STATE"
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  *) echo "usage: $0 start|stop" >&2; exit 2 ;;
esac
