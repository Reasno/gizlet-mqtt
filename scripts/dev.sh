#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mode=${1:-}
[ $# -eq 0 ] || shift
case "$mode" in
  build|package)
    for target in "$@"; do
      [ "$target" = aarch64-unknown-linux-gnu ] || {
        echo "Only aarch64-unknown-linux-gnu is supported" >&2; exit 2;
      }
    done
    exec ./scripts/package.sh
    ;;
  test)
    [ -z "$(gofmt -l cmd internal)" ] || { echo "Run gofmt on cmd and internal" >&2; exit 1; }
    go vet ./...
    go test -race -count=1 ./...
    cargo fmt --manifest-path settings/Cargo.toml --check
    cargo test --manifest-path settings/Cargo.toml --locked
    "${PYTHON:-python3}" scripts/pack.py verify-current
    ;;
  run)
    echo "This service has no screen. Install dist/*.gzl and open Services → Gizlet MQTT. To run the daemon locally: go run ./cmd/ha-mqtt --config /path/to/config.json" >&2
    exit 1
    ;;
  *)
    echo "Usage: scripts/dev.sh {test|build|package|run}" >&2
    exit 2
    ;;
esac
