#!/usr/bin/env bash
# The negative controls of the accessible scrollback view (#698 item 18), run whole: each plants ONE fault and must be seen by the assertion it is named for, and by no other.
#
#   ui-next/shell/probes/terminal-accessible-controls.sh      from the repository root; exit 0 only when every control is seen
#
# Two kinds, one table each:
#   probe    the faults of the page in a real browser, both engines (terminal-accessible.mjs ACCESSIBLE_CONTROLS): with the assertion it is named for it must be DETECTED, and with that assertion dropped (ASSERTION_OFF) NOT DETECTED (the
#            proof that it trips that assertion and no other). FIXTURE_DIST=<dir> reuses a build of the fixture (node ui-next/shell/probes/terminal-build.mjs <dir>), else one is made.
#   source   a fault planted in the SOURCE (a copy of the file is kept and put back, whatever happens): the named test must FAIL with it and the same test must PASS without it (the clean run is the first line of the table).
# A line says `ok` when the control was seen and `WRONG` when it was not.
set -u
cd "$(dirname "$0")/../../.."
export PATH="$HOME/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/bin:$PATH" GOWORK=off GOTOOLCHAIN=local
wrong=0
backups=()

restore() {
  for pair in "${backups[@]:-}"; do
    [ -n "$pair" ] || continue
    cp "${pair#*=}" "${pair%%=*}"
  done
}
trap restore EXIT

say() { printf '%-34s %s\n' "$1" "$2"; }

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
probe accessible-editable accessible.readonly
probe accessible-escape-swallowed accessible.escape
probe accessible-rows-not-joined accessible.joined
probe accessible-unlabelled accessible.axe

# ------------------------------------------------------------------------------------------------ source
# plant FILE SED-EXPRESSION: puts the fault in, and fails the control when the expression changed nothing.
plant() {
  local file="$1" expression="$2" copy
  copy="$(mktemp)"
  cp "$file" "$copy"
  backups+=("$file=$copy")
  sed -i "$expression" "$file"
  if cmp -s "$file" "$copy"; then
    return 1
  fi
}
unplant() { restore; backups=(); }

# control NAME FILE SED-EXPRESSION COMMAND...: clean must pass, planted must fail.
control() {
  local name="$1" file="$2" expression="$3"; shift 3
  if ! "$@" >/dev/null 2>&1; then
    say "$name" "WRONG: the clean run already fails, so the control proves nothing"
    wrong=$((wrong + 1))
    return
  fi
  if ! plant "$file" "$expression"; then
    say "$name" "WRONG: the fault did not change $file (the expression matches nothing)"
    wrong=$((wrong + 1))
    unplant
    return
  fi
  local out
  if out="$("$@" 2>&1)"; then
    say "$name" "WRONG: not detected"
    wrong=$((wrong + 1))
  elif grep -qE '\[build failed\]|\[setup failed\]|Transform failed|Failed to parse|^SyntaxError|Unexpected token|declared and not used|imported and not used' <<<"$out"; then
    say "$name" "WRONG: the planted fault does not compile, so no test ran against it"
    wrong=$((wrong + 1))
  else
    say "$name" "ok: clean passes, planted fails"
  fi
  unplant
}

vt() { npx vitest run "$@"; }
terminal=ui-next/shell/panel/terminal
control "page the view is editable" $terminal/accessible/useAccessibleView.tsx 's/ readOnly spellCheck/ spellCheck/' vt $terminal/accessible/useAccessibleView.test.tsx -t "is read only"
control "page Escape does not return" $terminal/accessible/useAccessibleView.tsx "s/(event.key === 'Escape' \&\& plain) || chord/chord/" vt $terminal/accessible/useAccessibleView.test.tsx -t "Escape closes it"
control "page the chord does not open it" $terminal/keys.ts "s/return 'accessibleView';/return 'terminal';/" vt $terminal/keys.test.ts -t "accessible scrollback"
control "page the command is not offered" ui-next/plugins/host/palette.ts "s/if (terminalAccessibleView !== undefined) {/if (false) {/" vt ui-next/plugins/host/palette.test.ts -t "accessible scrollback"
control "page rows are not joined" $terminal/xtermEngine.ts 's/if (line.isWrapped \&\& out.length > 0 \&\& index > from) {/if (false) {/' vt $terminal/accessible/scrollbackText.test.ts -t "joins the rows"
control "page the blank rows below stay" $terminal/accessible/scrollbackText.ts 's/\.trimEnd();/;/' vt $terminal/accessible/scrollbackText.test.ts -t "cuts the blank end"
control "page the view has no name" $terminal/accessible/useAccessibleView.tsx 's/ aria-label={ACCESSIBLE_VIEW_LABEL}//' vt $terminal/accessible/useAccessibleView.test.tsx -t "holds the buffer as plain text"
control "page the buffer is read once for each line" $terminal/screen.ts 's/return disposed ? undefined : scrollbackText(emulator);/return disposed ? undefined : emulator.lines(0, 1) + emulator.lines(0, Number.MAX_SAFE_INTEGER);/' vt $terminal/accessible/useAccessibleView.test.tsx -t "5,000 lines"

if [ $wrong -eq 0 ]; then
  echo "every control was seen"
else
  echo "$wrong control(s) NOT seen"
  exit 1
fi
