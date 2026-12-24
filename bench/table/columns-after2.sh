#!/bin/sh
# The runs that explain what `columns-after.sh` found: the shipped kit's column toggle and move cost a little more layout and style than the kit before the column work (+0.2 to +0.5 ms a press), and
# one drag in two at 4x CPU has a frame over 20 ms that the resize prototype does not. The kit gets the same table three ways beside the prototype (`pb`), in the same rounds so that the load of the machine is
# shared: `sn` no layout and no `onLayoutChange` (no handle, no draggable header: what a caller that uses none of the column features gives the table), `s` the widths and `onLayoutChange` in a layout (handles,
# draggable headers), `sl` visibility and order kept in that layout too (the path of the Columns chooser). The page is the one of `columns-after.sh` plus those two configs, built once from the commit that added them:
#
#   node --input-type=module -e "const { buildPage } = await import('./bench/table/lib.mjs'); buildPage({ react: 'normal', dist: 'bench/table/.cache/dist-after2-normal' }); buildPage({ react: 'profiling', dist: 'bench/table/.cache/dist-after2-profiling' });"
#   sh bench/table/columns-after2.sh > bench/table/results/after2-campaign.log
#
# About 55 minutes. Tags `after2-<engine>-<workload>`.
set -u
cd "$(dirname "$0")/../.."
N=bench/table/.cache/dist-after2-normal
P=bench/table/.cache/dist-after2-profiling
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

cols chromium cv after2-chromium-cv --rounds 12 --dist "$N" --configs sn,s,sl,pb
cols chromium co after2-chromium-co --rounds 12 --dist "$N" --configs sn,s,sl,pb
cols chromium ch after2-chromium-ch --rounds 10 --dist "$N" --configs sn,s
cols chromium cv after2-chromium-cv-count --count --rounds 3 --dist "$P" --configs sn,s,sl
cols chromium co after2-chromium-co-count --count --rounds 3 --dist "$P" --configs sn,s,sl
cols chromium cr0 after2-chromium-cr0-4x --cpu 4 --rounds 15 --dist "$N" --configs s,pb
cols webkit cv after2-webkit-cv --rounds 8 --dist "$N" --configs sn,s,sl
cols webkit co after2-webkit-co --rounds 8 --dist "$N" --configs sn,s,sl
cols webkit cr0 after2-webkit-cr0 --rounds 20 --dist "$N" --configs s,pb

log "DONE ALL"
