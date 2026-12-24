#!/usr/bin/env bash
# One native capture of the new UI's Kubernetes Pods list on the real WKWebView, staged by stage.sh. Recipe and pitfalls: bench/table/native/stage.sh, bench/table/results/NATIVE-WKPERF.md.
#
#   bench/table/native/run.sh <tag> [--script FILE] [--duration SECONDS] [--out-root DIR]
#       a fresh copy of the HOME template, then `wkperf-wails record --webkit --script ...` launching the staged app. The capture is DIR/<tag> (it must not exist), with
#       the script as run (the connection of the template in front of FILE), `uptime` before and after, the provenance of the stage and the recorder's log in DIR/<tag>/run/,
#       `wkperf analyze --brief` in DIR/<tag>/analyze-brief.txt and the phase windows with their numbers in DIR/<tag>/phases.txt (phases.mjs). Timed runs: read `uptime` first and
#       keep the machine quiet (an app window opens and resizes: leave it in front); the load is recorded, never waited for.
#   bench/table/native/run.sh --hold
#       the app alone, no recorder, with the Inspector's script switch on, for evalpage.mjs; prints the endpoint file and the pid. End it with `kill <pid>` (a recorded pid only).
#
# Variables (all optional):
#   NTC_STAGE     the stage.sh directory (default /tmp/ntc)
#   NTC_HOME      the HOME the app runs under, replaced from the template on every run (default /tmp/n). It must stay VERY SHORT: the plugin's unix socket is
#                 `<resolved HOME>/.omniview-dev/profiles/<uuid>/runtime/tmp/plugin<up to 10 digits>`, 103 bytes at most, and macOS resolves /tmp to /private/tmp: `/tmp/n` is the longest
#                 that always fits (a longer one fails now and then with `bind: invalid argument` and the plugin "did not start"). A directory of that name that this script did not
#                 make (no `.ntc-home` in it) is never removed: pick another one-letter name.
#   NTC_APP       the bundle to run (default $NTC_STAGE/app/Omniview.dev.app). To compare two builds keep the first one: `ditto $NTC_STAGE/app/Omniview.dev.app $NTC_STAGE/app-before.app`
#                 and `cp $NTC_STAGE/provenance.json $NTC_STAGE/provenance-before.json` before `stage.sh build`, and run it with NTC_APP and NTC_PROVENANCE. Both carry the same bundle id
#                 and share the profile, so they must never run at the same time.
#   NTC_PROVENANCE  the provenance file copied into the capture (default $NTC_STAGE/provenance.json)
#   NTC_TOOLS     where wkperf and wkperf-wails are (default /tmp/perf-tools/bin)
#   RECORD_FLAGS  more flags for `wkperf-wails record` (for example `--native-sample --presentation`); the default is none, so the captures of two builds are alike
#   NTC_CONFIG    a JSON object merged into the script's `NTC` settings (see the `cfg` of pods.wkperf.js), for example '{"columns":"all"}': every column shown before the phases run
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
NTC_STAGE=${NTC_STAGE:-/tmp/ntc}
NTC_HOME=${NTC_HOME:-/tmp/n}
NTC_TOOLS=${NTC_TOOLS:-/tmp/perf-tools/bin}
NTC_APP=${NTC_APP:-$NTC_STAGE/app/Omniview.dev.app}
NTC_PROVENANCE=${NTC_PROVENANCE:-$NTC_STAGE/provenance.json}
exe=$NTC_APP/Contents/MacOS/Omniview
workspace=$NTC_STAGE/ws/workspace.json
template=$NTC_STAGE/home-template
die() { echo "run.sh: $*" >&2; exit 1; }

[ -x "$exe" ] || die "no app at $exe: run stage.sh"
[ -d "$template" ] || die "no home template at $template: run stage.sh home"
connection=$(cat "$NTC_STAGE/connection.txt")
# The profile's plugin socket must fit a unix socket path in the worst case (a 10-digit name); the resolved HOME is what counts.
resolved=$(cd "$(dirname "$NTC_HOME")" && pwd -P)/$(basename "$NTC_HOME")
id=$(jq -r .workspaceID "$workspace")
socket="$resolved/.omniview-dev/profiles/$id/runtime/tmp/plugin1234567890"
[ "${#socket}" -le 103 ] || die "NTC_HOME is too long: ${#socket} bytes of socket path ($socket), at most 103: use /tmp/n or another one-letter directory of /tmp"

