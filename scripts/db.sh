#!/usr/bin/env bash
# Manage Doko's local Postgres cluster.
#
# Uses whatever postgres binaries are on PATH (run it inside `nix develop` to
# use the flake's postgresql_16, or with your system postgres — just be
# consistent, since a cluster is tied to the version that created it).
#
#   ./scripts/db.sh up        # init (if needed), start, create db (if needed)
#   ./scripts/db.sh down      # stop
#   ./scripts/db.sh status    # is it running?
#   ./scripts/db.sh log       # tail the server log
#
# Overridable via env: DOKO_PGDATA, DOKO_PG_PORT, DOKO_PG_USER, DOKO_PG_DB.

set -euo pipefail

PGDATA="${DOKO_PGDATA:-$HOME/.local/share/doko/pg}"
PGPORT="${DOKO_PG_PORT:-5432}"
PGUSER="${DOKO_PG_USER:-doko}"
PGDB="${DOKO_PG_DB:-doko}"
PGLOG="${DOKO_PG_LOG:-$HOME/.local/share/doko/pg.log}"
PGSOCKET="${DOKO_PG_SOCKET:-$HOME/.local/share/doko/pg-socket}"

cmd="${1:-help}"

case "$cmd" in
  up)
    mkdir -p "$(dirname "$PGDATA")" "$PGSOCKET"

    if [ ! -f "$PGDATA/PG_VERSION" ]; then
      echo "initializing cluster at $PGDATA ..."
      initdb -D "$PGDATA" -U "$PGUSER" --auth=trust >/dev/null
    fi

    if pg_ctl -D "$PGDATA" status >/dev/null 2>&1; then
      echo "postgres already running"
    else
      echo "starting postgres on :$PGPORT ..."
      pg_ctl -D "$PGDATA" -o "-p $PGPORT -k $PGSOCKET" -l "$PGLOG" start
    fi

    if ! psql -h localhost -p "$PGPORT" -U "$PGUSER" -d postgres -tAc \
        "select 1 from pg_database where datname = '$PGDB'" | grep -q 1; then
      echo "creating database $PGDB ..."
      createdb -h localhost -p "$PGPORT" -U "$PGUSER" "$PGDB"
    fi

    echo "ready: postgres://$PGUSER@localhost:$PGPORT/$PGDB"
    ;;
  down)
    pg_ctl -D "$PGDATA" stop
    ;;
  status)
    pg_ctl -D "$PGDATA" status
    ;;
  log)
    tail -f "$PGLOG"
    ;;
  *)
    echo "usage: $0 {up|down|status|log}"
    exit 1
    ;;
esac
