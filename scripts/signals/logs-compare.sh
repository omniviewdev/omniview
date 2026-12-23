#!/usr/bin/env bash
# Hand-run rows of the signals comparison suite (docs/signals/budgets.md). CI does not run any of this: the nightly
# run takes only the rows listed in scripts/ci/action-benchmarks.sh. These rows run whole sessions for seconds each,
# or need a browser, so they are run by hand on a quiet machine.
#
#   scripts/signals/logs-compare.sh go        end-to-end, low rate, stalled window, idle and window-table rows (host),
#                                             then the SDK's idle, stalled host, shared output, churn and resume rows
#                                             when SDK_ROOT names a plugin-sdk checkout
#   scripts/signals/logs-compare.sh browser   the render-bench rows in Chromium (pnpm bench:render)
#   scripts/signals/logs-compare.sh sdk-signals [--list] [FAMILY...]
#                                             the SDK rows of logs v2 (pkg/v2/logs) and of the signals port
#                                             (pkg/signals/logs), at the plugin-sdk version that go.mod pins, from
#                                             the module cache. benchstat compares the families that do the same
#                                             work on both sides; the others are only kept side by side.
#                                             --list prints the rows and runs no benchmark. The results go to a new
#                                             directory per run, under OUT or else in the temporary directory, where a
#                                             failed run leaves none. COUNT and BENCHTIME default to 5 and 500ms.
#   scripts/signals/logs-compare.sh host-signals
#                                             the host's rows of logs v2 (backend/pkg/plugin/logsv2) beside signals'
#                                             (backend/pkg/signals/desktop), inline and fetch, in one run: the frame,
#                                             window and throughput rows COUNT times, which benchstat compares, then
#                                             each scenario once. OUT, COUNT and BENCHTIME as above.
#
# Numbers are recorded as "local approximation, 2-CPU container on Apple arm64, to be re-recorded on the CI runner
# class": run this inside a container limited with --cpus 2 and hold the machine's benchmark lock around it.
set -euo pipefail

mode=${1:-}
root=$(git rev-parse --show-toplevel)

sdk=github.com/omniviewdev/plugin-sdk
# Paired families have the same names, inputs and unit of work on both sides.
sdk_paired="ScanLines SplitTimestamp Wire"
# Apart families share a name and not the work, so a comparison of their numbers would say nothing.
sdk_apart="Follow Idle StalledHost Resume Churn SharedOutput"
# The results directory of a run that nobody named, for the trap that removes it when the run fails.
sdk_tmp=""

# sdk_names FAMILY SIDE prints the names that the benchmarks of a family print, SIDE being logs-v2 or port.
sdk_names() {
  local a b shapes="plain-120B json-167B escapes-120B 4KB 1MiB"
  case "$1:$2" in
    ScanLines:*) for a in $shapes; do echo "BenchmarkScanLines/$a"; done ;;
    SplitTimestamp:*) for a in utc micros nanos offset none; do echo "BenchmarkSplitTimestamp/$a"; done ;;
    Wire:*)
      for a in convert marshal unmarshal convert-back; do
        for b in $shapes; do echo "BenchmarkWire/$a/$b"; done
      done
      ;;
    Follow:logs-v2)
      for a in 1 20 100; do
        for b in 1 100; do echo "BenchmarkFollow/sources=$a/read=$b-line"; done
      done
      ;;
    Follow:port)
      for a in 1 20 100; do
        for b in 1 100; do echo "BenchmarkFollow/${a}sources/$b-line"; done
      done
      ;;
    Idle:logs-v2) for a in 20 100; do echo "BenchmarkIdle/sessions=100/sources=$a"; done ;;
    StalledHost:logs-v2) for a in 20 100; do echo "BenchmarkStalledHost/sources=$a"; done ;;
    Resume:logs-v2) for a in 100 999 3000; do echo "BenchmarkResume/replay=$a"; done ;;
    Resume:port) for a in 1 100; do echo "BenchmarkResume/${a}sources"; done ;;
    Churn:logs-v2) for a in restart replace; do echo "BenchmarkChurn/$a"; done ;;
    SharedOutput:logs-v2) for a in 0s 200µs 2ms; do echo "BenchmarkSharedOutput/slow=$a"; done ;;
    Idle:port | StalledHost:port | Churn:port | SharedOutput:port) echo "Benchmark$1" ;;
    *)
      echo "no rows for $1 on $2" >&2
      return 1
      ;;
  esac
}

