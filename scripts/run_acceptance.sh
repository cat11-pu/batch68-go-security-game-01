#!/usr/bin/env bash
# batch68-go-safety-sys-10 — full dynamic acceptance pipeline.
# Face 1: per-Link at most one attribute snapshot + one permission judgement,
#         protection chain <= 3 steps, generation fence fail-closed.
# Face 2: failure => zero count/entry change; success => exactly +1;
#         MaxLinksPerFile / MaxEntriesPerDir are exact ceilings with no
#         half-created entries. Plus race/stress/trace evidence.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

export GOCACHE="${GOCACHE:-/tmp/uid74410-gocache}"
export GOPATH="${GOPATH:-/tmp/uid74410-gopath}"
export GOTMPDIR="${GOTMPDIR:-/tmp}"
export GOFLAGS="${GOFLAGS:-} -buildvcs=false"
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

echo "== [1/8] gofmt =="
UNFMT="$(gofmt -l . | sed '/^$/d' || true)"
if [[ -n "$UNFMT" ]]; then
  echo "gofmt reported unformatted files:" >&2
  echo "$UNFMT" >&2
  exit 1
fi
echo "gofmt clean"

echo "== [2/8] go vet =="
go vet ./... 2>&1 | tee "$ART/vet.log"

echo "== [3/8] unit tests (count=1) =="
go test ./... -count=1 2>&1 | tee "$ART/unit.log"

echo "== [4/8] repeated tests (count=3) =="
go test ./... -count=3 2>&1 | tee "$ART/repeat-count3.log"

echo "== [5/8] race detector (count=1) =="
go test -race ./... -count=1 2>&1 | tee "$ART/race.log"

echo "== [6/8] repeated race on concurrency suites (count=3) =="
go test -race ./verify -run 'TestRaceScenarios|TestMixedConcurrentStress' -count=3 2>&1 | tee "$ART/race-repeat.log"

echo "== [7/8] build acceptance harness =="
go build -o /tmp/uid74410-acceptance ./verify

echo "== [8/8] dynamic acceptance (stories + face1 + 10000 samples + edges + races + 64-worker stress) =="
/tmp/uid74410-acceptance --mode=all --outdir="$ART" --seed=20261209 \
  --samples=10000 --workers=64 --requests=20000 \
  --cpuprofile="$ART/cpu.prof" --memprofile="$ART/mem.prof" \
  --mutexprofile="$ART/mutex.prof" --trace="$ART/trace.out" \
  2>&1 | tee "$ART/dynamic-acceptance.log"

go tool pprof -top -nodecount=20 "$ART/cpu.prof" > "$ART/cpu-top.txt" 2>&1 || true
go tool pprof -top "$ART/mutex.prof" > "$ART/mutex-top.txt" 2>&1 || true

echo "ACCEPTANCE PIPELINE OK"
