#!/bin/sh
# The AFTER campaign of the column work: the table bench's own timing set (BASELINE-columns.md, "set 2") and the column workloads of campaign 1 (COLUMNS-CAMPAIGN.md) run against the page
# frozen after the work, so that every number of docs/ui-next/baseline/columns/AFTER.md has a before. The page is built once, before this script, from a clean tree, and every run loads
# the same files:
#
#   pnpm --filter @omniviewdev/kit run build
#   node --input-type=module -e "const { buildPage } = await import('./bench/table/lib.mjs'); buildPage({ react: 'normal', dist: 'bench/table/.cache/dist-after-normal' }); buildPage({ react: 'profiling', dist: 'bench/table/.cache/dist-after-profiling' });"
#   sh bench/table/columns-after.sh > bench/table/results/after-campaign.log
#
# Tags: `after-*` / `after2-*` / `after3-*` (counts, B5, B1: the baseline's `base-*` and `base2-*`), `after15-*` (the baseline's `base15-*`: 15 rounds of S and C, real cells), `after1-*` (campaign 1's `cam1-*`:
# 10 rounds of the shipped kit `s` against the old table `r` and the resize prototype `pb`, the controls that did not change since campaign 1). Nothing else of yours may time while it runs (about 2 hours 30 minutes);
# `uptime` is written before each run and every trial records the load before and after itself. A run that fails is logged and the next one runs.
set -u
cd "$(dirname "$0")/../.."
N=bench/table/.cache/dist-after-normal
P=bench/table/.cache/dist-after-profiling
load="${MAX_LOAD:-30}"
# Everything the runners read from the environment starts clean (AGENTS rule 35).
unset ENGINES VIEWPORTS NEGATIVE_CONTROL REPORT DIST

log() {
  printf '=== %s %s | uptime:%s\n' "$(date +%H:%M:%S)" "$1" "$(uptime)"
}

# run.mjs: the timing matrix of the table bench (S and C, real cells): engine, workload, tag, then the options of the run.
timing() {
  engine=$1
  workload=$2
  tag=$3
  shift 3
  log "$tag run.mjs --engine $engine --workload $workload $*"
  node bench/table/run.mjs --engine "$engine" --workload "$workload" --configs s,c --rounds 15 --cells real --max-load "$load" --dist "$N" --no-build --tag "$tag" "$@" || echo "FAILED $tag"
}

# counts.mjs, fit.mjs, w3.mjs --only b1: engine and tag.
counts() {
  log "$2 counts.mjs --engine $1"
  node bench/table/counts.mjs --engine "$1" --layouts s --dist "$P" --no-build --tag "$2" || echo "FAILED $2"
}
fit() {
  log "$2 fit.mjs --engine $1"
  node bench/table/fit.mjs --engine "$1" --layouts s --dist "$N" --no-build --tag "$2" || echo "FAILED $2"
}
b1() {
  log "$2 w3.mjs --engine $1 --only b1"
  node bench/table/w3.mjs --engine "$1" --only b1 --pages 5 --configs s --dist "$N" --no-build --tag "$2" || echo "FAILED $2"
}

# columns.mjs: the column workloads: engine, workload, tag, then the options of the run.
cols() {
  engine=$1
  workload=$2
  tag=$3
  shift 3
  log "$tag columns.mjs --engine $engine --workload $workload $*"
  node bench/table/columns.mjs --engine "$engine" --workload "$workload" --max-load "$load" --no-build --tag "$tag" "$@" || echo "FAILED $tag"
}

# 1. The slot of the baseline's first counts, B5 and B1 (before the timing runs).
for engine in webkit chromium; do
  counts "$engine" "after-counts-$engine"
  fit "$engine" "after-fit-$engine"
  b1 "$engine" "after-w3-$engine"
done

# 2. The timing matrix of set 2: 15 rounds of S and C, in the baseline's order.
timing chromium w1 after15-chromium-w1
timing webkit w1 after15-webkit-w1
timing chromium w0 after15-chromium-w0
timing webkit w0 after15-webkit-w0
timing chromium w1 after15-chromium-w1-4x --cpu 4

# 3. Counts, B5 and B1 again (the baseline's `base2-*`), and a third counts run: the counts are not strictly deterministic under load.
for engine in webkit chromium; do
  counts "$engine" "after2-counts-$engine"
  fit "$engine" "after2-fit-$engine"
  b1 "$engine" "after2-w3-$engine"
  counts "$engine" "after3-counts-$engine"
done

# 4. The column workloads of campaign 1, with the shipped kit (s) and the controls (r, the old table; pb, the resize prototype: both unchanged since campaign 1).
for engine in chromium webkit; do
  cols "$engine" cr0 "after1-$engine-cr0" --rounds 10 --dist "$N" --configs s,r,pb
  cols "$engine" cr1 "after1-$engine-cr1" --rounds 10 --dist "$N" --configs s,r,pb
  cols "$engine" cr0 "after1-$engine-cr0-identity" --rounds 10 --dist "$N" --column identity --configs s,r,pb
  cols "$engine" cr0 "after1-$engine-cr0-net150" --rounds 10 --dist "$N" --net-px 150 --configs s,pb
  cols "$engine" cv "after1-$engine-cv" --rounds 10 --dist "$N" --configs s,pb
  cols "$engine" co "after1-$engine-co" --rounds 10 --dist "$N" --configs s,pb
  cols "$engine" ch "after1-$engine-ch" --rounds 10 --dist "$N" --configs s,pb
  cols "$engine" co-drag "after1-$engine-co-drag" --rounds 10 --dist "$N" --configs s
  cols "$engine" co-drag "after1-$engine-co-drag-drop" --rounds 10 --dist "$N" --drop --configs s
  # The counts: React commits and renders (the profiling build). Deterministic: three rounds.
  cols "$engine" cr0 "after1-$engine-cr0-count" --count --rounds 3 --dist "$P" --configs s,r,pb
  cols "$engine" cr0 "after1-$engine-cr0-identity-count" --count --rounds 3 --dist "$P" --column identity --configs s,r,pb
  cols "$engine" cv "after1-$engine-cv-count" --count --rounds 3 --dist "$P" --configs s,pb
  cols "$engine" co "after1-$engine-co-count" --count --rounds 3 --dist "$P" --configs s,pb
  cols "$engine" co-drag "after1-$engine-co-drag-count" --count --rounds 3 --dist "$P" --configs s
  cols "$engine" co-drag "after1-$engine-co-drag-count-drop" --count --rounds 3 --dist "$P" --drop --configs s
done
# At 4x CPU throttle (Chromium only).
cols chromium cr0 after1-chromium-cr0-4x --cpu 4 --rounds 10 --dist "$N" --configs s,r,pb

log "DONE ALL"
