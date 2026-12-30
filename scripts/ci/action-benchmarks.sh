#!/usr/bin/env bash
set -euo pipefail

usage() {
  printf 'Usage: %s HOST_ROOT SDK_ROOT KUBERNETES_ROOT OUTPUT_DIR\n' "$0" >&2
  printf '       %s --paired BASE_HOST BASE_SDK BASE_KUBERNETES HOST_ROOT SDK_ROOT KUBERNETES_ROOT OUTPUT_DIR\n' "$0" >&2
  exit 2
}

fail() {
  printf 'action-benchmarks: %s\n' "$*" >&2
  exit 1
}

check_roots() {
  local root
  for root; do
    [[ $root = /* && -f $root/go.mod ]] || fail "expected an absolute Go checkout root: $root"
  done
}

baseline_host= baseline_sdk= baseline_kubernetes=
if [[ ${1-} == --paired ]]; then
  [[ $# == 8 ]] || usage
  check_roots "$2" "$3" "$4"
  baseline_host=$2 baseline_sdk=$3 baseline_kubernetes=$4
  shift 4
fi
[[ $# == 4 && -n $4 ]] || usage
host=$1 sdk=$2 kubernetes=$3
check_roots "$host" "$sdk" "$kubernetes"

mkdir -p -- "$4"
output=$(cd -- "$4" && pwd -P)

# Keep failed runs visible to artifact uploads, separate from a complete run.
stage=$(mktemp -d "$output/incomplete.XXXXXX")
work="$stage/work"
finish() {
  rm -rf -- "$work"
  if [[ $1 == 0 ]]; then
    rm -rf -- "$stage"
  else
    printf 'Incomplete action benchmark evidence: %s\n' "$stage" >&2
  fi
}
trap 'finish "$?"' EXIT

mkdir -- "$work"
baseline= candidate="$stage"
if [[ -n $baseline_host ]]; then
  baseline="$stage/baseline" candidate="$stage/candidate"
  mkdir -p -- "$baseline" "$candidate" "$output/baseline" "$output/candidate"
fi

# The caller provisions the toolchain and module cache. Do not download either.
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOSUMDB=off
export GOFLAGS=-mod=readonly GOMAXPROCS=2 LC_ALL=C
unset OMNIVIEW_ACTION_BASELINE_CATALOG OMNIVIEW_ACTION_BASELINE_CATALOG_OUT
unset OMNIVIEW_ACTION_RBAC_PAGES OMNIVIEW_ACTION_RBAC_PAGES_OUT
samples=5
benchtime=500ms
query_p95_limit_ns=200000000
compile_args=(-c -trimpath -buildvcs=false)
benchmark_args=(-test.short '-test.run=^$' "-test.benchtime=$benchtime"
  -test.benchmem "-test.cpu=$GOMAXPROCS" -test.timeout=10m)

sha256_file() {
  local hash
  if command -v sha256sum >/dev/null; then
    hash=$(sha256sum < "$1") || return
  else
    hash=$(shasum -a 256 < "$1") || return
  fi
  printf '%s\n' "${hash%% *}"
}

# Resolve once, before changing directories. Use this exact tool for both snapshots.
go_tool=$(type -P go) || fail 'Go is not on PATH'
go_dir=$(cd -- "$(dirname -- "$go_tool")" && pwd -P)
go_tool="$go_dir/${go_tool##*/}"
go_version=$("$go_tool" version)
go_sha256=$(sha256_file "$go_tool")

record() {
  printf '%s=%s\n' "$2" "$3" >> "$1/manifest.txt"
}
record_command() {
  local evidence=$1 field=$2 value
  shift 2
  value=$("$@") || return
  record "$evidence" "$field" "$value"
}

run_go_test() {
  local root=$1 log=$2
  shift 2
  if ! (cd -- "$root" && "$go_tool" test "$@") > "$log" 2>&1; then
    cat -- "$log" >&2
    printf 'action-benchmarks: go test failed in %s: %s\n' "$root" "$*" >&2
    return 1
  fi
}

prepare_snapshot() {
  local evidence=$1 host_root=$2 sdk_root=$3 kube_root=$4
  local catalog="$evidence/kubernetes-catalog.json" pages="$evidence/kubernetes-rbac-pages.json"

  record "$evidence" samples "$samples"
  record "$evidence" benchtime "$benchtime"
  record "$evidence" query_p95_limit_ns "$query_p95_limit_ns"
  record "$evidence" GOMAXPROCS "$GOMAXPROCS"
  record "$evidence" GOWORK "$GOWORK"
  record "$evidence" GOTOOLCHAIN "$GOTOOLCHAIN"
  record "$evidence" go_version "$go_version"
  record "$evidence" go_binary_sha256 "$go_sha256"
  record "$evidence" compile_args "${compile_args[*]}"
  record "$evidence" benchmark_args "${benchmark_args[*]}"
  record_command "$evidence" started_at date -u +%Y-%m-%dT%H:%M:%SZ
  record_command "$evidence" platform uname -srm
  record_command "$evidence" host_revision git -C "$host_root" rev-parse --verify HEAD
  record_command "$evidence" sdk_revision git -C "$sdk_root" rev-parse --verify HEAD
  record_command "$evidence" kubernetes_revision git -C "$kube_root" rev-parse --verify HEAD

  record_command "$evidence" load_before.catalog_export uptime
  OMNIVIEW_ACTION_BASELINE_CATALOG_OUT="$catalog" run_go_test "$kube_root" "$evidence/catalog-export.txt" \
    ./pkg/plugin/resource -short -count=1 -v -run '^TestActionBaselineKubernetesCatalogFixture$'
  [[ -s $catalog ]] || fail 'Kubernetes catalog export produced no fixture'
  record_command "$evidence" catalog_sha256 sha256_file "$catalog"

  record_command "$evidence" load_before.rbac_pages_export uptime
  OMNIVIEW_ACTION_RBAC_PAGES_OUT="$pages" run_go_test "$kube_root" "$evidence/rbac-pages-export.txt" \
    ./pkg/plugin/resource -count=1 -v -run '^TestActionBaselineKubernetesRBACPages$'
  [[ -s $pages ]] || fail 'Kubernetes RBAC page export produced no fixture'
  record_command "$evidence" rbac_pages_sha256 sha256_file "$pages"

  : > "$evidence/benchmarks.txt"
  : > "$evidence/required-benchmarks.txt"
  # PageLatency/page-size=8 already runs the same 50-page sweep as RBACPages,
  # with per-page timing added. Keep the measured sweep under one name.
  record "$evidence" excluded_benchmark 'BenchmarkActionBaselineKubernetesRBACPages: covered by BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=8'
}

probe() {
  local root=$1 test=$2 log=$3
  run_go_test "$root" "$log" ./backend/pkg/plugin/resource -count=1 -v -run "^$test\$" || return
  if ! grep -Eq "^--- PASS: $test([[:space:]]|$)" "$log"; then
    cat -- "$log" >&2
    printf 'action-benchmarks: %s did not run to completion\n' "$test" >&2
    return 1
  fi
}

# Measure both snapshots' absolute probes independently. Cold catalog and warm
# host-page latency use wall-clock percentiles, not iteration averages.
run_probes() {
  local evidence=$1 root=$2 status=0
  record_command "$evidence" load_before.cold_catalog uptime || return
  OMNIVIEW_ACTION_BASELINE_CATALOG="$evidence/kubernetes-catalog.json" \
    probe "$root" TestActionBaselineColdCatalogP95 "$evidence/cold-catalog.txt" || status=1
  record_command "$evidence" load_before.warm_rbac_page uptime || return
  OMNIVIEW_ACTION_RBAC_PAGES="$evidence/kubernetes-rbac-pages.json" \
    probe "$root" TestActionBaselineWarmPageP95 "$evidence/warm-rbac-page.txt" || status=1
  return "$status"
}

probe_status=0
if [[ -n $baseline ]]; then
  prepare_snapshot "$baseline" "$baseline_host" "$baseline_sdk" "$baseline_kubernetes"
  run_probes "$baseline" "$baseline_host" || probe_status=1
fi
prepare_snapshot "$candidate" "$host" "$sdk" "$kubernetes"
run_probes "$candidate" "$host" || probe_status=1

expected="$work/expected"
# With `new_ok`, a benchmark that printed nothing is one the snapshot does not have yet.
validate_samples() {
  local import_path=$1 raw=$2 new_ok=$3 report

  if ! report=$(awk -v package="$import_path" -v samples="$samples" -v procs="$GOMAXPROCS" \
    -v p95_limit="$query_p95_limit_ns" -v new_ok="$new_ok" '
    NR == FNR { counts[$1] = 0; next }
    /^pkg: / { actual = $2 }
    /^cpu: / { cpu = substr($0, 6) }
    /^PASS$/ { passes++ }
    /^Benchmark/ {
      name = $1
      if (!sub("-" procs "$", "", name) || !(name in counts)) {
        print package ": unexpected sample " $1
        invalid = 1
        next
      }
      time = bytes = allocs = p95_fields = 0
      p95 = ""
      for (i = 4; i <= NF; i += 2) {
        time += ($i == "ns/op")
        bytes += ($i == "B/op")
        allocs += ($i == "allocs/op")
        if ($i == "p95-ns/page") {
          p95 = $(i - 1)
          p95_fields++
        }
      }
      if ($2 !~ /^[1-9][0-9]*$/ || time != 1 || bytes != 1 || allocs != 1) {
        print package ": malformed sample " $0
        invalid = 1
        next
      }
      if (name ~ /^BenchmarkActionBaselineKubernetesRBACPageLatency\//) {
        if (p95_fields != 1 || p95 !~ /^([0-9]+([.][0-9]*)?|[.][0-9]+)([eE][+-]?[0-9]+)?$/ || p95 + 0 <= 0) {
          print package " " name ": missing or invalid p95-ns/page"
          invalid = 1
        } else if (p95 + 0 > p95_limit) {
          printf "%s %s: p95 %s ns/page exceeds %d ns/page\n", package, name, p95, p95_limit
          invalid = 1
        }
      }
      counts[name]++
    }
    END {
      if (passes != 1) {
        print package ": expected one successful test executable summary"
        invalid = 1
      }
      if (actual != package && !(new_ok && actual == "")) {
        print package ": missing or mismatched Go package header"
        invalid = 1
      }
      for (name in counts) {
        if (counts[name] != samples && !(new_ok && counts[name] == 0)) {
          printf "%s %s: got %d samples, want %d\n", package, name, counts[name], samples
          invalid = 1
        }
      }
      if (invalid) exit 1
      print (cpu == "" ? "unavailable" : cpu)
    }' "$expected" "$raw"); then
    printf '%s\n' "$report" >&2
    fail "$import_path did not produce the required samples"
  fi
  printf '%s\n' "$report"
}

compile_package() {
  local evidence=$1 root=$2 package=$3 executable=$4
  run_go_test "$root" "$evidence/compile.txt" "${compile_args[@]}" -o "$executable" "./$package"
  [[ -f $executable && -x $executable ]] || fail "go test did not compile an executable for $root/$package"
  rm -- "$evidence/compile.txt"
}

# A process that still executes the program after its run would share the machine with the next sample, and Linux does not write
# over a program that runs. It is named, given a moment to end by itself, and ended. Without /proc nothing is found, nor is a child
# of such a process that runs another program.
end_leftovers() {
  local program=$1 link pid tries parent described
  for link in /proc/[0-9]*/exe; do
    [[ $link -ef $program ]] || continue
    pid=${link#/proc/}
    pid=${pid%/exe}
    parent=$(awk '$1 == "PPid:" { print $2 }' "/proc/$pid/status" 2>/dev/null) || parent=unknown
    # Either may be gone by the time it is read, which must not end the job.
    described="pid $pid still executed the program after its run: $(tr '\0\n' '  ' < "/proc/$pid/cmdline" 2>/dev/null)" || true
    described+="(parent ${parent}: $(tr '\0\n' '  ' < "/proc/$parent/cmdline" 2>/dev/null))" || true
    printf 'action-benchmarks: %s\n' "$described" >&2
    # On the run's summary page too: a job that goes on must not hide who it was.
    if [[ -n ${GITHUB_ACTIONS-} ]]; then
      printf '::warning title=A benchmark program was still running::%s\n' "${described//%/%25}"
    fi
    for ((tries = 0; tries < 5; tries++)); do
      [[ $link -ef $program ]] || continue 2
      sleep 0.1
    done
    # The id may be another process's by now.
    [[ $link -ef $program ]] || continue
    printf 'action-benchmarks: ending it\n' >&2
    kill -KILL "$pid" 2>/dev/null || true
  done
}

# One run of a test executable, `count` samples of each row, into `raw`. It starts in an empty directory, with the same
# arguments and environment each time: no benchmark may pick up checkout-local files or the caller's fixtures.
run_executable() {
  local executable=$1 import_path=$2 fixture=$3 selection=$4 skip=$5 count=$6 raw=$7
  local runtime="$work/runtime" catalog_path= stderr="$7.stderr"

  rm -rf -- "$runtime"
  mkdir -p -- "$runtime/home" "$runtime/tmp"
  if [[ -n $fixture ]]; then
    catalog_path="$runtime/catalog.json"
    cp -- "$fixture" "$catalog_path"
  fi
  if ! (cd -- "$runtime" && exec env -i PATH="$go_dir:/usr/bin:/bin" \
      HOME="$runtime/home" TMPDIR="$runtime/tmp" GOMAXPROCS="$GOMAXPROCS" LC_ALL="$LC_ALL" TZ=UTC \
      GOWORK="$GOWORK" GOTOOLCHAIN="$GOTOOLCHAIN" GOFLAGS="$GOFLAGS" GOPROXY="$GOPROXY" \
      GONOPROXY="$GONOPROXY" GOSUMDB="$GOSUMDB" OMNIVIEW_ACTION_BASELINE_CATALOG="$catalog_path" \
      "$executable" "${benchmark_args[@]}" "-test.count=$count" "-test.bench=$selection" "-test.skip=$skip") > "$raw" 2> "$stderr"; then
    cat -- "$raw" "$stderr" >&2
    fail "benchmark executable failed for $import_path"
  fi
  if [[ -s $stderr ]]; then
    cat -- "$stderr" >&2
  fi
  rm -- "$stderr"
  end_leftovers "$executable"
}

# The raw output of a package's samples, checked and kept as evidence for each directory named.
keep_samples() {
  local import_path=$1 raw=$2 elapsed=$3 evidence cpu
  shift 3
  # Measured for the baseline alone, a row may be new: the candidate's own run has to have it.
  local new_ok=0
  if [[ $# -eq 1 && $1 == "$baseline" ]]; then new_ok=1; fi
  cpu=$(validate_samples "$import_path" "$raw" "$new_ok")

  for evidence; do
    record "$evidence" "cpu.$import_path" "$cpu"
    # A package all of whose rows are new printed no sample: it is no block of the report.
    grep -q '^Benchmark' "$raw" || continue
    cat -- "$raw" >> "$evidence/benchmarks.txt"
    # The binary prints PASS; go test normally adds this package summary.
    printf 'ok\t%s\t%ss\n' "$import_path" "$elapsed" >> "$evidence/benchmarks.txt"
  done
  rm -- "$raw"
}

# All the samples from one run of one executable.
measure_package() {
  local executable=$1 import_path=$2 fixture=$3 selection=$4 skip=$5
  shift 5
  local raw="$1/package.txt" started
  mv -- "$executable" "$work/benchmark.test"

  printf 'Benchmarking %s\n' "$import_path" >&2
  record_command "$1" "load_before.$import_path" uptime
  started=$SECONDS
  run_executable "$work/benchmark.test" "$import_path" "$fixture" "$selection" "$skip" "$samples" "$raw"
  keep_samples "$import_path" "$raw" "$((SECONDS - started))" "$@"
}

# Two executables that differ, a sample of one and then a sample of the other, round by round. A machine that is slower
# for part of the run is then slower for both: sampled one side after the other, its change reads as the code's.
measure_pair() {
  local import_path=$1 base_fixture=$2 candidate_fixture=$3 selection=$4 skip=$5
  local round side directory fixture started base_elapsed=0 candidate_elapsed=0
  printf 'Benchmarking %s\n' "$import_path" >&2
  record_command "$baseline" "load_before.$import_path" uptime
  record_command "$candidate" "load_before.$import_path" uptime
  # Both run under one name from one path: the executables differ by the code alone.
  mv -- "$work/baseline.test" "$work/baseline.bin"
  mv -- "$work/candidate.test" "$work/candidate.bin"
  for ((round = 1; round <= samples; round++)); do
    for side in baseline candidate; do
      if [[ $side == baseline ]]; then
        directory=$baseline fixture=$base_fixture
      else
        directory=$candidate fixture=$candidate_fixture
      fi
      # A new file: the last one may be executed by a process that the look through /proc does not see. A second line, without a test.
      rm -f -- "$work/benchmark.test"
      cp -- "$work/$side.bin" "$work/benchmark.test"
      started=$SECONDS
      run_executable "$work/benchmark.test" "$import_path" "$fixture" "$selection" "$skip" 1 "$directory/package.$round.txt"
      if [[ $side == baseline ]]; then
        base_elapsed=$((base_elapsed + SECONDS - started))
      else
        candidate_elapsed=$((candidate_elapsed + SECONDS - started))
      fi
    done
  done
  rm -- "$work/benchmark.test" "$work/baseline.bin" "$work/candidate.bin"
  # One report for a side: the first round's, with the samples of the later ones, and PASS only if every round printed it.
  for directory in "$baseline" "$candidate"; do
    awk '/^PASS$/ { passes++; next } NR == FNR || /^Benchmark/ { print } END { if (passes == ARGC - 1) print "PASS" }' \
      "$directory"/package.[0-9]*.txt > "$directory/package.txt"
    rm -- "$directory"/package.[0-9]*.txt
  done
  keep_samples "$import_path" "$baseline/package.txt" "$base_elapsed" "$baseline"
  keep_samples "$import_path" "$candidate/package.txt" "$candidate_elapsed" "$candidate"
}

# Select the listed leaves, not their unlisted siblings. Go splits ungrouped
# slashes into name components and ungrouped pipes into alternative paths.
# Compile separately for each snapshot to establish executable identity.
bench_package() {
  local root=$1 base_root=$2 module=$3 package=$4 fixture=${5-} skip=${6-}
  local import_path="$module/$package" selection candidate_digest state=measured reuse=
  local base_exe="$work/baseline.test" candidate_exe="$work/candidate.test"
  local base_fixture= candidate_fixture= evidence
  cat > "$expected"
  selection=$(awk -F / '{
    for (i = 1; i <= NF; i++) {
      gsub(/[][\\.^$*+?(){}|]/, "\\\\&", $i)
      printf "%s^%s$", (i > 1 ? "/" : sep), $i
    }
    sep = "|"
  } END { print "" }' "$expected")
  if [[ -n $fixture ]]; then
    if [[ -n $baseline ]]; then
      base_fixture="$baseline/$fixture"
    fi
    candidate_fixture="$candidate/$fixture"
  fi

  for evidence in "$baseline" "$candidate"; do
    [[ -n $evidence ]] || continue
    awk -v package="$import_path" '{ print package, $1 }' "$expected" >> "$evidence/required-benchmarks.txt"
    record "$evidence" "benchmark_selection.$import_path" "$selection"
    if [[ -n $skip ]]; then
      record "$evidence" "benchmark_skip.$import_path" "$skip"
    fi
  done
  local in_baseline=
  # A package the candidate has and the baseline does not is new as a whole.
  if [[ -n $baseline && ( -d $base_root/$package || ! -d $root/$package ) ]]; then
    in_baseline=1
    compile_package "$baseline" "$base_root" "$package" "$base_exe"
    record_command "$baseline" "executable_sha256.$import_path" sha256_file "$base_exe"
  elif [[ -n $baseline ]]; then
    record "$baseline" "measurement.$import_path" 'new: the baseline has no such package'
  fi
  compile_package "$candidate" "$root" "$package" "$candidate_exe"
  candidate_digest=$(sha256_file "$candidate_exe")
  record "$candidate" "executable_sha256.$import_path" "$candidate_digest"

  if [[ -n $in_baseline ]]; then
    if ! cmp -s "$base_exe" "$candidate_exe"; then
      state='measured; executable differs'
    elif [[ -n $fixture ]] && ! cmp -s "$base_fixture" "$candidate_fixture"; then
      state='measured; catalog fixture differs'
    else
      reuse=1
    fi
    if [[ -n $reuse ]]; then
      measure_package "$base_exe" "$import_path" "$base_fixture" "$selection" "$skip" "$baseline" "$candidate"
      record "$baseline" "measurement.$import_path" measured
      record "$candidate" "measurement.$import_path" 'identical executable measured once; source=baseline/benchmarks.txt'
      printf '%s: identical executable measured once (sha256=%s; source=baseline/benchmarks.txt)\n' \
        "$import_path" "$candidate_digest" >&2
      rm -- "$candidate_exe"
      return
    fi
    measure_pair "$import_path" "$base_fixture" "$candidate_fixture" "$selection" "$skip"
    record "$baseline" "measurement.$import_path" measured
  else
    measure_package "$candidate_exe" "$import_path" "$candidate_fixture" "$selection" "$skip" "$candidate"
  fi
  record "$candidate" "measurement.$import_path" "$state"
}

bench_package "$kubernetes" "$baseline_kubernetes" github.com/omniview/kubernetes pkg/plugin/resource <<'CASES'
BenchmarkActionBaselineKubernetesDiscovery/assemble
BenchmarkActionBaselineKubernetesDiscovery/lookup
BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=8
BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=32
BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=64
BenchmarkRBACPermissionsProjection/32-rules
BenchmarkRBACPermissionsProjection/256-rules
CASES

bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/action <<'CASES'
BenchmarkValidate
BenchmarkDescriptorDigest
BenchmarkActionBaselineCatalogValidation/Single
BenchmarkActionBaselineCatalogValidation/Catalog500
BenchmarkActionBaselineCatalogValidation/Catalog500RejectLastDepth
BenchmarkActionBaselineDescriptorDigest/Single
BenchmarkActionBaselineDescriptorDigest/Catalog500
BenchmarkActionBaselineDescriptorDigest/RejectDepth
BenchmarkD4Validation/AdmitSchema
BenchmarkD4Validation/RejectInvertedExactBounds
BenchmarkD4Validation/ValidateRawExact
BenchmarkD4Validation/ValidateCompiledRawExact
BenchmarkD4Validation/ValidateTaggedExact
BenchmarkD4Validation/ValidateCompiledTaggedExact
BenchmarkD4Validation/RejectInstanceWorkBudget
BenchmarkD4Validation/RejectNumberBudget
CASES

bench_package "$sdk" "$baseline_sdk" github.com/omniviewdev/plugin-sdk pkg/signals <<'CASES'
BenchmarkFrameBuildValidate/series-10000-grid
BenchmarkFrameProto/series-10000-grid/marshal
BenchmarkFrameWindowJSON/series-10000-grid/encode
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/access <<'CASES'
BenchmarkReach/targets=50/clusters=5
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/agentout <<'CASES'
BenchmarkFit/list-whole/rows=170
BenchmarkFit/list-cut/rows=5000
BenchmarkFit/object/pods=170
BenchmarkQuote/tags/32KiB
BenchmarkQuote/plain/32KiB
BenchmarkQuote/colors/32KiB
BenchmarkRedact/clean/32KiB
BenchmarkRedact/credentials/32KiB
CASES

# Go also matches a benchmark name with additional slash components, so
# exclude the unlisted experimental variants of the checks rows.
bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/checks '' \
  '^BenchmarkIncremental$/^checks=.*$/^prefilter=off$|^BenchmarkFullPass$/^objects=.*$/^workers=.*$/^(prefilter=off|turn=.*)$' <<'CASES'
BenchmarkIncremental/checks=50
BenchmarkFullPass/objects=100000/workers=2
BenchmarkRelist
BenchmarkStoreApply/clear-of-a-subject-with-no-finding
BenchmarkStoreFindings/nothing-changed
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/graphextract <<'CASES'
BenchmarkSelectorChange/indexed/distinct
BenchmarkSelectorChange/scan/distinct
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/graphquery <<'CASES'
BenchmarkGraphRead/History/page=1000/seam
BenchmarkGraphRead/Neighbourhood/now/depth=2/seam
BenchmarkGraphRead/Neighbourhood/at-7d/depth=2/seam
BenchmarkGraphRead/Find/with-removed/seam
BenchmarkGraphRead/Changes/first-page/seam
BenchmarkGraphRead/Changes/next-page/seam
BenchmarkGraphRead/Statement/names/seam
BenchmarkGraphRead/Statement/relationships/seam
BenchmarkGraphRead/ActionRuns/page=50/seam
BenchmarkWatchCommitted/idle=1000
BenchmarkWatchFanout/watches=1000
BenchmarkWatchCommitToNudge
BenchmarkWatchCommitToNext
BenchmarkWatchMemory/watches=1000/distinct-entries
BenchmarkWatchMemory/watches=1000/one-entry
BenchmarkWatchBurst/connection
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/actions <<'CASES'
BenchmarkRegistryLookup
BenchmarkRegistryList
BenchmarkCatalogAdmit/64-types
BenchmarkCatalogAdmit/512-types
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/activity <<'CASES'
BenchmarkActivityProgressPersist/runs=1
BenchmarkActivityProgressPersist/runs=4
BenchmarkActionBaselineProgressPersistence/runs=1
BenchmarkActionBaselineProgressPersistence/runs=4
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview internal/mcprelay <<'CASES'
BenchmarkActionBaselineMCPProjection
BenchmarkMCPProjection
BenchmarkActionBaselineGroupedDiscovery/ToolList
BenchmarkActionBaselineGroupedDiscovery/Catalog
BenchmarkActionBaselineListedBytes
BenchmarkPolicyUpdate
CASES

bench_package "$host" "$baseline_host" github.com/omniviewdev/omniview backend/pkg/plugin/resource kubernetes-catalog.json <<'CASES'
BenchmarkInvokePrepared/Unary
BenchmarkInvokePrepared/Stream
BenchmarkInvokePrepared/TrackedUnary
BenchmarkInvokePrepared/TrackedStream
BenchmarkActionBaselineRPC/Readiness/WarmCheck
BenchmarkActionBaselineRPC/Unary/ColdDiscovery
BenchmarkActionBaselineRPC/Stream/ColdDiscovery
BenchmarkActionBaselineRPC/TrackedUnary/ColdDiscovery
BenchmarkActionBaselineRPC/TrackedStream/ColdDiscovery
BenchmarkActionBaselineRPC/Unary/StaleDescriptor
BenchmarkActionBaselineRPC/Stream/OpenAndCancel
BenchmarkActionBaselineCatalogAdmission/ColdFetch
BenchmarkActionBaselineCatalogAdmission/Fetched
BenchmarkActionBaselineCatalogDiscovery/ColdObservation
BenchmarkActionBaselineCatalogDiscovery/RetainedObservation
BenchmarkGraphIngest/upsertOf
BenchmarkGraphIngest/edges
BenchmarkGraphIngest/project
BenchmarkGraphIngestSelectors/relabel/distinct
CASES

if [[ -n $baseline ]]; then
  record_command "$baseline" load_after uptime
fi
record_command "$candidate" load_after uptime
[[ $probe_status == 0 ]] || fail 'one or more absolute probes failed'
[[ $(sha256_file "$go_tool") == "$go_sha256" ]] || fail 'Go executable changed during sampling'

publish() {
  local evidence=$1 destination=$2 artifact
  for artifact in kubernetes-catalog.json catalog-export.txt kubernetes-rbac-pages.json rbac-pages-export.txt \
    cold-catalog.txt warm-rbac-page.txt manifest.txt required-benchmarks.txt benchmarks.txt; do
    mv -- "$evidence/$artifact" "$destination/$artifact"
  done
  printf 'Action benchmark samples: %s/benchmarks.txt\n' "$destination"
}

if [[ -n $baseline ]]; then
  publish "$baseline" "$output/baseline"
  publish "$candidate" "$output/candidate"
else
  publish "$candidate" "$output"
fi
