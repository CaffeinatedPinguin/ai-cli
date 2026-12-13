#!/usr/bin/env bash
# One entry point for CI and local runs: vet -> test -> build.
# CI runs it with a 12 minute limit. Locally (Git Bash on Windows): ./scripts/ci.sh
set -euo pipefail

go vet ./...
go test -timeout 5m ./...
go build ./...
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
go build -o "$fixture/chaos" .
# A Windows exec.Command worker needs a native executable. The fixture
# shell worker runs on Linux, while Git Bash covers integration directly.
case "$(uname -s)" in
  MINGW*|MSYS*) CHAOS_BIN="" bash scripts/rounds-test.sh ;;
  *) CHAOS_BIN="$fixture/chaos" bash scripts/rounds-test.sh ;;
esac
