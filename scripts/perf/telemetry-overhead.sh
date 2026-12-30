#!/usr/bin/env bash
# Measure the telemetry hub's CPU and RSS cost at each consent level (plan 02 §2.8, E10).
#
# Builds cmd/telemetry-overhead and runs its sweep with GOMAXPROCS=2 on two CPUs (taskset on
# Linux). Upload goes to a local HTTP server; nothing leaves the machine. Prints a Markdown
# table of paired deltas against `off`; raw JSON lines go to $OUT.
#
#   scripts/perf/telemetry-overhead.sh [sweep flags]
#   REPS=5 DUR=65s WARM=5s RATES=50,200 LEVELS=off,local,error,all CPUS=0,1 OUT=file.jsonl
#   BIN=path   use a prebuilt telemetry-overhead binary instead of building one
#
# One full default run takes about 50 minutes (4 levels x 2 rates x 5 repetitions x 70 s).
# Quick check: REPS=1 DUR=10s scripts/perf/telemetry-overhead.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CPUS="${CPUS:-0,1}"
OUT="${OUT:-${TMPDIR:-/tmp}/telemetry-overhead.jsonl}"

cd "$ROOT"
if [[ -z "${BIN:-}" ]]; then
  BIN="$(mktemp -d)/telemetry-overhead"
  trap 'rm -rf "$(dirname "$BIN")"' EXIT
  GOWORK=off GOFLAGS= go build -o "$BIN" ./cmd/telemetry-overhead
fi

pin=()
if command -v taskset >/dev/null 2>&1; then
  pin=(taskset -c "$CPUS")
else
  echo "warning: taskset not found; CPUs are not pinned" >&2
fi

GOMAXPROCS=2 "${pin[@]}" "$BIN" sweep \
  -reps "${REPS:-5}" -duration "${DUR:-65s}" -warmup "${WARM:-5s}" \
  -rates "${RATES:-50,200}" -levels "${LEVELS:-off,local,error,all}" \
  -raw "$OUT" "$@"
echo "raw results: $OUT" >&2
