#!/usr/bin/env bash
# Mutation self-check: inject the four reported defect classes into disposable
# /tmp copies and verify the test + harness suites detect every mutant.
# A mutant that still passes means the verification has no teeth.
set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ART="$ROOT/artifacts/acceptance"
mkdir -p "$ART"
WORK="$(mktemp -d /tmp/uid74410-mut-XXXXXX)"

export GOCACHE="${GOCACHE:-/tmp/uid74410-gocache}"
export GOPATH="${GOPATH:-/tmp/uid74410-gopath}"
export GOTMPDIR="${GOTMPDIR:-/tmp}"
export GOFLAGS="-buildvcs=false"

SUMMARY="$ART/mutation-summary.log"
: > "$SUMMARY"
caught=0
total=0

for M in M1-readonly-allow M2-count-preinc M3-sticky-bypass M4-crossfs; do
  TAG="${M%%-*}"
  D="$WORK/$TAG"
  mkdir -p "$D"
  cp "$ROOT/go.mod" "$ROOT/protected_hardlink_gate.go" "$ROOT/hardlink_gate_spec_test.go" "$D/"
  cp -r "$ROOT/tests" "$ROOT/verify" "$D/"
  python3 - "$D/protected_hardlink_gate.go" "$TAG" <<'PY'
import sys
from pathlib import Path
p = Path(sys.argv[1]); tag = sys.argv[2]; s = p.read_text()
if tag == "M1":
    old = """\tif classHasReadWrite(snap.targetOwner, snap.targetMode, caller) {
\t\treturn 3, true
\t}
\treturn 3, false"""
    new = """\treturn 3, true // MUTATION: allow every non-owner"""
elif tag == "M2":
    old = """\tdirRec.entries[name] = target
\tdirRec.order = append(dirRec.order, name)
\tinodeRec.info.Links++
\tst.stats.Entries++"""
    new = """\tdirRec.entries[name] = target
\tdirRec.order = append(dirRec.order, name)
\t// MUTATION: link count increment removed
\tst.stats.Entries++"""
elif tag == "M3":
    old = """func stickyAllows(dir *dirRecord, target *inodeRecord, caller Credential) bool {
\tif privilegedCaller(caller) {
\t\treturn true
\t}"""
    new = """func stickyAllows(dir *dirRecord, target *inodeRecord, caller Credential) bool {
\treturn true // MUTATION: sticky bypass
\tif privilegedCaller(caller) {
\t\treturn true
\t}"""
elif tag == "M4":
    old = """\tif dirRec.fs != inodeRec.info.FS {
\t\treturn reject("cross_device", ErrCrossDevice, LinkTraceRecord{Name: name, Generation: generation})
\t}
"""
    new = ""
else:
    raise SystemExit("unknown mutation " + tag)
assert old in s, tag
p.write_text(s.replace(old, new))
PY

  (cd "$D" && go test ./... -count=1 > "$ART/mutation-$TAG.log" 2>&1)
  code=$?
  total=$((total + 1))
  if [[ $code -ne 0 ]]; then
    caught=$((caught + 1))
    echo "CAUGHT $M (go test exit=$code)" | tee -a "$SUMMARY"
  else
    echo "SURVIVED $M (mutant passed all tests!)" | tee -a "$SUMMARY"
  fi
done

echo "mutation score: $caught/$total mutants caught" | tee -a "$SUMMARY"
[[ $caught -eq $total ]]
