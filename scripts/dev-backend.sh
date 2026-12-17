#!/bin/sh
# Builds and runs the backend for development behind the Vite dev server.
# DEV_PUBLIC is the origin browsers use (the Vite server), so OAuth
# callbacks and links point there.
set -eu
cd "$(dirname "$0")/.."
go build -o bin/chronicle ./cmd/chronicle
export CHRONICLE_HTTP_LISTEN="${CHRONICLE_HTTP_LISTEN:-127.0.0.1:8097}"
export CHRONICLE_HTTP_EXTERNAL_URL="${DEV_PUBLIC:-http://localhost:5173}"
export CHRONICLE_HTTP_TRUSTED_PROXIES="127.0.0.1/32"
export CHRONICLE_DATA_DIR="${CHRONICLE_DATA_DIR:-.data/dev}"
export CHRONICLE_LOG_FORMAT=text
export CHRONICLE_BOOTSTRAP_PASSWORD="${CHRONICLE_BOOTSTRAP_PASSWORD:-chronicle-dev}"
exec ./bin/chronicle serve
