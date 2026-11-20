#!/usr/bin/env bash
# Runs KUnion with cost reports on this machine: a Postgres in Docker whose
# data lives in a named volume (the cost history survives restarts), and the
# server in remote mode against a kube context, in the background.
#
#   AWS_PROFILE=my-costs hack/finops-local.sh start   # build, start Postgres and KUnion
#   hack/finops-local.sh status
#   hack/finops-local.sh logs
#   hack/finops-local.sh stop                         # stop KUnion and Postgres (the volume stays)
#
# AWS_PROFILE names a profile with read-only cost access (docs/finops.md,
# "IAM policy"). KUBE_CONTEXT (default: the current context), ADDR
# (127.0.0.1:8080), PG_PORT (55433), FINOPS_MAX_REQUESTS (100 a day) and
# KUNION_HOME (~/.local/share/kunion: binary, log, pid) override the defaults.
set -euo pipefail

cd "$(dirname "$0")/.."
HOME_DIR=${KUNION_HOME:-$HOME/.local/share/kunion}
ADDR=${ADDR:-127.0.0.1:8080}
PG_NAME=kunion-finops-pg
PG_VOLUME=kunion-finops-pg
PG_PORT=${PG_PORT:-55433}
DSN="postgres://postgres:kunion@127.0.0.1:${PG_PORT}/postgres?sslmode=disable"
PID="$HOME_DIR/kunion.pid"
LOG="$HOME_DIR/kunion.log"

running() { [ -f "$PID" ] && kill -0 "$(cat "$PID")" 2>/dev/null; }

start_pg() {
  if docker ps --format '{{.Names}}' | grep -qx "$PG_NAME"; then return; fi
  if docker ps -a --format '{{.Names}}' | grep -qx "$PG_NAME"; then
    docker start "$PG_NAME" >/dev/null
  else
    docker run -d --name "$PG_NAME" --restart unless-stopped --cpus=1 --memory=512m \
      -e POSTGRES_PASSWORD=kunion -p "127.0.0.1:${PG_PORT}:5432" -v "$PG_VOLUME:/var/lib/postgresql/data" postgres:17 >/dev/null
  fi
  for _ in $(seq 1 30); do
    docker exec "$PG_NAME" pg_isready -U postgres >/dev/null 2>&1 && return
    sleep 1
  done
  echo "Postgres did not start; see: docker logs $PG_NAME" >&2
  exit 1
}

case "${1:-}" in
start)
  : "${AWS_PROFILE:?set AWS_PROFILE to a profile with read-only cost access}"
  if running; then echo "KUnion is already running (pid $(cat "$PID")) on http://$ADDR"; exit 0; fi
  mkdir -p "$HOME_DIR"
  echo "building…"
  GOMAXPROCS=${GOMAXPROCS:-2} go build -o "$HOME_DIR/kunion" ./cmd/server
  start_pg
  ctx=${KUBE_CONTEXT:-$(kubectl config current-context)}
  AWS_PROFILE=$AWS_PROFILE nohup "$HOME_DIR/kunion" -kube-context "$ctx" -auth-mode none -addr "$ADDR" \
    -audit-store=postgres -pg-dsn="$DSN" -finops -finops-ce-max-requests="${FINOPS_MAX_REQUESTS:-100}" >>"$LOG" 2>&1 &
  echo $! >"$PID"
  for _ in $(seq 1 30); do
    if curl -sf -o /dev/null "http://$ADDR/healthz"; then
      echo "KUnion is running on http://$ADDR/#/costs (pid $(cat "$PID"), context $ctx, profile $AWS_PROFILE)"
      exit 0
    fi
    running || break
    sleep 1
  done
  echo "KUnion did not start; the end of $LOG:" >&2
  tail -20 "$LOG" >&2
  exit 1
  ;;
stop)
  if running; then kill "$(cat "$PID")" && echo "KUnion stopped"; fi
  rm -f "$PID"
  docker stop "$PG_NAME" >/dev/null 2>&1 && echo "Postgres stopped (volume $PG_VOLUME kept)" || true
  ;;
status)
  if running; then echo "KUnion: running (pid $(cat "$PID")) on http://$ADDR"; else echo "KUnion: stopped"; fi
  docker ps --format '{{.Names}}: {{.Status}}' | grep -x "$PG_NAME: .*" || echo "$PG_NAME: stopped"
  curl -sf "http://$ADDR/api/v1/finops/sources" 2>/dev/null | python3 -c '
import json, sys
d = json.load(sys.stdin); st = d["state"]
print("costs: last refresh", st.get("lastRefresh", "never"), "| requests this month", d["requestsMonth"], "($%.2f)" % d["requestCostMonth"],
      "| error:", st.get("lastError") or "none", "| warnings:", st.get("warnings") or "none")' || true
  ;;
logs)
  tail -n 50 -f "$LOG"
  ;;
*)
  sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
  exit 2
  ;;
esac