sdk_package() {
  if [[ $1 == logs-v2 ]]; then echo "$sdk/pkg/v2/logs"; else echo "$sdk/pkg/signals/logs"; fi
}

sdk_signals() {
  local list="" families="" family side name arg
  for arg in "$@"; do
    case "$arg" in
      --list) list=1 ;;
      *)
        if [[ " $sdk_paired $sdk_apart " != *" $arg "* ]]; then
          echo "Unknown family $arg. The families are: $sdk_paired $sdk_apart" >&2
          exit 2
        fi
        families="$families $arg"
        ;;
    esac
  done
  families=${families:-$sdk_paired $sdk_apart}

  # A module that the cache does not hold is an error, never a download. GONOPROXY=none, because an inherited
  # GONOPROXY or GOPRIVATE would fetch directly whatever GOPROXY says.
  export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOSUMDB=off GOFLAGS=-mod=readonly GOMAXPROCS=2
  cd "$root"
  local version
  version=$(go list -m -f '{{.Version}}{{if .Replace}} (replaced){{end}}' "$sdk")
  if [[ $version == *replaced* ]]; then
    echo "go.mod replaces $sdk: these rows are of the pinned release only" >&2
    exit 1
  fi

  if [[ -n $list ]]; then
    local found
    for side in logs-v2 port; do
      found=$(go test -run '^$' -list '^Benchmark' "$(sdk_package "$side")")
      for family in $families; do
        if ! grep -qx "Benchmark$family" <<<"$found"; then
          echo "Benchmark$family is missing from $(sdk_package "$side") at $version" >&2
          exit 1
        fi
      done
    done
    echo "plugin-sdk $version"
    printf '%-7s %-42s %s\n' kind 'logs v2 (pkg/v2/logs)' 'port (pkg/signals/logs)'
    for family in $families; do
      if [[ " $sdk_paired " == *" $family "* ]]; then
        for name in $(sdk_names "$family" port); do printf '%-7s %-42s %s\n' paired "$name" "$name"; done
      else
        for name in $(sdk_names "$family" logs-v2); do printf '%-7s %-42s %s\n' apart "$name" -; done
        for name in $(sdk_names "$family" port); do printf '%-7s %-42s %s\n' apart - "$name"; done
      fi
    done
    return
  fi

  if ! command -v benchstat >/dev/null; then
    echo "benchstat is not on PATH (.github/workflows/pr.yml pins the version)" >&2
    exit 1
  fi
  local count=${COUNT:-5} benchtime=${BENCHTIME:-500ms}
  local out kind file run_time samples missing=""
  # A new directory for each run: no file of an earlier run is read or left beside the results of this one.
  if [[ -n ${OUT:-} ]]; then
    mkdir -p "$OUT"
    out=$(mktemp -d "$OUT/run.XXXXXX")
  else
    out=$(mktemp -d)
    sdk_tmp=$out
    trap 'rm -rf -- "$sdk_tmp"' EXIT
  fi
  for side in logs-v2 port; do
    : >"$out/$side-paired.txt"
    : >"$out/$side-apart.txt"
  done
  {
    echo "plugin-sdk $version, host $(git rev-parse --short HEAD), count $count, benchtime $benchtime"
    go version
  } | tee "$out/meta.txt"

  for family in $families; do
    kind=apart
    [[ " $sdk_paired " == *" $family "* ]] && kind=paired
    for side in logs-v2 port; do
      run_time=$benchtime
      # The logs v2 scenario rows run a whole scenario in one iteration, as S0 recorded them.
      case "$side:$family" in
        logs-v2:Idle | logs-v2:StalledHost | logs-v2:Resume | logs-v2:Churn | logs-v2:SharedOutput) run_time=1x ;;
      esac
      file=$out/$side-$family.txt
      go test "$(sdk_package "$side")" -run '^$' -bench "^Benchmark$family\$" \
        -benchtime "$run_time" -count "$count" -benchmem -cpu 2 -timeout 40m | tee "$file"
      cat "$file" >>"$out/$side-$kind.txt"
      for name in $(sdk_names "$family" "$side"); do
        samples=$(awk -v want="$name" '{ got = $1; sub(/-[0-9]+$/, "", got) }
          got == want && $2 ~ /^[0-9]+$/ { n++ } END { print n + 0 }' "$file")
        if [[ $samples -ne $count ]]; then
          missing="$missing
  $side $name: $samples of $count samples"
        fi
      done
    done
  done
  if [[ -n $missing ]]; then
    echo "Expected rows are missing at plugin-sdk $version:$missing" >&2
    exit 1
  fi

  if [[ -s $out/port-paired.txt ]]; then
    # The two sides are two packages: without -ignore pkg benchstat puts them in separate tables.
    benchstat -ignore pkg "logs-v2=$out/logs-v2-paired.txt" "port=$out/port-paired.txt" | tee "$out/benchstat.txt"
  fi
  trap - EXIT
  echo "Results are in $out" >&2
}

