#!/usr/bin/env bash
set -euo pipefail

# run.sh mounts only the installed CLIs, this proof, and its output in a network-disabled container.
browser=$(find /ms-playwright -type f -name chrome-headless-shell -print -quit)
test -x "$browser"
"$browser" --version
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cd "$scratch"

/proof/omniview-dev theme preview /proof/proof.theme.json --browser "$browser" --out /output
NODE_OPTIONS='--require=/absent/theme-preview-hook.cjs' /proof/ov-theme preview /proof/proof.theme.json --browser "$browser"
/proof/theme-preview /output previews

# A rejected family must not launch Chromium or produce output. Use an absent browser to prove the order.
sed 's|#141B24|url(https://example.invalid/preview)|' /proof/proof.theme.json > invalid.theme.json
status=0
/proof/omniview-dev theme preview invalid.theme.json --browser /absent/chromium --out rejected > rejected.log 2>&1 || status=$?
if [[ $status != 1 ]] || ! grep -Fq 'error [schema]' rejected.log || [[ -e rejected ]]; then
  cat rejected.log >&2
  echo 'Invalid theme did not fail schema validation before browser launch.' >&2
  exit 1
fi
