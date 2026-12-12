#!/usr/bin/env bash
set -euo pipefail

# Mount only the installed CLI, this proof, and its output in a network-none container.
# Pass /proof/omniview-dev theme or /proof/ov-theme as this script's arguments.
browser=$(find /ms-playwright -type f -name chrome-headless-shell -print -quit)
test -x "$browser"
"$browser" --version
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cd "$scratch"

"$@" preview /proof/proof.theme.json --browser "$browser" --out /output
NODE_OPTIONS='--require=/absent/theme-preview-hook.cjs' "$@" preview /proof/proof.theme.json --browser "$browser"
/proof/theme-preview-check /output previews

# A rejected family must not launch Chromium or produce output. Use an absent browser to prove the order.
sed 's|#141B24|url(https://example.invalid/preview)|' /proof/proof.theme.json > invalid.theme.json
status=0
"$@" preview invalid.theme.json --browser /absent/chromium --out rejected > rejected.log 2>&1 || status=$?
if [[ $status != 1 ]] || ! grep -Fq 'error [schema]' rejected.log || [[ -e rejected ]]; then
  cat rejected.log >&2
  echo 'Invalid theme did not fail schema validation before browser launch.' >&2
  exit 1
fi
