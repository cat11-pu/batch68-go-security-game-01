#!/usr/bin/env bash
# UID74377 acceptance runner for batch68-go-safety-auth-11
# (TLS ECH retry config gate: exact outer-name binding + 64-way rotation).
#
# Reproduces both acceptance surfaces with the real Go toolchain:
#   1. gofmt / go vet / full visible + added test suites (normal, -race, count)
#   2. standalone 64-worker rotate+sample harness with JSONL trace + JSON report
#   3. race-built harness repeated runs
#   4. Go execution trace and sync/sched profiles
#   5. mutated (buggy) variant proving the checks detect the headline defects
#
# Logs and reports land under artifacts/acceptance/runs/script-<timestamp>/.
set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 2

export GOCACHE="${GOCACHE:-/tmp/ech74377-gocache}"
export GOPATH="${GOPATH:-/tmp/ech74377-gopath}"
mkdir -p "$GOCACHE" "$GOPATH"

TS="$(date +%Y%m%d-%H%M%S)"
LOGDIR="artifacts/acceptance/runs/script-$TS"
mkdir -p "$LOGDIR"
LATEST="artifacts/acceptance/runs/latest"
ln -sfn "script-$TS" "$LATEST"

FAIL=0
step() {
  local name="$1"; shift
  echo "=== STEP $name: $* ==="
  "$@" >"$LOGDIR/$name.log" 2>&1
  local rc=$?
  echo "[$name] exit=$rc -> $LOGDIR/$name.log"
  if [ "$rc" -ne 0 ]; then
    FAIL=1
    echo "  LAST OUTPUT:"
    tail -25 "$LOGDIR/$name.log" | sed 's/^/    /'
  fi
  return 0
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing required command: $1" >&2; exit 2; }
}
require_cmd go
require_cmd jq
require_cmd rg

echo "ROOT=$ROOT"
echo "LOGDIR=$LOGDIR"
go version | tee "$LOGDIR/go-version.txt"

step 01-gofmt bash -c "test -z \"\$(gofmt -l . | grep -v '^artifacts/' || true)\""
step 02-vet go vet ./...
step 03-unit-count1 go test ./... -count=1
step 04-race-count1 go test -race ./... -count=1
step 05-unit-count20 go test ./... -count=20
step 06-race-shuffle go test -race ./... -count=3 -shuffle=74377
step 07-exec-trace go test -trace="$LOGDIR/go-execution-trace.out" \
  -run 'TestAcceptance64WayRotationSampling|TestConcurrentInstallAndSelectLinearize' -count=3 ./tests

if [ -f "$LOGDIR/go-execution-trace.out" ]; then
  go tool trace -pprof=sync "$LOGDIR/go-execution-trace.out" >"$LOGDIR/trace-sync.pprof" 2>"$LOGDIR/trace-sync.err" || true
  go tool trace -pprof=sched "$LOGDIR/go-execution-trace.out" >"$LOGDIR/trace-sched.pprof" 2>"$LOGDIR/trace-sched.err" || true
fi

step 08-build-harness go build -o "$LOGDIR/ech74377-stress" ./acceptance/stress
step 09-build-harness-race go build -race -o "$LOGDIR/ech74377-stress-race" ./acceptance/stress

run_harness() {
  local bin="$1" tag="$2" workers="$3" iters="$4" limiters="$5" attempts="$6"
  "$bin" --workers "$workers" --iterations "$iters" --limiters "$limiters" --limit-attempts "$attempts" \
    --trace "$LOGDIR/$tag-trace.jsonl" --report "$LOGDIR/$tag-report.json" \
    >"$LOGDIR/$tag.log" 2>&1
  local rc=$?
  local pass bv de lr
  pass="$(jq -r '.pass' "$LOGDIR/$tag-report.json" 2>/dev/null || echo false)"
  bv="$(jq -r '.binding_violations' "$LOGDIR/$tag-report.json" 2>/dev/null || echo MISSING)"
  de="$(jq -r '.decision_errors' "$LOGDIR/$tag-report.json" 2>/dev/null || echo MISSING)"
  lr="$(jq -r '"\(.limit_rejected)/\(.limit_attempts)"' "$LOGDIR/$tag-report.json" 2>/dev/null || echo MISSING)"
  echo "[harness $tag] exit=$rc pass=$pass binding_violations=$bv decision_errors=$de limit=$lr"
  if [ "$rc" -ne 0 ] || [ "$pass" != "true" ] || [ "$bv" != "0" ] || [ "$de" != "0" ]; then
    FAIL=1
    tail -30 "$LOGDIR/$tag.log" | sed 's/^/    /'
  fi
}

if [ -x "$LOGDIR/ech74377-stress" ]; then
  for i in 1 2 3 4 5; do
    run_harness "$LOGDIR/ech74377-stress" "harness-normal-$i" 64 200 16 40
  done
fi
if [ -x "$LOGDIR/ech74377-stress-race" ]; then
  for i in 1 2; do
    run_harness "$LOGDIR/ech74377-stress-race" "harness-race-$i" 64 150 12 30
  done
fi

step 10-buggy-repro bash "$ROOT/scripts/run_buggy_repro.sh" "$LOGDIR/buggy-repro"

{
  echo "acceptance_run_ts=$TS"
  echo "overall_fail=$FAIL"
  echo "canonical_tests=15 visible + 4 added test functions (6 boundary subtests)"
  echo "harness_normal_runs=5 (64 workers x 200 iterations each)"
  echo "harness_race_runs=2 (64 workers x 150 iterations)"
} > "$LOGDIR/summary.txt"

echo
echo "================ ACCEPTANCE RUN $TS ================"
cat "$LOGDIR/summary.txt"
if [ "$FAIL" -eq 0 ]; then
  echo "OVERALL: PASS — both acceptance surfaces verified repeatedly (logs: $LOGDIR)"
  exit 0
fi
echo "OVERALL: FAIL — inspect $LOGDIR"
exit 1
