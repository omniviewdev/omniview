#!/usr/bin/env bash
# Hand-run proof of the host catalog phase (P9). See p9-proof.md for what each step proves.
#
# This script was written and syntax-checked (bash -n). It was NOT run against a real cluster,
# a real agent or a real pair of plugins when it was written. Do not read its existence as a result.
#
# It does the parts that a script can do (the search in step 1, a throwaway kind cluster and the
# replica counts of step 3) and asks the person to do the rest in the running app, then records
# what the person says. It never starts, stops or deletes a container that it did not start: the
# only cluster it deletes is the one it created, by the exact name it made.
#
#   HOST_DIR   the omniview checkout        (default: the checkout this script is in)
#   SDK_DIR    the plugin-sdk checkout      (default: unset, step 1 skips it)
#   K8S_DIR    the kubernetes plugin checkout (default: unset, step 1 skips it)
#   OUT        where the result lines go    (default: a new directory under $TMPDIR)
#
# Usage: p9-proof.sh [step ...]     steps: 1 2 3 4 5 6 7 8 (default: 1 to 7; step 8 waits for linked handles)

set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
HOST_DIR=${HOST_DIR:-$(cd "$here/../.." && pwd)}
OUT=${OUT:-$(mktemp -d "${TMPDIR:-/tmp}/p9-proof.XXXXXX")}
results="$OUT/results.txt"
cluster="rm-p9-$$"
cluster_made=""
: >"$results"

cleanup() {
  # Delete only the cluster this run made, by its exact name.
  if [ -n "$cluster_made" ]; then
    kind delete cluster --name "$cluster" || echo "could not delete cluster $cluster: delete it by that name" >&2
  fi
}
trap cleanup EXIT

record() { # record <step> <pass|fail|skip> <note>
  printf 'step %s: %s: %s\n' "$1" "$2" "$3" | tee -a "$results"
}

ask() { # ask <step> <what to do>
  printf '\nStep %s\n%s\n' "$1" "$2"
  local answer note
  read -r -p "Result (pass, fail or skip): " answer
  read -r -p "Note (what you saw, in one line): " note
  case "$answer" in pass | fail | skip) ;; *) answer=fail; note="unrecognised answer; $note" ;; esac
  record "$1" "$answer" "$note"
}

# The retired host prefix is written in two parts so that this file is not a hit of its own search.
retired_prefix() { printf '%s%s' '@' 'host/'; }

search_checkout() { # search_checkout <label> <dir> <ref>
  local label=$1 dir=$2 ref=$3 hits
  hits=$(git -C "$dir" grep -nP "(?<![A-Za-z0-9])$(retired_prefix)" "$ref" || true)
  if [ -z "$hits" ]; then
    echo "$label: no hit"
  else
    echo "$label: hits"
    echo "$hits"
  fi
}

step1() {
  echo "Step 1: the retired prefix is in no code, test or fixture, and the delete is listed from the host catalog."
  local host_hits
  # A search that cannot run must not read as a search that found nothing.
  git -C "$HOST_DIR" grep -qP '^# Actions$' -- docs/actions/README.md || { echo "git grep -P is not available" >&2; exit 2; }
  host_hits=$(git -C "$HOST_DIR" grep -nP "(?<![A-Za-z0-9])$(retired_prefix)" || true)
  echo "host hits:"
  echo "${host_hits:-none}"
  if [ "$host_hits" = "" ] || [ "$(printf '%s\n' "$host_hits" | wc -l | tr -d ' ')" != 1 ] || ! printf '%s' "$host_hits" | grep -q '^docs/actions/MIGRATING.md:'; then
    record 1a fail "the host search must print exactly the one row of docs/actions/MIGRATING.md"
  else
    record 1a pass "the host holds the retired prefix only in the rename row of docs/actions/MIGRATING.md"
  fi
  [ -z "${SDK_DIR:-}" ] || search_checkout sdk "$SDK_DIR" origin/main
  [ -z "${K8S_DIR:-}" ] || search_checkout kubernetes "$K8S_DIR" origin/feature/ui-next
  ask 1b "Open a Deployments list in the running app and open a row menu. Is Delete listed? It is read from the host catalog."
}

step2() {
  ask 2 "Delete a Deployment. The review lists its owned ReplicaSets (exact list). The confirmation shows the count by type of what depends on it. Confirm. Then open History's action runs: is the run listed under omniview/resource.delete.v1? Does the consent window's header name the Deployment?"
}

step3() {
  echo "Step 3: cordon, preview and scale on a throwaway cluster named $cluster."
  command -v kind >/dev/null && command -v kubectl >/dev/null || { record 3 skip "kind or kubectl is not installed"; return; }
  kind create cluster --name "$cluster"
  cluster_made=1
  kubectl --context "kind-$cluster" create deployment widgets --image=registry.k8s.io/pause:3.9 --replicas=2
  kubectl --context "kind-$cluster" rollout status deployment/widgets
  local before after_preview
  before=$(kubectl --context "kind-$cluster" get deployment widgets -o jsonpath='{.spec.replicas}')
  echo "replicas before: $before"
  echo "Connect the app to context kind-$cluster."
  ask 3a "Cordon a Node (a write). Does the confirmation show the count of what runs on it?"
  echo "Open the parameters dialog of Scale on the widgets Deployment. Press Preview. Do NOT press Run yet."
  read -r -p "Press Enter when the preview is on screen: " _
  after_preview=$(kubectl --context "kind-$cluster" get deployment widgets -o jsonpath='{.spec.replicas}')
  echo "replicas after preview: $after_preview"
  if [ "$before" = "$after_preview" ]; then
    record 3b pass "the cluster is unchanged by a preview ($before replicas)"
  else
    record 3b fail "a preview changed the cluster: $before before, $after_preview after"
  fi
  ask 3c "Does the preview show the replica change? Now press Run and confirm."
  echo "replicas after run: $(kubectl --context "kind-$cluster" get deployment widgets -o jsonpath='{.spec.replicas}')"
}

step4() {
  ask 4 "Start an MCP client against the relay and list its tools. Are the development and graph tools there? Ask for a connection action that no plugin opted in: it must be absent from the list, and a call by its name must answer exactly as a name that never existed (unknown tool). Compare the two answers."
}

step5() {
  ask 5 "With the throwaway plugin kept out of the tree: it declares (a) a connection action with Presentation.Agent true, (b) one with Agent unset, (c) one with ConnectionOwner set to a second running plugin that exports its connections. Expect: (a) is listed and runs after consent; (b) is not listed; (c) is listed, the call runs on the owner's connection, and after you stop the owner the next call is refused with the delegation's words. Record the plugin RPC count of one warm call of (c) (target: one) in the note."
}

step6() {
  ask 6 "With the throwaway plugin, declare Availability.Provider on an action. Open its menu: exactly one access call. Make the plugin answer denied: the item is greyed with the plugin's reason, quoted and attributed. Run it anyway from the menu: the hub asks the plugin again and refuses before any question."
}

step7() {
  ask 7 "From a throwaway plugin page call runAction on one of its own catalog actions, and on another plugin's id. Expect outcome ok, and outcome denied."
}

step8() {
  record 8 skip "an extension item with a handle target is not built: it waits for plugin pages to receive handles"
}

steps=("$@")
[ "${#steps[@]}" -gt 0 ] || steps=(1 2 3 4 5 6 7)
for s in "${steps[@]}"; do
  case "$s" in 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8) "step$s" ;; *) echo "unknown step $s" >&2; exit 2 ;; esac
done

echo
echo "Results are in $results:"
cat "$results"
