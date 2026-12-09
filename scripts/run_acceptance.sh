#!/usr/bin/env bash
# batch68-go-safety-auth-06 — full dynamic acceptance pipeline.
# Face 1: step-by-step operation count for one successful answer (<= 2).
# Face 2: exactly 10,000 replay/rollback/out-of-bounds/downgrade/expiry
#         samples, 100% precise rejection, zero allowances.
# Also: gofmt/vet, unit tests, repeated runs, race detector, concurrent
# stress with CPU/heap profiles and a Go execution trace, plus JSONL request
# tracing. All evidence lands in artifacts/acceptance.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

export GOCACHE="${GOCACHE:-/tmp/uid74372-gocache}"
export GOPATH="${GOPATH:-/tmp/uid74372-gopath}"
export GOTMPDIR="${GOTMPDIR:-/tmp}"
mkdir -p "$GOCACHE" "$GOPATH" "$GOTMPDIR"

ART="artifacts/acceptance"
mkdir -p "$ART"

{
  echo "timestamp=$(date -Is)"
  go version
  echo "GOOS=$(go env GOOS) GOARCH=$(go env GOARCH)"
  echo "cpus=$(nproc)"
  echo "GOCACHE=$GOCACHE GOPATH=$GOPATH"
  uname -a
} > "$ART/environment.txt"
cat "$ART/environment.txt"

echo "== [1/7] gofmt =="
find . -name '*.go' -not -path './.git/*' -print0 | xargs -0 gofmt -l > "$ART/gofmt.txt"
if [[ -s "$ART/gofmt.txt" ]]; then
  echo "gofmt reported unformatted files:" >&2
  cat "$ART/gofmt.txt" >&2
  exit 1
fi
echo "gofmt clean"

echo "== [2/7] go vet =="
go vet ./... 2>&1 | tee "$ART/vet.log"

echo "== [3/7] unit tests (count=1) =="
go test ./... -count=1 2>&1 | tee "$ART/unit.log"

echo "== [4/7] repeated tests (count=3) =="
go test ./... -count=3 2>&1 | tee "$ART/repeat-count3.log"

echo "== [5/7] race detector (count=1) =="
go test -race ./... -count=1 2>&1 | tee "$ART/race.log"

echo "== [6/7] build acceptance harness =="
go build -o /tmp/uid74372-acceptance ./verify

echo "== [7/7] dynamic acceptance (face1 + face2 10000 + stress + trace) =="
/tmp/uid74372-acceptance --mode=all --outdir="$ART" --seed=20261209 \
  --stress-workers=64 --stress-challenges=64 --stress-seq=12 --stress-requests=20000 \
  2>&1 | tee "$ART/dynamic-acceptance.log"

echo "== artifact listing =="
ls -lh "$ART"
echo "ACCEPTANCE_SCRIPT_OK"
