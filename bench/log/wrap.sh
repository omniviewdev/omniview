#!/bin/sh
# The wrap cells of the log bench (LOGS-MS S8; bench/log/README.md, "The wrap cells"): follow at 10,000 lines a second with lines of 80 to 2,000 characters, wrap on (1 and 20 sources) and its control (wrap off, the same page),
# the width-change sweep, the line of a mebibyte, search with wrap on and, in Chromium, memory with wrap on. 10 rounds each. The page is built by each command (the tap build the cells read the layout from, and the plain one).
#   sh bench/log/wrap.sh [results-prefix]
set -eu
cd "$(dirname "$0")/../.."
prefix="${1:-s8}"
pnpm --filter @omniviewdev/kit run build
for engine in chromium webkit; do
  run() { node bench/log/run.mjs --engine "$engine" --rounds 10 "$@"; }
  run --workload follow --configs kit:10000 --wrap --text mixed --tag "$prefix-$engine-follow-wrap-1"
  run --workload follow --configs kit:10000 --wrap --text mixed --sources 20 --tag "$prefix-$engine-follow-wrap-20"
  run --workload follow --configs kit:10000 --tap-build --text mixed --tag "$prefix-$engine-follow-control-1"
  run --workload follow --configs kit:10000 --tap-build --text mixed --sources 20 --tag "$prefix-$engine-follow-control-20"
  run --workload sweep --configs kit --wrap --text mixed --tag "$prefix-$engine-sweep"
  run --workload giant --configs kit --wrap --tag "$prefix-$engine-giant"
  node bench/log/search.mjs --engine "$engine" --rounds 10 --wrap --tag "$prefix-$engine-search-wrap"
  node bench/log/search.mjs --engine "$engine" --rounds 10 --wrap --text mixed --tag "$prefix-$engine-search-wrap-mixed"
done
node bench/log/memory.mjs --rounds 10 --wrap --tag "$prefix-chromium-memory-wrap"
echo "$prefix: done"
