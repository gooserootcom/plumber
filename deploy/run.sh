#!/usr/bin/env bash
# Plumber by Gooseroot — control script.
# Usage: ./run.sh start | stop | restart | status | logs | foreground
set -euo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$DIR"

BIN="$DIR/goose"
ENV_FILE="$DIR/goose.env"
PID_FILE="$DIR/goose.pid"
LOG_FILE="$DIR/goose.log"

if [[ ! -f "$ENV_FILE" ]]; then
  cp "$DIR/goose.env.example" "$ENV_FILE"
  echo "Created $ENV_FILE from the example. Edit it, then run this again."
  exit 1
fi
set -a; source "$ENV_FILE"; set +a

running() { [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; }

case "${1:-}" in
  start)
    if running; then echo "Already running (pid $(cat "$PID_FILE"))"; exit 0; fi
    nohup "$BIN" server >>"$LOG_FILE" 2>&1 &
    echo $! >"$PID_FILE"
    sleep 1
    if running; then echo "Started (pid $(cat "$PID_FILE")), logs: $LOG_FILE"
    else echo "Failed to start, see $LOG_FILE"; rm -f "$PID_FILE"; exit 1; fi
    ;;
  stop)
    if ! running; then echo "Not running"; rm -f "$PID_FILE"; exit 0; fi
    pid="$(cat "$PID_FILE")"; kill "$pid"
    for _ in $(seq 1 15); do kill -0 "$pid" 2>/dev/null || break; sleep 1; done
    kill -0 "$pid" 2>/dev/null && kill -9 "$pid"
    rm -f "$PID_FILE"; echo "Stopped"
    ;;
  restart) "$0" stop; "$0" start ;;
  status)  if running; then echo "Running (pid $(cat "$PID_FILE"))"; else echo "Not running"; exit 1; fi ;;
  logs)    tail -f "$LOG_FILE" ;;
  foreground) exec "$BIN" server ;;
  *) echo "Usage: $0 {start|stop|restart|status|logs|foreground}"; exit 2 ;;
esac
