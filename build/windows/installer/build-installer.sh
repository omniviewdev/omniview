#!/bin/bash
# Builds the per-user Windows setup from a built Omniview.exe:
#   build-installer.sh <Omniview.exe> <version> <out-dir> <channel>
# writes <out-dir>/Omniview_<version>_windows_amd64_setup.exe and prints its path.
# The setup of a feature channel installs beside the app, as "Omniview (<channel>)"
# with its own folder, uninstall entry and Start Menu shortcut; stable and nightly
# install as "Omniview".
# Needs makensis on PATH (or MAKENSIS) and Go; the WebView2 bootstrapper comes
# from the Wails CLI version that go.mod pins.
set -euo pipefail

if [ "$#" -ne 4 ]; then
  printf 'usage: %s <Omniview.exe> <version> <out-dir> <channel>\n' "$0" >&2
  exit 2
fi
exe="$1" version="$2" out_dir="$3" channel="$4"
[ -f "$exe" ] || { printf 'no such executable: %s\n' "$exe" >&2; exit 1; }

# The name goes into a folder, a registry key and a file name. An unknown channel
# stops here: taken for stable, its setup would install over stable.
# The feature pattern is that of internal/releasechannel.
case "$channel" in
  stable | nightly) name=Omniview ;;
  *)
    if [[ ! "$channel" =~ ^feature-[a-z][a-z0-9-]{0,30}[a-z0-9]$ ]]; then
      printf 'not a release channel: %s\n' "$channel" >&2
      exit 1
    fi
    name="Omniview ($channel)"
    ;;
esac

# VIProductVersion takes four numbers: drop the prerelease and build suffix and pad.
numeric="${version%%[-+]*}"
if [[ ! "$numeric" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf 'version must be MAJOR.MINOR.PATCH with an optional suffix, got %s\n' "$version" >&2
  exit 1
fi

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd -P)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

wails_version="$(GOWORK=off GOFLAGS= go list -modfile="$root/go.mod" -m -f '{{.Version}}' github.com/wailsapp/wails/v3)"
GOWORK=off GOFLAGS= GOOS= GOARCH= go run "github.com/wailsapp/wails/v3/cmd/wails3@$wails_version" \
  generate webview2bootstrapper -dir "$work" >&2

# A native Windows makensis does not understand MSYS paths.
native() { if command -v cygpath >/dev/null; then cygpath -w "$1"; else printf '%s' "$1"; fi; }

mkdir -p "$out_dir"
out="$(cd -- "$out_dir" && pwd -P)/Omniview_${version}_windows_amd64_setup.exe"
"${MAKENSIS:-makensis}" -WX -V2 \
  "-DOMNIVIEW_EXE=$(native "$(cd -- "$(dirname -- "$exe")" && pwd -P)/$(basename -- "$exe")")" \
  "-DOMNIVIEW_NAME=$name" \
  "-DOMNIVIEW_VERSION=$version" \
  "-DOMNIVIEW_FILE_VERSION=$numeric.0" \
  "-DWEBVIEW2_BOOTSTRAPPER=$(native "$work/MicrosoftEdgeWebview2Setup.exe")" \
  "-DOUTFILE=$(native "$out")" \
  "$(native "$root/build/windows/installer/project.nsi")" >&2
printf '%s\n' "$out"
