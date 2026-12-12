#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 || -z $1 ]]; then
  echo 'Usage: bash scripts/ci/theme-preview/run.sh OUTPUT_DIR' >&2
  exit 2
fi
mkdir -p -- "$1"
output=$(cd -- "$1" && pwd -P)
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.."
proof=$(mktemp -d /tmp/ov-theme-proof.XXXXXX)
trap 'rm -rf -- "$proof"' EXIT

export GOWORK=off CGO_ENABLED=0 GOOS=linux
export GOARCH
GOARCH=$(go env GOHOSTARCH)
go build -tags server -trimpath -o "$proof/" \
  ./cmd/omniview-dev github.com/omniviewdev/plugin-sdk/cmd/ov-theme ./scripts/ci/theme-preview
cp scripts/ci/theme-preview/{smoke.sh,proof.theme.json} "$proof/"

# Pin Chromium, system libraries and fallback fonts together.
image=mcr.microsoft.com/playwright:v1.64.1-noble@sha256:2f05f8a734509a7b3f26a912639488ee08f58a7b292d14d62271bcff9038768f
docker run --rm --init --platform "linux/$GOARCH" --network none --read-only --tmpfs /tmp:exec \
  --mount "type=bind,src=$proof,dst=/proof,readonly" \
  --mount "type=bind,src=$output,dst=/output" \
  --workdir /tmp "$image" bash /proof/smoke.sh
printf 'Preview PNGs: %s\n' "$output"
