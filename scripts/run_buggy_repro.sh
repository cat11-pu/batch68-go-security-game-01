#!/usr/bin/env bash
# Reproduce the headline failure classes against a deliberately mutated copy of
# the gate. The mutated harness/tests are EXPECTED to fail; this script exits 0
# only when the acceptance harness detects the injected defects.
set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
OUT_DIR="${1:-$ROOT/artifacts/acceptance/buggy-repro/script-$(date +%Y%m%d-%H%M%S)}"
case "$OUT_DIR" in
  /*) ;;
  *) OUT_DIR="$ROOT/$OUT_DIR" ;;
esac
mkdir -p "$OUT_DIR"

export GOCACHE="${GOCACHE:-/tmp/ech74377-gocache}"
export GOPATH="${GOPATH:-/tmp/ech74377-gopath}"

BUG_DIR="$(mktemp -d /tmp/ech74377-buggy-XXXXXX)"
echo "buggy copy: $BUG_DIR"
cp "$ROOT/go.mod" "$ROOT/tls_ech_retry_config_gate.go" "$ROOT/tls_ech_retry_config_gate_cache_test.go" "$BUG_DIR/"
cp -r "$ROOT/tests" "$ROOT/acceptance" "$BUG_DIR/"

if ! command -v apply_patch >/dev/null 2>&1; then
  echo "apply_patch not found on PATH" >&2
  exit 2
fi
(
  cd "$BUG_DIR" || exit 2
  for patch in "$ROOT"/scripts/bugpatches/p*.patch; do
    echo "applying $(basename "$patch")"
    apply_patch < "$patch" || { echo "failed to apply $patch" >&2; exit 2; }
  done
)

( cd "$BUG_DIR" && GOCACHE="$GOCACHE" GOPATH="$GOPATH" go build -buildvcs=false -o "$OUT_DIR/ech74377-stress-buggy" ./acceptance/stress ) \
  >"$OUT_DIR/build-harness.log" 2>&1 || { echo "buggy harness build failed"; tail -20 "$OUT_DIR/build-harness.log"; exit 2; }

"$OUT_DIR/ech74377-stress-buggy" \
  --workers 64 --iterations 120 --limiters 12 --limit-attempts 25 \
  --trace "$OUT_DIR/buggy-trace.jsonl" --report "$OUT_DIR/buggy-report.json" \
  >"$OUT_DIR/buggy-harness.log" 2>&1
BUGGY_RC=$?
echo "buggy harness exit=$BUGGY_RC (expected non-zero)"

( cd "$BUG_DIR" && GOCACHE="$GOCACHE" GOPATH="$GOPATH" go test -buildvcs=false ./... -count=1 ) \
  >"$OUT_DIR/buggy-go-test.log" 2>&1
BUGGY_TEST_RC=$?
echo "buggy go test exit=$BUGGY_TEST_RC (expected non-zero)"

PASS_FLAG="$(jq -r '.pass' "$OUT_DIR/buggy-report.json" 2>/dev/null || echo missing)"
SUFFIX_BAD="$(jq -r '.suffix_unexpected' "$OUT_DIR/buggy-report.json" 2>/dev/null || echo 0)"
LIMIT_BAD="$(jq -r '.limit_bad' "$OUT_DIR/buggy-report.json" 2>/dev/null || echo 0)"
TRACE_VIOLATIONS="$(rg -c '"violation":1' "$OUT_DIR/buggy-trace.jsonl" 2>/dev/null || true)"
echo "buggy report pass=$PASS_FLAG suffix_unexpected=$SUFFIX_BAD limit_bad=$LIMIT_BAD trace_violations=${TRACE_VIOLATIONS:-0}"

DETECTED=0
if [ "$BUGGY_RC" -ne 0 ] && [ "$PASS_FLAG" = "false" ] && [ "$SUFFIX_BAD" -gt 0 ] && [ "$LIMIT_BAD" -gt 0 ]; then
  DETECTED=1
fi
if [ "$BUGGY_TEST_RC" -ne 0 ] && rg -q "suffix-only name error|generation rollback error|expired retry use error|generation after failed restore|entry bound error" "$OUT_DIR/buggy-go-test.log"; then
  DETECTED=1
fi

{
  echo "buggy_dir=$BUG_DIR"
  echo "buggy_harness_rc=$BUGGY_RC"
  echo "buggy_go_test_rc=$BUGGY_TEST_RC"
  echo "harness_pass_flag=$PASS_FLAG"
  echo "suffix_unexpected=$SUFFIX_BAD"
  echo "limit_bad=$LIMIT_BAD"
  echo "trace_violations=${TRACE_VIOLATIONS:-0}"
  echo "defects_detected=$DETECTED"
} > "$OUT_DIR/detection-summary.txt"

if [ "$DETECTED" -eq 1 ]; then
  echo "BUGGY REPRO OK: acceptance tooling detects the injected defects (evidence in $OUT_DIR)"
  exit 0
fi
echo "BUGGY REPRO FAILED: tooling did not detect injected defects" >&2
exit 1
