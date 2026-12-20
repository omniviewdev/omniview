#!/usr/bin/env bash
# Measure cold-start time of the native macOS app.
#
# Builds the production bundle (task package), then launches it N times with a
# throwaway state directory and waits for the shell to be interactive. The app
# quits itself once it is (OMNIVIEW_STARTUP_EXIT=1). The shell in ui/ reports
# through DiagnosticsClient.ReportStartupReady; ui-next reports ui_interactive
# to the telemetry hub, and each run is then read from the hub's local store
# (the app.startup trace under <state>/telemetry/store, plans/06 section 2.3).
# Prints per-run timings and min/median/max.
#
#   scripts/perf/coldstart.sh [-n RUNS] [--no-build] [--app PATH] [--fresh]
#                             [--timeout SECS] [--json FILE]
#
# Metrics (milliseconds; "launch" is just before `open -n`):
#   total        launch -> shell interactive (first frame painted after the router renders)
#   exec         launch -> Go process start (LaunchServices + exec)
#   webview      launch -> webview navigation start (Go init, services, window)
#   frontend     webview navigation start -> shell interactive
#   react_commit webview navigation start -> router's first commit (ui-next: React's first commit)
#   ("source" in --json says where a run was read: "report" or "hub")
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
RUNS=5
BUILD=1
APP="$ROOT/bin/Omniview.app"
FRESH=0
TIMEOUT=60
JSON_OUT=""

usage() { sed -n '2,21p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    -n|--runs) RUNS="$2"; shift 2 ;;
    --no-build) BUILD=0; shift ;;
    --app) APP="$2"; shift 2 ;;
    --fresh) FRESH=1; shift ;;
    --timeout) TIMEOUT="$2"; shift 2 ;;
    --json) JSON_OUT="$2"; shift 2 ;;
    -h|--help) usage 0 ;;
    *) echo "unknown argument: $1" >&2; usage 2 ;;
  esac
done

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "coldstart.sh only supports macOS" >&2
  exit 2
fi

if [[ $BUILD -eq 1 ]]; then
  echo "==> building production bundle (task package)" >&2
  (cd "$ROOT" && task package) >&2
fi

BIN="$APP/Contents/MacOS/Omniview"
if [[ ! -x "$BIN" ]]; then
  echo "app binary not found: $BIN (run without --no-build, or pass --app)" >&2
  exit 1
fi

if pgrep -f "^$BIN" >/dev/null; then
  echo "an instance of $BIN is already running; quit it first" >&2
  exit 1
fi
command -v python3 >/dev/null || { echo "python3 is required" >&2; exit 1; }

WORK="$(mktemp -d "${TMPDIR:-/tmp}/omniview-coldstart.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
RESULTS="$WORK/results.jsonl"
: >"$RESULTS"

now_ms() { perl -MTime::HiRes=time -e 'printf "%.0f\n", time * 1000'; }

# Kill any instance of this build left behind (the app ignores SIGTERM).
kill_leftovers() {
  pkill -f "^$BIN" 2>/dev/null || true
  sleep 0.5
  pkill -9 -f "^$BIN" 2>/dev/null || true
}

# run_once <label> <state dir>; appends a JSON line to $RESULTS unless label is "warmup".
# Launches through LaunchServices (open -n) so the window comes to the front:
# WebKit does not paint, and so never reports, while the window is hidden.
run_once() {
  local label="$1" state="$2" report="$WORK/report.json" log="$WORK/run-$1.log"
  rm -f "$report"
  mkdir -p "$state"

  local launch pid deadline
  launch="$(now_ms)"
  open -n -W \
    --env "OMNIVIEW_STATE_DIR=$state" \
    --env "OMNIVIEW_STARTUP_REPORT=$report" \
    --env OMNIVIEW_STARTUP_EXIT=1 \
    --stdout "$log" --stderr "$log" \
    "$APP" &
  pid=$!

  deadline=$(( $(date +%s) + TIMEOUT ))
  while [[ ! -s "$report" ]]; do
    # ui-next writes no report: it quits once the hub's startup join has finished, and the run is read from the hub below.
    if ! kill -0 "$pid" 2>/dev/null; then
      break
    fi
    if (( $(date +%s) >= deadline )); then
      echo "run $label: no startup report after ${TIMEOUT}s; log:" >&2
      tail -20 "$log" >&2
      kill_leftovers
      return 1
    fi
    sleep 0.02
  done

  # The app quits itself after reporting; force it after 15s.
  for _ in $(seq 1 150); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.1
  done
  if kill -0 "$pid" 2>/dev/null; then
    echo "run $label: app did not quit, killing it" >&2
    kill_leftovers
  fi
  wait "$pid" 2>/dev/null || true
  sleep 1  # let the window server settle before the next launch

  if [[ ! -s "$report" ]]; then
    # The hub's store: this run's app.startup trace.
    if ! read_hub "$state" "$launch" "$label" >"$WORK/hub.json"; then
      echo "run $label: app exited without a startup report, and the hub has no ui_interactive for it; log:" >&2
      tail -20 "$log" >&2
      return 1
    fi
    [[ "$label" == "warmup" ]] || cat "$WORK/hub.json" >>"$RESULTS"
    return 0
  fi
  [[ "$label" == "warmup" ]] && return 0
  python3 -I - "$report" "$launch" "$label" >>"$RESULTS" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
launch = int(sys.argv[2])
print(json.dumps({
    "run": int(sys.argv[3]),
    "source": "report",
    "total": round(r["ui_ready_unix_ms"] - launch),
    "exec": round(r["process_start_unix_ms"] - launch),
    "webview": round(r["nav_start_unix_ms"] - launch),
    "frontend": round(r["ui_ready_unix_ms"] - r["nav_start_unix_ms"]),
    "react_commit": round(r["ui_committed_ms"]),
    "hidden": bool(r.get("ui_hidden_at_commit")),
}))
PY
}

