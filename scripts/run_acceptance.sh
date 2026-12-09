#!/usr/bin/env bash
# batch68-go-safety-auth-08 — acceptance pipeline for the WebAuthn backup
# eligibility ledger. Both acceptance faces are exercised in ONE campaign run
# against a single ledger; the pipeline rebuilds, tests, race-checks and
# samples the real concurrency and leaves reproducible evidence under
# artifacts/ledger-acceptance.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

export GOCACHE="${GOCACHE:-/tmp/uid74374-gocache}"
export GOPATH="${GOPATH:-/tmp/uid74374-gopath}"
export GOTMPDIR="${GOTMPDIR:-/tmp}"
mkdir -p "$GOCACHE" "$GOPATH" "$GOTMPDIR"

ART="artifacts/ledger-acceptance"
mkdir -p "$ART/soak-race"

{
  echo "timestamp=$(date -Is)"
  go version
  echo "GOOS=$(go env GOOS) GOARCH=$(go env GOARCH)"
  echo "cpus=$(nproc)"
  echo "GOCACHE=$GOCACHE GOPATH=$GOPATH"
  uname -a
  gcc --version 2>/dev/null | head -1 || true
} > "$ART/environment.txt"
cat "$ART/environment.txt"

echo "== [1/9] gofmt =="
find . -name '*.go' -not -path './.git/*' -not -path './artifacts/*' -print0 | xargs -0 gofmt -l > "$ART/gofmt.txt"
if [[ -s "$ART/gofmt.txt" ]]; then
  echo "gofmt reported unformatted files:" >&2
  cat "$ART/gofmt.txt" >&2
  exit 1
fi
echo "gofmt clean"

echo "== [2/9] go vet =="
go vet ./... 2>&1 | tee "$ART/vet.log"

echo "== [3/9] public contract + harness tests (count=1) =="
go test ./... -count=1 2>&1 | tee "$ART/unit.log"

echo "== [4/9] public suite repeated and shuffled =="
go test ./tests/ -count=20 2>&1 | tee "$ART/repeat-count20.log"
go test ./tests/ -shuffle=on -count=5 2>&1 | tee "$ART/shuffle-count5.log"

echo "== [5/9] race detector across the whole module =="
go test -race ./... -count=1 2>&1 | tee "$ART/race-all.log"

echo "== [6/9] focused concurrency repetition under race and GOMAXPROCS=1 =="
GOMAXPROCS=1 go test -race ./tests/ -run 'TestConcurrentAssertionsLinearize|TestSyncGenerationConflictAndLimit' -count=50 2>&1 | tee "$ART/race-concurrent-count50.log"
go test -race ./verify/ -run 'TestAcceptance' -count=1 -v 2>&1 | tee "$ART/verify-race.log"

echo "== [7/9] build acceptance CLI =="
go build -o /tmp/uid74374-ledger-verify ./verify

echo "== [8/9] combined two-face campaign (15k calls; exact 5000 attack matrix) =="
/tmp/uid74374-ledger-verify --mode=campaign --outdir="$ART" --seed=20261209 --workers=32 --iterations=400 --matrix=5000 2>&1 | tee "$ART/campaign-run.log"

echo "== [9/9] heavy soak, race soak, file reconciliation, execution trace =="
/tmp/uid74374-ledger-verify --mode=soak --outdir="$ART" --seed=20261209 --soak-workers=64 --soak-iterations=2000 2>&1 | tee "$ART/soak-run.log"
go run -race ./verify --mode=soak --outdir="$ART/soak-race" --seed=20261210 --soak-workers=32 --soak-iterations=1000 2>&1 | tee "$ART/race-soak.log"
/tmp/uid74374-ledger-verify --mode=reconcile --trace="$ART/mixed-trace.jsonl" --report="$ART/campaign-report.json" --outdir="$ART" 2>&1 | tee "$ART/reconcile.log"
go test ./verify/ -run 'TestAcceptanceCampaignTwoFaces' -count=1 -trace="$ART/concurrent.trace" 2>&1 | tee "$ART/trace-gen.log"

echo "ALL ACCEPTANCE PIPELINE STAGES PASSED"