host_signals() {
  export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2
  cd "$root"
  if ! command -v benchstat >/dev/null; then
    echo "benchstat is not on PATH (.github/workflows/pr.yml pins the version)" >&2
    exit 1
  fi
  local count=${COUNT:-5} benchtime=${BENCHTIME:-500ms} out side package transport samples missing=""
  out=$(mkdir -p "${OUT:=${TMPDIR:-/tmp}}" && mktemp -d "$OUT/host.XXXXXX")
  {
    echo "host $(git rev-parse --short HEAD), count $count, benchtime $benchtime"
    go version
  } | tee "$out/meta.txt"

  for side in logs-v2 inline fetch; do
    package=./backend/pkg/signals/desktop transport=$side
    if [[ $side == logs-v2 ]]; then package=./backend/pkg/plugin/logsv2 transport=""; fi
    SIGNALS_TRANSPORT=$transport go test "$package" -run '^$' -bench '^Benchmark(HostToWindow|WindowAppend|Throughput)$' \
      -benchtime "$benchtime" -count "$count" -benchmem -cpu 2 -timeout 60m | tee "$out/$side.txt"
    # Five shapes of each of: the two window counts, the append and the throughput row.
    samples=$(grep -c '^Benchmark' "$out/$side.txt" || true)
    if [[ $samples -ne $((20 * count)) ]]; then
      missing="$missing
  $side: $samples of $((20 * count)) samples"
    fi
    SIGNALS_TRANSPORT=$transport go test "$package" -run '^$' \
      -bench '^Benchmark(EndToEnd|LowRate|StalledWindow|StalledWindowEvents|IdleSessions)$' \
      -benchtime 1x -benchmem -cpu 2 -timeout 20m | tee "$out/$side-scenarios.txt"
  done
  go test ./backend/pkg/signals/desktop -run '^$' -bench '^BenchmarkCachedQuery$' \
    -benchtime "$benchtime" -count "$count" -benchmem -cpu 2 | tee "$out/cached-query.txt"
  if [[ -n $missing ]]; then
    echo "Expected rows are missing:$missing" >&2
    exit 1
  fi
  # The sides are two packages: without -ignore pkg benchstat puts them in separate tables.
  benchstat -ignore pkg "logs-v2=$out/logs-v2.txt" "inline=$out/inline.txt" "fetch=$out/fetch.txt" | tee "$out/benchstat.txt"
  echo "Results are in $out" >&2
}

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
  sdk-signals)
    shift
    sdk_signals "$@"
    ;;
  host-signals)
    host_signals
    ;;
  *)
    echo "Usage: scripts/signals/logs-compare.sh go|browser|sdk-signals [--list] [FAMILY...]|host-signals" >&2
    exit 2
    ;;
esac