# read_hub <state dir> <launch ms> <label>: prints the run's JSON line from the newest app.startup trace in the hub's local
# store that started after the launch; fails when there is none or it has no ui_interactive phase. The store's segments are
# OTLP/JSON lines, gzip'd once closed (internal/telemetry/hub/store/doc.go). The process start is the trace's start; the page's
# navigation start and first commit are events of its root span (internal/telemetry/frontend_startup.go).
read_hub() {
  python3 -I - "$1" "$2" "$3" <<'PY'
import glob, gzip, json, os, sys
state, launch, label = sys.argv[1], int(sys.argv[2]), sys.argv[3]
roots, phases = {}, {}
paths = glob.glob(os.path.join(state, "**", "telemetry", "store", "traces", "*.jsonl*"), recursive=True)
for path in paths:
    try:
        with (gzip.open if path.endswith(".gz") else open)(path, "rt") as f:
            lines = f.read().splitlines()
    except (OSError, EOFError):
        continue
    for line in lines:
        try:
            req = json.loads(line)
        except ValueError:
            continue  # a torn last line
        for rs in req.get("resourceSpans", []):
            for ss in rs.get("scopeSpans", []):
                for s in ss.get("spans", []):
                    tid = s.get("traceId")
                    if s.get("name") == "app.startup":
                        roots[tid] = s
                    elif s.get("name") == "app.startup.phase":
                        attrs = {a.get("key"): a.get("value", {}).get("stringValue") for a in s.get("attributes", [])}
                        phases.setdefault(tid, {})[attrs.get("omniview.startup.phase")] = int(s["endTimeUnixNano"]) / 1e6
ms = lambda ns: int(ns) / 1e6
runs = [(ms(r["startTimeUnixNano"]), tid) for tid, r in roots.items() if ms(r["startTimeUnixNano"]) >= launch - 1000]
if not runs:
    sys.exit(1)
start, tid = max(runs)
ui = phases.get(tid, {}).get("ui_interactive")
if ui is None:
    sys.exit(1)
events = {e.get("name"): ms(e["timeUnixNano"]) for e in roots[tid].get("events", [])}
nav, commit = events.get("js.navigation.start"), events.get("js.first.commit")
print(json.dumps({
    "run": 0 if label == "warmup" else int(label),
    "source": "hub",
    "total": round(ui - launch),
    "exec": round(start - launch),
    "webview": None if nav is None else round(nav - launch),
    "frontend": None if nav is None else round(ui - nav),
    "react_commit": None if nav is None or commit is None else round(commit - nav),
    # Unknown: the hub's trace does not say whether the window was hidden (see the note in the summary).
    "hidden": None,
}))
PY
}

STATE="$WORK/state"
echo "==> $BIN" >&2
if [[ $FRESH -eq 0 ]]; then
  echo "==> warm-up run (initialises the state directory, not counted)" >&2
  run_once warmup "$STATE"
fi
for i in $(seq 1 "$RUNS"); do
  if [[ $FRESH -eq 1 ]]; then STATE="$WORK/state-$i"; fi
  run_once "$i" "$STATE"
  echo "    run $i/$RUNS: $(tail -1 "$RESULTS")" >&2
done

python3 -I - "$RESULTS" "$JSON_OUT" "$(cd "$ROOT" && git rev-parse --short HEAD 2>/dev/null || echo unknown)" <<'PY'
import json, statistics, sys
rows = [json.loads(l) for l in open(sys.argv[1]) if l.strip()]
# WebKit does not paint hidden windows, so those runs only measure how long the
# window stayed in the background. Leave them out of the summary.
hidden = [r["run"] for r in rows if r["hidden"]]
if hidden:
    print(f"warning: window was hidden in runs {hidden}; excluded from the summary")
all_rows, rows = rows, [r for r in rows if not r["hidden"]] or rows
metrics = ["total", "exec", "webview", "frontend", "react_commit"]
# A run read from the hub may lack a page mark; each metric is summarised over the runs that have it.
values = {m: [r[m] for r in rows if r.get(m) is not None] for m in metrics}
summary = {m: {
    "min": min(v),
    "median": statistics.median(v),
    "max": max(v),
} for m, v in values.items() if v}
print(f"cold start, {len(rows)} runs, commit {sys.argv[3]} (ms)")
print(f"{'metric':<12}{'min':>8}{'median':>8}{'max':>8}")
for m in metrics:
    if m not in summary:
        print(f"{m:<12}{'-':>8}{'-':>8}{'-':>8}")
        continue
    s = summary[m]
    print(f"{m:<12}{s['min']:>8}{s['median']:>8g}{s['max']:>8}")
from_hub = [r["run"] for r in rows if r.get("source") == "hub"]
if from_hub:
    print(f"note: runs {from_hub} were read from the hub's store, which cannot tell whether the window was hidden; "
          "a hidden window delays ui_interactive, so check those runs for outliers")
if sys.argv[2]:
    json.dump({"commit": sys.argv[3], "runs": all_rows, "summary": summary}, open(sys.argv[2], "w"), indent=2)
PY
