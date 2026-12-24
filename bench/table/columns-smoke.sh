#!/bin/sh
# Smoke of the column harness: every workload against every config it applies to, one round, short, no warm-up, in one engine. It proves that each
# workload x config runs and that the page does what the runner says (the columns change, the dragged width follows the pointer); the numbers it
# prints are those of one cold trial and are not measurements. About 4 minutes an engine.
#   sh bench/table/columns-smoke.sh chromium [tag-prefix]
# `uptime` is recorded before each workload; MAX_LOAD (default 30) is the load above which a trial waits.
set -eu
cd "$(dirname "$0")/../.."
engine="${1:?engine: chromium or webkit}"
prefix="${2:-smoke}"
load="${MAX_LOAD:-30}"
node --input-type=module -e "const { buildPage } = await import('./bench/table/lib.mjs'); buildPage({ react: 'normal', dist: 'bench/table/.dist-columns-normal' }); buildPage({ react: 'profiling', dist: 'bench/table/.dist-columns-profiling' });"
run() {
  workload="$1"
  suffix="$2"
  shift 2
  printf '=== %s %s | load %s\n' "$(date +%H:%M:%S)" "$engine $workload $*" "$(uptime | sed 's/.*load averages*: //')"
  node bench/table/columns.mjs --engine "$engine" --workload "$workload" --smoke --max-load "$load" --tag "$prefix-$engine-$workload$suffix" "$@"
}
all="s,r,p0,pa,pb,pc,pd,pe"
drags="r,pa,pa+sync,pb,pb+cv,pb+cvc,pc,pd,pe"
run cr0 "" --no-build --configs "s,p0,$drags"
run cr0 -identity --no-build --column identity --net-px 100 --configs "r,pa,pb,pc,pd"
run cr1 "" --no-build --configs "$drags"
run cv "" --no-build --configs "$all"
run co "" --no-build --configs "$all"
run ch "" --no-build --configs "$all"
run cv -narrow --no-build --cols narrow --configs "s,r,p0,pb"
# The counts: React commits and renders in the profiling build.
run cr0 -count --count --no-build --dist bench/table/.dist-columns-profiling --configs "r,pa,pb,pc,pd,pe"
run cv -count --count --no-build --dist bench/table/.dist-columns-profiling --configs "s,r,p0,pb"
run co -count --count --no-build --dist bench/table/.dist-columns-profiling --configs "s,r,p0,pb"
