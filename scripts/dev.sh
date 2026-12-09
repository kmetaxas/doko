#!/usr/bin/env bash
# One-command local dev: start Postgres, build, and run the server.
#
#   nix develop -c ./scripts/dev.sh
#
# Ctrl-C stops the server (leave Postgres running, or `./scripts/db.sh down`).

set -euo pipefail

cd "$(dirname "$0")/.."

./scripts/db.sh up
make build
exec ./bin/doko serve -c doko.yaml
