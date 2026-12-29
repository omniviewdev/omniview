#!/usr/bin/env bash
# The Go tests behind a build tag that no other step runs, at night. The packages are read from the test files, so a new tagged
# test is run without naming it here; a tag that no line names is reported and fails.
set -uo pipefail
cd "$(dirname "$0")/../.."
modfile="$(task --silent host:prepare)" || exit 1
tagged() { git grep -l -P "^//go:build.*(?<![!_a-z0-9])($1)(?![_a-z0-9])" -- '*_test.go' | xargs -n1 dirname | sort -u | sed 's|^|./|'; }
status=0
run() { # tags, packages
  echo "::group::go test -tags $1"
  # shellcheck disable=SC2086
  GOWORK=off GOFLAGS= go test -count=1 -tags "$1" -modfile="$modfile" $2 || status=1
  echo "::endgroup::"
}
run server ". ./backend/host ./internal/ownservers ./backend/pkg/opener $(tagged server)"
run devcontrol "$(tagged devcontrol)"
# The root, the composition (backend/host, once files of the root), the credential wiring and the updater have no test file that names the production tag, and the root none that names server either
# (it has code that only those builds run), so their tests are named here; internal/ownservers and the opener branch on version.ServerBuild in
# their tests with no build tag. go test runs a package named twice once.
run production ". ./backend/host ./backend/pkg/credentials ./backend/pkg/update $(tagged production)"

# A new tag, or a new OMNIVIEW_TEST_* switch, that nothing here or in a workflow names would be forgotten like these were.
# Left to a person: the measuring harnesses (wkperf, latencycapture, fieldproof), race and the platforms.
known='server|devcontrol|production|wkperf|latencycapture|fieldproof|race|mcp|darwin|linux|windows|unix|ios|android|cgo|purego|gtk3|private_mac_apis'
unknown="$(git grep -h '^//go:build' -- '*_test.go' | cut -d' ' -f2- | grep -oE '[A-Za-z_][A-Za-z0-9_]*' | sort -u | grep -vxE "$known")"
# A switch is a variable whose absence skips a test: the line that reads it is followed by the Skip.
for gate in $(git grep -h -A1 -E 'Getenv\([^)]*\) (!=|==) ' -- '*_test.go' | grep -B1 'Skip' | grep -oE 'Getenv\([^)]*\)' | sed -E 's/Getenv\(|\)|"//g' | sort -u); do
  case $gate in OMNIVIEW_*) ;; *) gate="$(git grep -h -oE "$gate *= *\"OMNIVIEW_[A-Z_]+\"" -- '*_test.go' | grep -oE 'OMNIVIEW_[A-Z_]+')" ;; esac
  case $gate in OMNIVIEW_*TEST*) grep -rqF "$gate" .github || unknown="$unknown $gate" ;; esac
done
if [ -n "${unknown// /}" ]; then
  echo "::error::no workflow runs what is behind:" $unknown
  status=1
fi
exit $status