# Everything the app keeps between two runs, from the template: the HOME (state root, plugin, evidence, kubeconfig) and WebKit's persistent store of this bundle id (local storage,
# IndexedDB, caches), which macOS keeps under the real ~/Library whatever HOME says. Only the two directories named for this workspace's own bundle id are removed.
fresh_home() {
  if [ -e "$NTC_HOME" ] && [ ! -e "$NTC_HOME/.ntc-home" ]; then
    die "$NTC_HOME exists and is not a directory of this script (no .ntc-home): set NTC_HOME to another very short path"
  fi
  rm -rf "$NTC_HOME"
  mkdir -p "$NTC_HOME"
  rsync -a --no-specials --no-devices "$template/" "$NTC_HOME/"
  touch "$NTC_HOME/.ntc-home"
  case "$id" in
    [0-9a-f]*-[0-9a-f]*-[0-9a-f]*-[0-9a-f]*-[0-9a-f]*) rm -rf "$HOME/Library/WebKit/dev.omniview.workspace.$id" "$HOME/Library/Caches/dev.omniview.workspace.$id" ;;
    *) die "the workspace id is not a UUID: $id" ;;
  esac
}

if [ "${1:-}" = --hold ]; then
  run_dir=$NTC_STAGE/run
  rm -rf "$run_dir"
  mkdir -p "$run_dir"
  fresh_home
  HOME=$NTC_HOME OMNIVIEW_WORKSPACE_FILE=$workspace \
    OMNIVIEW_WKPERF_TRACE=$run_dir/trace.ndjson OMNIVIEW_WKPERF_INSPECTOR_ENDPOINT_FILE=$run_dir/inspector.url OMNIVIEW_WKPERF_INSPECTOR_ALLOW_SCRIPT=1 \
    "$exe" >"$run_dir/app.log" 2>&1 &
  echo $! >"$run_dir/app.pid"
  for _ in $(seq 1 120); do [ -s "$run_dir/inspector.url" ] && break; sleep 0.5; done
  [ -s "$run_dir/inspector.url" ] || die "the app did not publish its inspector endpoint in 60 s (see $run_dir/app.log)"
  echo "app pid $(cat "$run_dir/app.pid"); endpoint file $run_dir/inspector.url"
  echo "  node $here/evalpage.mjs $run_dir/inspector.url -e 'return document.title'"
  echo "  kill $(cat "$run_dir/app.pid")   # ends it"
  exit 0
fi

tag=${1:-}
[ -n "$tag" ] || die "usage: run.sh <tag> [--script FILE] [--duration SECONDS] [--out-root DIR] | --hold"
shift
script_file=$here/pods.wkperf.js
duration=60
out_root=$here/../results
while [ $# -gt 0 ]; do
  case "$1" in
    --script) script_file=$2; shift 2 ;;
    --duration) duration=$2; shift 2 ;;
    --out-root) out_root=$2; shift 2 ;;
    *) die "unknown argument $1" ;;
  esac
done
mkdir -p "$out_root"
out=$(cd "$out_root" && pwd)/$tag
[ ! -e "$out" ] || die "$out exists"
scratch=$(mktemp -d "$NTC_STAGE/run-$tag.XXXXXX")
script=$scratch/script.js
ntc_config=${NTC_CONFIG:-}
[ -n "$ntc_config" ] || ntc_config='{}'
{
  printf 'const NTC = %s;\n' "$(jq -cn --arg c "$connection" --argjson extra "$ntc_config" '{ connection: $c } + $extra')"
  cat "$script_file"
} >"$script"

fresh_home
echo "uptime before: $(uptime)" | tee "$scratch/env.txt"
echo "start: $(date +%FT%T) tag=$tag duration=${duration}s home=$NTC_HOME script=$script_file" >>"$scratch/env.txt"
set +e
HOME=$NTC_HOME OMNIVIEW_WORKSPACE_FILE=$workspace PATH=$NTC_TOOLS:$PATH \
  wkperf-wails record --webkit --script "$script" --mode cpu --duration "${duration}s" --startup-timeout 60s ${RECORD_FLAGS:-} --out "$out" -- "$exe" >"$scratch/recorder.log" 2>&1
status=$?
set -e
echo "recorder exit $status; uptime after: $(uptime)" | tee -a "$scratch/env.txt"
cat "$scratch/recorder.log"

if [ -d "$out" ]; then
  mkdir -p "$out/run"
  cp "$scratch/env.txt" "$scratch/recorder.log" "$scratch/script.js" "$out/run/"
  cp "$NTC_PROVENANCE" "$out/run/provenance.json" 2>/dev/null || true
  if [ -s "$out/webkit.json" ]; then
    "$NTC_TOOLS/wkperf" analyze "$out/webkit.json" --ai=false --brief --max-bytes 8000 >"$out/analyze-brief.txt" 2>"$out/analyze-brief.err" || echo "wkperf analyze failed: see $out/analyze-brief.err" >&2
    NTC_TOOLS=$NTC_TOOLS node "$here/phases.mjs" "$out" --metrics >"$out/phases.txt" 2>"$out/phases.err" || echo "phases.mjs failed: see $out/phases.err" >&2
  else
    echo "run.sh: no webkit.json in $out (the recorder lost the Timeline: see the recorder log above)" >&2
  fi
fi
rm -rf "$scratch"
exit "$status"
