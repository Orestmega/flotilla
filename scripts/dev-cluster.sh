#!/usr/bin/env bash
# Starts or stops a local multi-node flotilla cluster for development:
# one control plane and three agents (node-1, node-2 in zone=a; node-3 in zone=b).
#
# For normal use you don't need this: just run "flotilla".
#
#   ./scripts/dev-cluster.sh up      # build and start
#   ./scripts/dev-cluster.sh down    # stop everything
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
state="$root/.cluster"
data="$state/data"
pidfile="$state/pids"

down() {
  if [[ -f "$pidfile" ]]; then
    while read -r pid; do kill "$pid" 2>/dev/null || true; done <"$pidfile"
    rm -f "$pidfile"
    echo "cluster stopped"
  else
    echo "no cluster running"
  fi
}

up() {
  [[ -f "$pidfile" ]] && down
  mkdir -p "$state"
  cd "$root"
  if [[ "${NO_BUILD:-}" != "1" ]]; then
    echo "building flotilla..."
    go build -o bin/ ./cmd/flotilla
  fi

  start() { # name, args...
    local name=$1
    shift
    nohup "$root/bin/flotilla" "$@" >"$state/$name.out" 2>"$state/$name.log" &
    echo $! >>"$pidfile"
    printf "started %-8s pid %-6s log .cluster/%s.log\n" "$name" "$!" "$name"
  }

  start server server --data-dir "$data"
  for _ in $(seq 50); do [[ -f "$data/auth.json" ]] && break; sleep 0.1; done
  token="$(sed -n 's/.*"clusterToken": *"\([^"]*\)".*/\1/p' "$data/auth.json")"

  start node-1 agent --token "$token" --name node-1 --labels zone=a --cpu 4 --memory 4Gi --port-range 20000-20999 --data-dir "$state/node-1"
  start node-2 agent --token "$token" --name node-2 --labels zone=a --cpu 4 --memory 4Gi --port-range 21000-21999 --data-dir "$state/node-2"
  start node-3 agent --token "$token" --name node-3 --labels zone=b --cpu 2 --memory 2Gi --port-range 22000-22999 --data-dir "$state/node-3"

  cat <<EOF

Dashboard:  http://127.0.0.1:7070  (choose a password on first visit)
CLI:        export FLOTILLA_DATA_DIR="$data"
            ./bin/flotilla get nodes
            ./bin/flotilla apply -f examples/echo.yaml
Stop with:  ./scripts/dev-cluster.sh down
EOF
}

case "${1:-up}" in
  up) up ;;
  down) down ;;
  *) echo "usage: $0 [up|down]" >&2; exit 1 ;;
esac
