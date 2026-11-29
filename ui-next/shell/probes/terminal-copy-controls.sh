#!/usr/bin/env bash
# The negative controls of copy on select and the multi-line paste warning (#697 step 5), run whole: each plants ONE fault and must be seen by the assertion it is named for, and by no other.
#
#   ui-next/shell/probes/terminal-copy-controls.sh            from the repository root; exit 0 only when every control is seen
#
# Three kinds, one table each:
#   probe    the faults of the page in a real browser, both engines (terminal-copy.mjs COPY_CONTROLS): with the assertion it is named for it must be DETECTED, and with that assertion dropped (ASSERTION_OFF) NOT DETECTED (the
#            proof that it trips that assertion and no other). FIXTURE_DIST=<dir> reuses a build of the fixture (node ui-next/shell/probes/terminal-build.mjs <dir>), else one is made.
#   source   a fault planted in the SOURCE (a copy of the file is kept and put back, whatever happens): the named test must FAIL with it and the same test must PASS without it (the clean run is the first line of the table).
#   go       the same for the host's Go (a bound not enforced, a font family that takes a semicolon) and for the drift between the declaration and the UI's copy of it.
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
probe copy-click-copies copy.click
probe copy-off-copies copy.off
probe paste-bracketed-asks paste.bracketed
probe paste-not-modal paste.asked
probe paste-preview-unbounded paste.bounded

# ------------------------------------------------------------------------------------------------ source and go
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
control "page asks with bracketed paste on (auto)" $terminal/pastePolicy.ts "s/if (setting === 'never' || (setting === 'auto' \&\& bracketed)) {/if (setting === 'never') {/" vt $terminal/pastePolicy.test.ts
control "page never asks ignored" $terminal/pastePolicy.ts "s/if (setting === 'never' ||/if (false ||/" vt $terminal/pastePolicy.test.ts
control "page trailing newline makes two lines" $terminal/pastePolicy.ts 's/return BREAK.test(withoutTrailingBreak(text));/return BREAK.test(text);/' vt $terminal/pastePolicy.test.ts
control "page preview unbounded" $terminal/pastePolicy.ts 's/^    if (lines.length < PREVIEW_LINES) {$/    if (true) {/' vt $terminal/pastePolicy.test.ts
control "page one line has no spaces" $terminal/pastePolicy.ts "s/    .join(' ');/    .join('');/" vt $terminal/pastePolicy.test.ts
control "page control characters drawn raw" $terminal/pastePolicy.ts "s/const shown = line.replace(CONTROLS, picture);/const shown = line;/" vt $terminal/pastePolicy.test.ts
control "page a second question replaces the first" $terminal/pasteGuard.ts 's/      if (current === undefined) {/      if (true) {/' vt $terminal/pasteGuard.test.ts
control "page the question of a closed terminal stays" $terminal/pasteGuard.ts 's/      if (current?.request.owner === owner) {/      if (false) {/' vt $terminal/pasteGuard.test.ts
control "page paste not asked of the guard" $terminal/xtermEngine.ts 's/if (ask \&\& pasteGuard !== undefined/if (false \&\& pasteGuard !== undefined/' vt $terminal/xtermEngine.test.ts -t "the paste guard"
control "page bracketed mode not told" $terminal/xtermEngine.ts 's/{ bracketed: terminal.modes.bracketedPasteMode }/{ bracketed: false }/' vt $terminal/xtermEngine.test.ts -t "the paste guard"
control "page a click is a drag" $terminal/xtermEngine.ts 's/const DRAG_PX = 2;/const DRAG_PX = 0;/' vt $terminal/xtermEngine.test.ts -t "the paste guard"
control "page another button selects" $terminal/xtermEngine.ts 's/ || event.button !== 0 ||/ ||/' vt $terminal/xtermEngine.test.ts -t "the paste guard"
control "page the window keeps listening after dispose" $terminal/xtermEngine.ts "/window.removeEventListener('mouseup', released, true);/d" vt $terminal/xtermEngine.test.ts -t "the paste guard"
control "page copy ignores the setting" $terminal/screen.ts "s/if (text !== '' \&\& preferences.getSnapshot().copyOnSelect) {/if (text !== '') {/" vt $terminal/screen.test.ts -t "copy on select"
control "page warning ignores the setting" $terminal/screen.ts "s/needsWarning(preferences.getSnapshot().multiLinePasteWarning, text, state.bracketed)/needsWarning('always', text, state.bracketed)/" vt $terminal/screen.test.ts -t "the paste warning"
control "page the confirmed text is asked again" $terminal/screen.ts 's/made.paste(chosen, { ask: false });/made.paste(chosen);/' vt $terminal/screen.test.ts -t "the paste warning"
control "page a closed terminal's question stays" $terminal/TerminalBody.tsx 's/      pastes?.drop(session.id);/      void pastes;/' vt $terminal/terminals.test.ts -t "the paste question"
control "page the keyboard is not on Cancel" $terminal/PastePrompt.tsx "s/data-paste-prompt=\"cancel\"\]'/data-paste-prompt=\"paste\"]'/" vt $terminal/PastePrompt.test.tsx

if [ $wrong -eq 0 ]; then
  echo "every control was seen"
else
  echo "$wrong control(s) NOT seen"
  exit 1
fi
