#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

export GOCACHE="${GOCACHE:-$ROOT/.cache/oidc-gocache}"
export GOPATH="${GOPATH:-$ROOT/.cache/oidc-gopath}"
export GOTMPDIR="${GOTMPDIR:-$ROOT/.tmp-go}"
mkdir -p "$GOCACHE" "$GOPATH" "$GOTMPDIR" artifacts/acceptance

echo "[1/5] gofmt and vet"
test -z "$(gofmt -l oidc_request_object.go tests/zz_oidc_acceptance_test.go)"
go vet ./...

echo "[2/5] original and repository acceptance tests"
go test ./... -count=1 2>&1 | tee artifacts/acceptance/script-unit.log

echo "[3/5] repeated runs"
go test ./... -count=10 2>&1 | tee artifacts/acceptance/script-count10.log

echo "[4/5] race detector"
go test -race ./... -count=1 2>&1 | tee artifacts/acceptance/script-race.log

echo "[5/5] explicit 3x3000 sampling and trace scenarios"
go test ./tests \
  -run 'TestZZOidcAcceptanceThreeThousandMatrix|TestZZOidcRedirectTraceAndFrozenOrdinaryParameter|TestZZOidcConcurrentSingleWinnerAndSnapshotMix' \
  -count=1 -v 2>&1 | tee artifacts/acceptance/script-sampling.log

echo "OIDC_ACCEPTANCE_SCRIPT_OK"
