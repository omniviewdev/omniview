#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 4 || -z $4 ]]; then
  printf 'Usage: %s HOST_ROOT SDK_ROOT KUBERNETES_ROOT OUTPUT_DIR\n' "$0" >&2
  exit 2
fi

fail() {
  printf 'action-benchmarks: %s\n' "$*" >&2
  exit 1
}

host=$1
sdk=$2
kubernetes=$3
for root in "$host" "$sdk" "$kubernetes"; do
  [[ $root = /* && -f $root/go.mod ]] || fail "expected an absolute Go checkout root: $root"
done

mkdir -p -- "$4"
output=$(cd -- "$4" && pwd -P)

# Keep failed runs visible to artifact uploads, separate from a complete run.
stage=$(mktemp -d "$output/incomplete.XXXXXX")
finish() {
  if [[ $1 == 0 ]]; then
    rm -rf -- "$stage"
  else
    printf 'Incomplete action benchmark evidence: %s\n' "$stage" >&2
  fi
}
trap 'finish "$?"' EXIT

# The caller provisions the toolchain and module cache. Do not download either.
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GOSUMDB=off
export GOFLAGS=-mod=readonly GOMAXPROCS=2 LC_ALL=C
unset OMNIVIEW_ACTION_BASELINE_CATALOG OMNIVIEW_ACTION_BASELINE_CATALOG_OUT
unset OMNIVIEW_ACTION_RBAC_PAGES OMNIVIEW_ACTION_RBAC_PAGES_OUT
samples=5
benchtime=100ms
query_p95_limit_ns=200000000

manifest="$stage/manifest.txt"
record() {
  printf '%s=%s\n' "$1" "$2" >> "$manifest"
}
record_command() {
  local field=$1 value
  shift
  value=$("$@")
  record "$field" "$value"
}

record samples "$samples"
record benchtime "$benchtime"
record query_p95_limit_ns "$query_p95_limit_ns"
record GOMAXPROCS "$GOMAXPROCS"
record GOWORK "$GOWORK"
record GOTOOLCHAIN "$GOTOOLCHAIN"
record_command started_at date -u +%Y-%m-%dT%H:%M:%SZ
record_command platform uname -srm
record_command go_version go version
record_command host_revision git -C "$host" rev-parse --verify HEAD
record_command sdk_revision git -C "$sdk" rev-parse --verify HEAD
record_command kubernetes_revision git -C "$kubernetes" rev-parse --verify HEAD

run_go_test() {
  local root=$1 log=$2
  shift 2
  if ! (cd -- "$root" && go test "$@") > "$log"; then
    cat -- "$log" >&2
    fail "go test failed in $root: $*"
  fi
}

record_fixture_sha256() {
  local field=$1 fixture=$2 hash
  if command -v sha256sum >/dev/null; then
    hash=$(sha256sum < "$fixture")
  else
    hash=$(shasum -a 256 < "$fixture")
  fi
  record "$field" "${hash%% *}"
}

catalog="$stage/kubernetes-catalog.json"
record_command load_before.catalog_export uptime
OMNIVIEW_ACTION_BASELINE_CATALOG_OUT="$catalog" run_go_test "$kubernetes" "$stage/catalog-export.txt" \
  ./pkg/plugin/resource -short -count=1 -v -run '^TestActionBaselineKubernetesCatalogFixture$'
[[ -s $catalog ]] || fail 'Kubernetes catalog export produced no fixture'
record_fixture_sha256 catalog_sha256 "$catalog"

pages="$stage/kubernetes-rbac-pages.json"
record_command load_before.rbac_pages_export uptime
OMNIVIEW_ACTION_RBAC_PAGES_OUT="$pages" run_go_test "$kubernetes" "$stage/rbac-pages-export.txt" \
  ./pkg/plugin/resource -count=1 -v -run '^TestActionBaselineKubernetesRBACPages$'
[[ -s $pages ]] || fail 'Kubernetes RBAC page export produced no fixture'
record_fixture_sha256 rbac_pages_sha256 "$pages"

: > "$stage/benchmarks.txt"
: > "$stage/required-benchmarks.txt"

# The leaf list selects parent benchmarks and checks what actually ran. Go can
# exit successfully when a benchmark was renamed, skipped or never selected.
bench_package() {
  local root=$1 module=$2 package=$3 import_path selection report
  import_path="$module/$package"
  local expected="$stage/expected" raw="$stage/package.txt"
  cat > "$expected"
  selection=$(awk -F / '!seen[$1]++ { names = names (names == "" ? "" : "|") $1 }
    END { print "^(" names ")$" }' "$expected")
  printf 'Benchmarking %s\n' "$import_path" >&2
  record_command "load_before.$import_path" uptime
  run_go_test "$root" "$raw" "./$package" -short -run '^$' -bench "$selection" \
    -count="$samples" -benchtime="$benchtime" -benchmem -cpu "$GOMAXPROCS"

  if ! report=$(awk -v package="$import_path" -v samples="$samples" -v procs="$GOMAXPROCS" \
    -v p95_limit="$query_p95_limit_ns" '
    NR == FNR { counts[$1] = 0; next }
    /^pkg: / { actual = $2 }
    /^cpu: / { cpu = substr($0, 6) }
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
      if (actual != package) {
        print package ": missing or mismatched Go package header"
        invalid = 1
      }
      for (name in counts) {
        if (counts[name] != samples) {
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
  record "cpu.$import_path" "$report"
  awk -v package="$import_path" '{ print package, $1 }' "$expected" >> "$stage/required-benchmarks.txt"
  cat -- "$raw" >> "$stage/benchmarks.txt"
  rm -- "$raw"
}

# PageLatency/page-size=8 already runs the same 50-page sweep as RBACPages,
# with per-page timing added. Keep the measured sweep under one name.
record excluded_benchmark 'BenchmarkActionBaselineKubernetesRBACPages: covered by BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=8'
bench_package "$kubernetes" github.com/omniview/kubernetes pkg/plugin/resource <<'CASES'
BenchmarkActionBaselineKubernetesDiscovery/assemble
BenchmarkActionBaselineKubernetesDiscovery/lookup
BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=8
BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=32
BenchmarkActionBaselineKubernetesRBACPageLatency/page-size=64
BenchmarkRBACPermissionsProjection/32-rules
BenchmarkRBACPermissionsProjection/256-rules
BenchmarkWorkloadRBACFilterWindows/all-targets-cached
BenchmarkWorkloadRBACFilterWindows/search-group-state-cached
BenchmarkWorkloadRBACFilterWindows/rotating-role-filters-cached
BenchmarkWorkloadRBACFilterWindows/rotating-role-filters-fresh
CASES

bench_package "$sdk" github.com/omniviewdev/plugin-sdk pkg/action <<'CASES'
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

bench_package "$sdk" github.com/omniviewdev/plugin-sdk pkg/v1/tools <<'CASES'
BenchmarkActionBaselineToolsSchemaAdmission/Valid
BenchmarkActionBaselineToolsSchemaAdmission/ValidClosedMinLength
BenchmarkActionBaselineToolsSchemaAdmission/RejectByteBudget
BenchmarkActionBaselineToolsSchemaAdmission/RejectDepthBudget
BenchmarkActionBaselineToolsSchemaAdmission/RejectNodeBudget
BenchmarkActionBaselineToolsSchemaAdmission/RejectExponentBudget
BenchmarkActionBaselineToolsSchemaAdmission/RejectNumberLengthBudget
BenchmarkActionBaselineToolsSchemaAdmission/RejectLocalReference
CASES

bench_package "$host" github.com/omniviewdev/omniview backend/pkg/actions <<'CASES'
BenchmarkRegistryLookup
BenchmarkRegistryList
BenchmarkCatalogAdmit/64-types
BenchmarkCatalogAdmit/512-types
CASES

bench_package "$host" github.com/omniviewdev/omniview backend/pkg/activity <<'CASES'
BenchmarkActivityProgressPersist/runs=1
BenchmarkActivityProgressPersist/runs=4
BenchmarkActionBaselineProgressPersistence/runs=1
BenchmarkActionBaselineProgressPersistence/runs=4
CASES

bench_package "$host" github.com/omniviewdev/omniview internal/mcprelay <<'CASES'
BenchmarkActionBaselineMCPProjection
BenchmarkMCPProjection
BenchmarkActionBaselineGroupedDiscovery/ToolList
BenchmarkActionBaselineGroupedDiscovery/Catalog
CASES

OMNIVIEW_ACTION_BASELINE_CATALOG="$catalog" bench_package "$host" github.com/omniviewdev/omniview backend/pkg/plugin/resource <<'CASES'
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
CASES

require_probe_pass() {
  local test=$1 log=$2
  if ! grep -Eq "^--- PASS: $test([[:space:]]|$)" "$log"; then
    cat -- "$log" >&2
    fail "$test did not run to completion"
  fi
}

# Cold catalog and warm host-page latency use wall-clock percentiles, not
# iteration averages or the provider-only page timings from the benchmarks.
record_command load_before.cold_catalog uptime
OMNIVIEW_ACTION_BASELINE_CATALOG="$catalog" run_go_test "$host" "$stage/cold-catalog.txt" \
  ./backend/pkg/plugin/resource -count=1 -v -run '^TestActionBaselineColdCatalogP95$'
require_probe_pass TestActionBaselineColdCatalogP95 "$stage/cold-catalog.txt"

record_command load_before.warm_rbac_page uptime
OMNIVIEW_ACTION_RBAC_PAGES="$pages" run_go_test "$host" "$stage/warm-rbac-page.txt" \
  ./backend/pkg/plugin/resource -count=1 -v -run '^TestActionBaselineWarmPageP95$'
require_probe_pass TestActionBaselineWarmPageP95 "$stage/warm-rbac-page.txt"
record_command load_after uptime

for artifact in kubernetes-catalog.json catalog-export.txt kubernetes-rbac-pages.json rbac-pages-export.txt \
  cold-catalog.txt warm-rbac-page.txt manifest.txt required-benchmarks.txt benchmarks.txt; do
  mv -- "$stage/$artifact" "$output/$artifact"
done
printf 'Action benchmark samples: %s/benchmarks.txt\n' "$output"
