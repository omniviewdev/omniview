#!/bin/sh
# The bisect of the run structure behind the column toggle's layout and style cost (docs/ui-next/baseline/columns/AFTER.md, section 7): the same workload (CV, 6 rounds) on the page of `columns-after2.sh`,
# with different sets of configs in the run, to see which of them changes what a page costs. About 40 minutes. Tags `bis-cv-*`.
set -u
cd "$(dirname "$0")/../.."
N2=bench/table/.cache/dist-after2-normal
run() {
  tag=$1
  shift
  printf '=== %s %s | uptime:%s\n' "$(date +%H:%M:%S)" "$tag" "$(uptime)"
  node bench/table/columns.mjs --engine chromium --workload cv --max-load 30 --no-build --dist "$N2" --rounds 6 --tag "$tag" "$@" || echo "FAILED $tag"
}
run bis-cv-4cfg --configs sn,s,sl,pb
run bis-cv-2cfg --configs s,pb
run bis-cv-1cfg --configs s
run bis-cv-sn-s-pb --configs sn,s,pb
run bis-cv-s-sl-pb --configs s,sl,pb
run bis-cv-4cfg-b --configs sn,s,sl,pb
run bis-cv-sn-pb --configs sn,pb
run bis-cv-sl-pb --configs sl,pb
run bis-cv-s-sn --configs s,sn
run bis-cv-2cfg-b --configs s,pb
