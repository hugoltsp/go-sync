#!/usr/bin/env bash
# Runs the constitution's build-pipeline gate: gofmt, go vet, golangci-lint.
set -euo pipefail

cd "$(dirname "$0")/.."

echo "==> gofmt -l ."
UNFORMATTED="$(gofmt -l .)"
if [ -n "$UNFORMATTED" ]; then
	echo "$UNFORMATTED"
	echo "gofmt found unformatted files (see above)"
	exit 1
fi

echo "==> go vet ./..."
go vet ./...

echo "==> golangci-lint run"
if command -v golangci-lint >/dev/null 2>&1; then
	golangci-lint run
else
	echo "golangci-lint not installed, skipping (install: https://golangci-lint.run/welcome/install/)"
fi

echo "==> all checks passed"
