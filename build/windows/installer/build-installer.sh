#!/bin/bash
# Builds the per-user Windows setup from a built Omniview.exe:
#   build-installer.sh <Omniview.exe> <version> <out-dir>
# writes <out-dir>/Omniview_<version>_windows_<arch>_setup.exe and prints its path.
# <arch> is the machine the executable was built for, read from its PE header.
# Needs makensis on PATH (or MAKENSIS) and Go; the WebView2 bootstrapper comes
# from the Wails CLI version that go.mod pins.
set -euo pipefail

if [ "$#" -ne 3 ]; then
  printf 'usage: %s <Omniview.exe> <version> <out-dir>\n' "$0" >&2
  exit 2
fi
exe="$1" version="$2" out_dir="$3"
[ -f "$exe" ] || { printf 'no such executable: %s\n' "$exe" >&2; exit 1; }

pe_offset="$(od -An -tu4 -j 60 -N 4 "$exe" | tr -d ' ')"
machine="$(od -An -tx2 -j "$((pe_offset + 4))" -N 2 "$exe" | tr -d ' ')"
case "$machine" in
  8664) arch=amd64 ;;
  aa64) arch=arm64 ;;
  *) printf 'not an amd64 or arm64 Windows executable: %s (PE machine 0x%s)\n' "$exe" "$machine" >&2; exit 1 ;;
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
out="$(cd -- "$out_dir" && pwd -P)/Omniview_${version}_windows_${arch}_setup.exe"
"${MAKENSIS:-makensis}" -WX -V2 \
  "-DOMNIVIEW_EXE=$(native "$(cd -- "$(dirname -- "$exe")" && pwd -P)/$(basename -- "$exe")")" \
  "-DOMNIVIEW_ARCH=$arch" \
  "-DOMNIVIEW_VERSION=$version" \
  "-DOMNIVIEW_FILE_VERSION=$numeric.0" \
  "-DWEBVIEW2_BOOTSTRAPPER=$(native "$work/MicrosoftEdgeWebview2Setup.exe")" \
  "-DOUTFILE=$(native "$out")" \
  "$(native "$root/build/windows/installer/project.nsi")" >&2
printf '%s\n' "$out"
