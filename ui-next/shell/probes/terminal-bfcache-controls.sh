#!/usr/bin/env bash
# The negative controls of the page restored from the back-forward cache (#698 item 20), run whole: each plants ONE fault, must turn red the assertion it is named for and no other, and must pass undetected with that assertion removed.
#
#   ui-next/shell/probes/terminal-bfcache-controls.sh            from the repository root; exit 0 only when every control is seen
#
# Two kinds, one table each:
#   source   a fault planted in the SOURCE (a copy of the file is kept and put back, whatever happens), against the vitest of the registry and the window (terminals.test.ts). Three runs: the clean tree passes; with the fault exactly
#            the named test fails (and no other); with the fault and the named test left out (`-t` with a negative pattern: the assertion removed) everything passes, the proof that no other test sees the fault.
#   probe    the faults of the page in a real browser (terminal-reattach-followups.mjs, PART=reattach-g): with the assertion it is named for it must be DETECTED, and with that assertion dropped (ASSERTION_OFF) NOT DETECTED.
#            FIXTURE_DIST=<dir> reuses a build of the fixture (node ui-next/shell/probes/terminal-build.mjs <dir>), else one is made.
# A line says `ok` when the control was seen and `WRONG` when it was not.
set -u
cd "$(dirname "$0")/../../.."
wrong=0
backups=()

restore() {
  for pair in "${backups[@]:-}"; do
    [ -n "$pair" ] || continue
    cp "${pair#*=}" "${pair%%=*}"
  done
}
trap restore EXIT

say() { printf '%-52s %s\n' "$1" "$2"; }

# ------------------------------------------------------------------------------------------------ source
terminal=ui-next/shell/panel/terminal
test_file=$terminal/terminals.test.ts
json="$(mktemp)"

# plant FILE SED-EXPRESSION: puts the fault in, and fails the control when the expression changed nothing.
plant() {
  local file="$1" copy
  shift
  copy="$(mktemp)"
  cp "$file" "$copy"
  backups+=("$file=$copy")
  sed -i "$@" "$file"
  if cmp -s "$file" "$copy"; then
    return 1
  fi
}
unplant() { restore; backups=(); }

# failed [-t PATTERN]: runs the file, prints the titles of the tests that failed, one a line; prints `ERROR` when the run produced no report.
failed() {
  rm -f "$json"
  pnpm exec vitest run "$test_file" --reporter=json --outputFile="$json" "$@" >/dev/null 2>&1
  if [ ! -s "$json" ]; then
    echo ERROR
    return
  fi
  if ! node -e "const r = JSON.parse(require('fs').readFileSync(process.argv[1], 'utf8')); for (const f of r.testResults) for (const a of f.assertionResults) if (a.status === 'failed') console.log(a.title);" "$json" 2>/dev/null; then
    echo ERROR
  fi
}

# source NAME FILE SED-EXPRESSION TITLE-FRAGMENT: clean passes; planted fails in exactly the test whose title holds the fragment; planted with that test left out passes.
source_control() {
  local name="$1" file="$2" expression="$3" title="$4" out count
  out="$(failed)"
  if [ -n "$out" ]; then
    say "source $name" "WRONG: the clean run already fails ($out), so the control proves nothing"
    wrong=$((wrong + 1))
    return
  fi
  if ! plant "$file" -e "$expression"; then
    say "source $name" "WRONG: the fault did not change $file (the expression matches nothing)"
    wrong=$((wrong + 1))
    unplant
    return
  fi
  out="$(failed)"
  count="$(grep -c . <<<"$out")"
  if [ "$out" = ERROR ] || [ "$count" -ne 1 ] || ! grep -qF -- "$title" <<<"$out"; then
    say "source $name" "WRONG: with the fault these failed: $(tr '\n' '|' <<<"$out") (only the test '$title' may)"
    wrong=$((wrong + 1))
    unplant
    return
  fi
  local escaped
  escaped="$(sed 's/[][\.*^$()+?{}|/]/\\&/g' <<<"$title")"
  out="$(failed -t "^(?!.*${escaped}).*\$")"
  if [ -n "$out" ]; then
    say "source $name" "WRONG: with the test removed these still failed: $(tr '\n' '|' <<<"$out"): the fault is seen by more than one assertion"
    wrong=$((wrong + 1))
  else
    say "source $name" "ok: red in '$title' only; with that test removed, not detected"
  fi
  unplant
}

source_control "the page never listens for pageshow" $terminal/terminals.ts "/window.addEventListener('pageshow', show);/d" 'attaches each terminal it left, once'
source_control "the page does not look at persisted" $terminal/terminals.ts 's/if (event.persisted) {/if (true) {/' 'does nothing when the page was not restored from the cache'
source_control "the page attaches a terminal that was over" $terminal/TerminalSessions.ts "s/if (state === 'running' || state === 'starting') {/if (state !== undefined) {/" 'attaches only what it left'
source_control "the page never stops listening for pageshow" $terminal/terminals.ts "/window.removeEventListener('pageshow', show);/d" 'listens from the moment the window attaches until it stops'
rm -f "$json"

# ------------------------------------------------------------------------------------------------ probe
dist="${FIXTURE_DIST:-}"
if [ -z "$dist" ]; then
  dist="$(mktemp -d)"
  rmdir "$dist"
  OMNIVIEW_UI=next node ui-next/shell/probes/terminal-build.mjs "$dist" >/dev/null 2>&1 || { echo "the fixture did not build"; exit 1; }
fi
probe_env=(env -i PATH="$PATH" HOME="$HOME" LD_LIBRARY_PATH=/tmp/c-libs/ex/usr/lib/x86_64-linux-gnu OMNIVIEW_UI=next FONT_DELAY_MS=40 FIXTURE_DIST="$dist")
probe() { # name assertion
  local name="$1" assertion="$2" with without
  with="$("${probe_env[@]}" NEGATIVE_CONTROL="$name" node ui-next/shell/probes/terminal-probe.mjs 2>&1)"; local with_status=$?
  without="$("${probe_env[@]}" NEGATIVE_CONTROL="$name" ASSERTION_OFF="^${assertion//./\\.}$" node ui-next/shell/probes/terminal-probe.mjs 2>&1)"; local without_status=$?
  if [ $with_status -eq 0 ] && grep -q "detected by $assertion" <<<"$with" && [ $without_status -eq 1 ] && grep -q "NOT DETECTED" <<<"$without"; then
    say "probe $name" "ok: detected by $assertion; with it dropped, not detected"
  else
    say "probe $name" "WRONG: with=$with_status without=$without_status: $(grep -E 'NEGATIVE' <<<"$with$without" | head -2 | cut -c1-200 | tr '\n' ' ')"
    wrong=$((wrong + 1))
  fi
}
probe bfcache-no-listener reattach.bfcache
probe bfcache-persisted-ignored reattach.bfcache-fresh
probe bfcache-gone-transient reattach.bfcache-gone
probe bfcache-ended-code-lost reattach.bfcache-ended

if [ $wrong -eq 0 ]; then
  echo "every control was seen"
else
  echo "$wrong control(s) NOT seen"
  exit 1
fi
