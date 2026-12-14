#!/usr/bin/env bash
# Which rule of the table makes the Timeline count more paint records in a scroll (docs/ui-next/baseline/columns/AFTER.md, section 8): one native capture of the host after the column work for each
# stylesheet that `pods.wkperf.js` puts in the page once the columns are shown (`NTC.css`), and the paint records of each capture's vscroll window split by what they cost (phases.mjs: under 10 us, and the
# rest). The Timeline's export has no rect and no layer in a paint record, so the rules are taken out one at a time instead.
#
#   bench/table/native/paint.sh <tag-prefix> <name>=<css> [<name>=<css> ...]
#
#   bench/table/native/paint.sh nat-px handles='[data-ov-resize]{display:none}' zindex='[data-ov-resize]{z-index:auto}'
#
# Captures `<prefix>-<name>` of the host staged for the AFTER (NTC_STAGE, default /tmp/ntc), every column shown (`columns: all`), as `after.sh` takes its `after-all`. A name `none` takes no stylesheet.
# About 2 minutes a capture. Nothing else may run, and the Omniview window it opens must stay in front.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
NTC_STAGE=${NTC_STAGE:-/tmp/ntc}
prefix=${1:?usage: paint.sh <tag-prefix> <name>=<css> ...}
shift
unset ENGINES VIEWPORTS NEGATIVE_CONTROL REPORT DIST

for entry in "$@"; do
  name=${entry%%=*}
  css=${entry#*=}
  [ "$name" = "$entry" ] && css=''
  [ "$name" = none ] && css=''
  tag=$prefix-$name
  echo "=== $(date +%H:%M:%S) $tag | uptime: $(uptime)"
  config=$(jq -cn --arg css "$css" '{columns: "all"} + (if $css == "" then {} else {css: $css} end)')
  NTC_APP=$NTC_STAGE/app/Omniview.dev.app NTC_PROVENANCE=$NTC_STAGE/provenance.json NTC_CONFIG=$config "$here/run.sh" "$tag" --duration 60 || echo "FAILED $tag"
  node "$here/phases.mjs" "$here/../results/$tag" --metrics 2>/dev/null | awk -F'\t' '$1 == "phase" { for (i = 1; i <= NF; i++) if ($i == "layout.paint.count") c = i; else if ($i == "paint.records.tiny") t = i; else if ($i == "paint.records.rest") r = i } $1 == "vscroll" && c && t { print "    vscroll paint records " $c ": under 10 us " $t ", the rest " $r }'
done
echo "=== $(date +%H:%M:%S) DONE ALL | uptime: $(uptime)"
