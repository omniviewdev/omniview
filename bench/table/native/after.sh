#!/usr/bin/env bash
# The native captures of the AFTER (docs/ui-next/baseline/columns/AFTER.md): the same plugin build under two hosts, three captures each, alternating so that the machine's drift is shared, and three of the
# new host as a person first sees the table (the default columns). Prepare the stage first (stage.sh: NATIVE-WKPERF.md, section 8):
#
#   $NTC_STAGE/app-before.app            the host of the BEFORE: origin/main 9b0c1155b with the Inspector patch (the .app of the first stage.sh build, kept: `ditto`)
#   $NTC_STAGE/provenance-before.json    what it is (the copy of provenance.json taken then, its `plugin` entry the plugin both hosts run)
#   $NTC_STAGE/app/Omniview.dev.app      the host of the AFTER (stage.sh build, bundle), $NTC_STAGE/provenance.json
#
#   bench/table/native/after.sh [tag-prefix]        about 12 minutes; nothing else may run, and the Omniview window it opens must stay in front
#
# Captures: <prefix>-before-N and <prefix>-after-all-N (`NTC_CONFIG='{"columns":"all"}'`: every column the table can show is shown before the phases, as the BEFORE draws them), then <prefix>-after-default-N
# (the columns as the host draws them by default: no sideways scroll at 1,100 px, so no hscroll phase). Compare them with `node bench/table/native/compare.mjs before=<dirs> after-all=<dirs> ...`.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
NTC_STAGE=${NTC_STAGE:-/tmp/ntc}
prefix=${1:-nat}
unset ENGINES VIEWPORTS NEGATIVE_CONTROL REPORT DIST

capture() {
  local tag=$1 app=$2 provenance=$3 config=$4
  echo "=== $(date +%H:%M:%S) $tag | uptime: $(uptime)"
  NTC_APP=$app NTC_PROVENANCE=$provenance NTC_CONFIG=$config "$here/run.sh" "$tag" --duration 60 || echo "FAILED $tag"
}

for i in 1 2 3; do
  capture "$prefix-before-$i" "$NTC_STAGE/app-before.app" "$NTC_STAGE/provenance-before.json" '{"columns":"all"}'
  capture "$prefix-after-all-$i" "$NTC_STAGE/app/Omniview.dev.app" "$NTC_STAGE/provenance.json" '{"columns":"all"}'
done
for i in 1 2 3; do
  capture "$prefix-after-default-$i" "$NTC_STAGE/app/Omniview.dev.app" "$NTC_STAGE/provenance.json" '{"requireOverflow":false}'
done
echo "=== $(date +%H:%M:%S) DONE ALL | uptime: $(uptime)"
