#!/bin/sh
# The timing campaign of the column bench in one engine: the BEFORE (the built kit, `s`; the old table, `r`, for the resize it has) against the resize
# strategies. The resize workloads (cr0, cr1) run every config for ROUNDS rounds (default 10); visibility, order and horizontal scroll (cv, co, ch) run
# the built kit against P-B only, for ROUNDS_SMALL rounds (default 8), because the strategies differ only in what a drag does. Rounds rotate the order of the
# configs. The page is built once, here, and frozen:
# every run of the campaign loads the same files (their identity.json says what they were built from). `uptime` is written before each workload;
# each trial records the 1-minute load before and after itself (MAX_LOAD, default 30, is the load above which a trial waits and is repeated).
#   sh bench/table/columns-campaign.sh chromium cam1
#   sh bench/table/columns-campaign.sh webkit cam1
# Run it with nothing else timing on the machine. About 1 hour 10 minutes an engine. A workload that fails is logged and the next one runs.
# NO_BUILD=1 reuses the pages already in .dist-columns-normal and .dist-columns-profiling.
set -u
cd "$(dirname "$0")/../.."
engine="${1:?engine: chromium or webkit}"
prefix="${2:?tag prefix}"
rounds="${ROUNDS:-10}"
small="${ROUNDS_SMALL:-8}"
load="${MAX_LOAD:-30}"
normal=bench/table/.dist-columns-normal
profiling=bench/table/.dist-columns-profiling
# The kit is NOT rebuilt here: the BEFORE is the kit as it was built (packages/kit/dist; its hash is in every identity.json). Build it first if it is missing.
if [ -z "${NO_BUILD:-}" ]; then
  node --input-type=module -e "const { buildPage } = await import('./bench/table/lib.mjs'); buildPage({ react: 'normal', dist: '$normal' }); buildPage({ react: 'profiling', dist: '$profiling' });"
fi

run() {
  workload="$1"
  suffix="$2"
  dist="$3"
  shift 3
  printf '=== %s %s %s | uptime:%s\n' "$(date +%H:%M:%S)" "$engine" "$workload$suffix $*" "$(uptime)"
  node bench/table/columns.mjs --engine "$engine" --workload "$workload" --rounds "$rounds" --max-load "$load" --no-build --dist "$dist" --tag "$prefix-$engine-$workload$suffix" "$@" || printf 'FAILED %s\n' "$workload$suffix"
}

# Resize. The kit has no handle, so the old table (r) is the reference; pe is the naive caller (a new columns array every step); +cv is content-visibility on
# the rows (cr0 only).
run cr0 "" "$normal" --configs r,pa,pa+sync,pb,pb+cv,pc,pd,pe
run cr1 "" "$normal" --configs r,pa,pa+sync,pb,pc,pd,pe
run cr0 -identity "$normal" --column identity --configs r,pa,pb,pc,pd
# Visibility, order and horizontal scroll: the built kit (s) against P-B's table (the strategies share every line these workloads run).
rounds="$small"
run cv "" "$normal" --configs s,pb
run co "" "$normal" --configs s,pb
run ch "" "$normal" --configs s,pb
# The same drag ending 150 px wider than it began: the one commit of pb, pc and pd then has a width to lay out.
rounds="${ROUNDS:-10}"
run cr0 -net150 "$normal" --net-px 150 --configs pa,pb,pc,pd
# The counts: React commits and renders (the profiling build; it costs time, so it never gives a frame time). Deterministic: three rounds.
rounds="${ROUNDS_COUNT:-3}"
run cr0 -count "$profiling" --count --configs r,pa,pb,pc,pd,pe
run cr0 -identity-count "$profiling" --count --column identity --configs r,pa,pb,pc,pd
run cv -count "$profiling" --count --configs s,pb
run co -count "$profiling" --count --configs s,pb
