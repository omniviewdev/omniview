#!/usr/bin/env bash
# Hand-run rows of the signals comparison suite (docs/signals/budgets.md). CI does not run any of this: the nightly
# run takes only the rows listed in scripts/ci/action-benchmarks.sh. These rows run whole sessions for seconds each,
# or need a browser, so they are run by hand on a quiet machine.
#
#   scripts/signals/logs-compare.sh go        end-to-end, low rate, stalled window, idle and window-table rows (host),
#                                             then the SDK's idle, stalled host, shared output, churn and resume rows
#                                             when SDK_ROOT names a plugin-sdk checkout
#   scripts/signals/logs-compare.sh browser   the render-bench rows in Chromium (pnpm bench:render)
#
# Numbers are recorded as "local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner
# class": run this inside a container limited with --cpus 2 and hold the machine's benchmark lock around it.
set -euo pipefail

mode=${1:-}
root=$(git rev-parse --show-toplevel)

case "$mode" in
  go)
    export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2
    cd "$root"
    go test ./backend/pkg/plugin/logsv2 -run '^$' -benchtime 1x -benchmem -cpu 2 -timeout 40m \
      -bench '^Benchmark(EndToEnd|LowRate|StalledWindow|IdleSessions|WindowTable)'
    go test ./backend/pkg/plugin/metric -run '^$' -benchtime 1x -benchmem -cpu 2 -timeout 10m \
      -bench '^BenchmarkFiniteQuery$/uncached'
    if [[ -n "${SDK_ROOT:-}" ]]; then
      cd "$SDK_ROOT"
      go test ./pkg/v2/logs -run '^$' -benchtime 1x -benchmem -cpu 2 -timeout 40m \
        -bench '^Benchmark(Idle|StalledHost|SharedOutput|Churn|Resume)'
    else
      echo "SDK_ROOT is not set: the SDK's idle, stalled host, shared output, churn and resume rows were not run" >&2
    fi
    ;;
  browser)
    cd "$root"
    pnpm bench:render
    echo "The kit's log matrix (bench/log) is a separate hand run: see bench/log/README.md" >&2
    ;;
  *)
    echo "Usage: scripts/signals/logs-compare.sh go|browser" >&2
    exit 2
    ;;
esac
