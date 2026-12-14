#!/bin/sh
# What `columns-after.sh` and `columns-after2.sh` left to settle.
#
# 1. The first campaign measured the shipped kit's column toggle and move (`s`) a little dearer in layout and style than the kit before the work, and the second campaign, with the kit in three
#    configs and the prototype in the same rounds, did not. The two ran on two builds of the bench page (`dist-after-*`, and `dist-after2-*` which adds the configs `sn` and `sl`) from the one kit, so the
#    same two configs, `s` and `pb`, run alternately on one page and the other, twice, to see whether it is the page or the time of day: `ab-p1-*` (the first page), `ab-p2-*` (the second).
# 2. The release of a drag that ends 150 px wider commits once and renders no row (T-30): counted in both engines, for the kit and the prototype.
# 3. The counts of the table with the column features on (the wide set, handles, draggable headers: config `kc`): listeners equal at 1,025 and 5,025 rows, nothing written to the page.
#
#   sh bench/table/columns-after3.sh > bench/table/results/after3-campaign.log        # about 30 minutes
set -u
cd "$(dirname "$0")/../.."
N1=bench/table/.cache/dist-after-normal
N2=bench/table/.cache/dist-after2-normal
P1=bench/table/.cache/dist-after-profiling
load="${MAX_LOAD:-30}"
unset ENGINES VIEWPORTS NEGATIVE_CONTROL REPORT DIST

log() {
  printf '=== %s %s | uptime:%s\n' "$(date +%H:%M:%S)" "$1" "$(uptime)"
}

cols() {
  engine=$1
  workload=$2
  tag=$3
  shift 3
  log "$tag columns.mjs --engine $engine --workload $workload $*"
  node bench/table/columns.mjs --engine "$engine" --workload "$workload" --max-load "$load" --no-build --tag "$tag" "$@" || echo "FAILED $tag"
}

for workload in cv co; do
  cols chromium "$workload" "ab-p1-$workload-a" --rounds 5 --dist "$N1" --configs s,pb
  cols chromium "$workload" "ab-p2-$workload-a" --rounds 5 --dist "$N2" --configs s,pb
  cols chromium "$workload" "ab-p2-$workload-b" --rounds 5 --dist "$N2" --configs s,pb
  cols chromium "$workload" "ab-p1-$workload-b" --rounds 5 --dist "$N1" --configs s,pb
done

for engine in chromium webkit; do
  cols "$engine" cr0 "after3-$engine-cr0-count-net150" --count --net-px 150 --rounds 3 --dist "$P1" --configs s,pb
  log "after3-counts-kc-$engine counts.mjs --engine $engine --layouts kc"
  node bench/table/counts.mjs --engine "$engine" --layouts kc --dist "$P1" --no-build --tag "after3-counts-kc-$engine" || echo "FAILED after3-counts-kc-$engine"
done

log "DONE ALL"
