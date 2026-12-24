#!/bin/sh
# The control for what `columns-after2.sh` and `columns-bisect.sh` could not settle (docs/ui-next/baseline/columns/AFTER.md, section 7): the column toggle and move cost more layout and style on the kit after the
# column work than on the kit before it, in runs of two configs (campaign 1 before, `after1-*` after), and the same page costs less in a run of four. The kit before the work and the kit after it are
# measured in the SAME run, the same rounds, the same browser: whatever a run does to a page, it does to both.
#
# `before` is the page of campaign 1 rebuilt (the commit's page tree, the kit at 9b0c1155b: the kit directory is a copy of a `packages/kit/dist` of that kit, sha-256 133bda8f..., and the `kc` of that
# campaign: the table given the caller's `columns` array); `s` and `sn` are the pages of the present kit: layout and handles, no layout:
#
#   mkdir -p bench/table/.cache/kit-before && cp -R <a built kit dist with sha-256 133bda8f...>/. bench/table/.cache/kit-before/
#   node --input-type=module -e "const { buildPage } = await import('./bench/table/lib.mjs'); buildPage({ react: 'normal', dist: 'bench/table/.cache/dist-ctl-after-normal' }); buildPage({ react: 'normal', dist: 'bench/table/.cache/dist-ctl-before-normal', kit: 'bench/table/.cache/kit-before' });"
#   sh bench/table/columns-control.sh [all|kits|harness] > bench/table/results/control-campaign.log     # kits: 25 minutes; harness: 12 (needs `dist-after2-normal`, see columns-after2.sh)
#
# Tags `ctl-<engine>-<workload>[-<configs>]`. Chromium reports layout and style (CDP); WebKit has none, so its figures are the frames and the time from a press to the frame.
set -u
cd "$(dirname "$0")/../.."
A=bench/table/.cache/dist-ctl-after-normal
B=bench/table/.cache/dist-ctl-before-normal
load="${MAX_LOAD:-30}"
unset ENGINES VIEWPORTS NEGATIVE_CONTROL REPORT DIST

log() {
  printf '=== %s %s | uptime:%s\n' "$(date +%H:%M:%S)" "$1" "$(uptime)"
}

# `pages` names the pages besides the main one (`name=dist,...`); `before` is always there.
cols() {
  engine=$1
  workload=$2
  tag=$3
  shift 3
  extra=''
  if [ "${1:-}" = --pages ]; then
    extra=",$2"
    shift 2
  fi
  log "$tag columns.mjs --engine $engine --workload $workload $*"
  node bench/table/columns.mjs --engine "$engine" --workload "$workload" --max-load "$load" --no-build --dist "$A" --pages "before=$B$extra" --tag "$tag" "$@" || echo "FAILED $tag"
}

part=${1:-all}

if [ "$part" = all ] || [ "$part" = kits ]; then
  # Two configs: the structure that showed it.
  cols chromium cv ctl-chromium-cv --rounds 8 --configs s@before,s
  cols chromium co ctl-chromium-co --rounds 8 --configs s@before,s
  cols webkit cv ctl-webkit-cv --rounds 8 --configs s@before,s
  cols webkit co ctl-webkit-co --rounds 8 --configs s@before,s
  # Three: the same kit without a layout, beside both.
  cols chromium cv ctl-chromium-cv-3cfg --rounds 8 --configs s@before,s,sn
  cols chromium co ctl-chromium-co-3cfg --rounds 8 --configs s@before,s,sn
fi

if [ "$part" = all ] || [ "$part" = harness ]; then
  # The harness of these pages drains what a reset leaves in the owner's queues (page/harness.ts, resetColumns); the frozen page of `columns-after2.sh` (`after2`) does not. The same kit on both, beside the
  # kit before: is the cost of a press the page's or the kit's?
  cols chromium cv ctl-chromium-cv-harness --pages after2=bench/table/.cache/dist-after2-normal --rounds 8 --configs s@before,s@after2,s
  cols chromium co ctl-chromium-co-harness --pages after2=bench/table/.cache/dist-after2-normal --rounds 8 --configs s@before,s@after2,s
fi

log "DONE ALL"
