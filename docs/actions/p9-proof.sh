#!/usr/bin/env bash
# Hand-run proof of the host catalog phase (P9). See p9-proof.md for what each step proves.
#
# This script was written and syntax-checked (bash -n). It was NOT run against a real cluster,
# a real agent or a real pair of plugins when it was written. Do not read its existence as a result.
#
# THIS SCRIPT IS NOT READ-ONLY. It writes, and only this:
#   - a fresh private directory (mode 700) made inside $OUT, p9-proof.XXXXXX, which holds
#     results.txt (the lines that record each step) and, for steps 1 to 3, the kubeconfig file.
#   - for steps 1 to 3: a kind cluster named rm-p9-<pid> (kind makes Docker containers named after
#     it). Its kubeconfig is the new file in that fresh directory: the script refuses a path that
#     already exists or is a symlink, and passes the file explicitly to every kind and kubectl call.
#     Your default kubeconfig and your current context are never read or changed.
#   - inside that cluster: the namespace p9-proof and two Deployments, widgets and gadgets. The app
#     then scales widgets to 3, cordons the cluster's one node and deletes gadgets; the script itself
#     only undoes the cordon, with kubectl uncordon.
#   On exit it deletes the cluster it made, by that exact name, and nothing else. It never stops,
#   kills or prunes any other container. Steps 4 to 7 ask you to change your own running app and
#   throwaway plugins; the script writes nothing for them.
#
# Two consents. The first, before the script creates or truncates any file or makes anything, lists
# what it will create and where. The second, before the app's write steps, makes you type the name
# of the cluster context that the app shows as selected.
#
#   OUT        an existing directory in which the fresh directory is made (default: $TMPDIR, or /tmp)
#   HOST_DIR   the omniview checkout          (default: the checkout this script is in)
#   SDK_DIR    the plugin-sdk checkout        (default: unset, step 1 skips it)
#   K8S_DIR    the kubernetes plugin checkout (default: unset, step 1 skips it)
#
# Usage: p9-proof.sh [step ...]     steps: 1 2 3 4 5 6 7 8 (default: 1 to 7; step 8 is not built)

set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
HOST_DIR=${HOST_DIR:-$(cd "$here/../.." && pwd)}
cluster="rm-p9-$$"
context="kind-$cluster"
namespace="p9-proof"
# Set by setup_consent, after the first consent. Nothing is written before it.
workdir=""
results=""
kubeconfig=""
cluster_made=""

cleanup() {
  # Delete only the cluster this run made, by its exact name and its own kubeconfig.
  if [ -n "$cluster_made" ]; then
    kind delete cluster --name "$cluster" --kubeconfig "$kubeconfig" || echo "could not delete cluster $cluster: delete it by that name" >&2
  fi
}
trap cleanup EXIT

record() { # record <step> <pass|fail|skip|observed> <note>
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

k() { kubectl --kubeconfig "$kubeconfig" --context "$context" "$@"; }

# guard_kubeconfig <path>: the path must be new. An existing file, or a symlink (which could lead to your default
# kubeconfig or any other file), is refused, so that kind can never write into a file that was not made for this run.
guard_kubeconfig() {
  if [ -L "$1" ] || [ -e "$1" ]; then
    echo "refusing $1: the kubeconfig path already exists or is a symlink" >&2
    return 2
  fi
}

# The first consent. Before it, no file is created or truncated and nothing is made.
setup_consent() {
  local base=${OUT:-${TMPDIR:-/tmp}} answer
  [ -d "$base" ] || { echo "$base is not an existing directory" >&2; exit 2; }
  echo "This script is not read-only. After you type yes it will create:"
  echo "  - a fresh private directory $base/p9-proof.XXXXXX (mode 700) with results.txt in it;"
  echo "  - for steps 1 to 3, in that directory a new kubeconfig file, and a kind cluster named $cluster"
  echo "    with the namespace $namespace and Deployments widgets and gadgets;"
  echo "  - and on exit it deletes that cluster by that name."
  echo "It will not read or change your default kubeconfig, any other cluster or any other container."
  read -r -p "Type yes to allow that: " answer
  [ "$answer" = yes ] || { echo "not confirmed: nothing was created" >&2; exit 2; }
  workdir=$(mktemp -d "$base/p9-proof.XXXXXX")
  chmod 700 "$workdir"
  results="$workdir/results.txt"
  kubeconfig="$workdir/kubeconfig"
  guard_kubeconfig "$kubeconfig"
  : >"$results"
  echo "files are in $workdir"
}

# A disposable target, made by this script: a throwaway cluster, its own kubeconfig, a named namespace and Deployments.
ensure_cluster() {
  [ -z "$cluster_made" ] || return 0
  if ! command -v kind >/dev/null || ! command -v kubectl >/dev/null; then
    echo "kind and kubectl are required" >&2
    exit 2
  fi
  kind create cluster --name "$cluster" --kubeconfig "$kubeconfig"
  cluster_made=1
  [ "$(k config current-context)" = "$context" ] || { echo "the context of $kubeconfig is not $context" >&2; exit 2; }
  k create namespace "$namespace"
  k --namespace "$namespace" create deployment widgets --image=registry.k8s.io/pause:3.9 --replicas=2
  k --namespace "$namespace" create deployment gadgets --image=registry.k8s.io/pause:3.9 --replicas=1
  k --namespace "$namespace" rollout status deployment/widgets
  k --namespace "$namespace" rollout status deployment/gadgets
}

# The second consent, before the app's write steps: the person confirms that the app is connected to this cluster and no other.
require_context() {
  ensure_cluster
  echo "kubeconfig file: $kubeconfig"
  echo "context:         $(k config current-context)"
  echo "server:          $(k config view --minify -o 'jsonpath={.clusters[0].cluster.server}')"
  echo "Add that kubeconfig file as a connection of the Kubernetes plugin in the app (the script edits no app setting)."
  echo "Select only that connection. Another connection must not be selected for a write."
  local typed
  read -r -p "Type the context name that the app shows as selected ($context expected): " typed
  [ "$typed" = "$context" ] || { echo "the app is not on $context: no write step runs" >&2; exit 2; }
}

# The retired host prefix is written in two parts so that this file is not a hit of its own search.
retired_prefix() { printf '%s%s' '@' 'host/'; }

# locate <dir> <fields> [ref]: print where the retired prefix is (path and line, never the line itself).
# Returns 0 for hits, 1 for none, 2 or more when the search could not run: a failed search is not "no hit".
locate() {
  local dir=$1 fields=$2 ref=${3-} out rc=0
  if [ -n "$ref" ]; then
    out=$(git -C "$dir" grep -nP "(?<![A-Za-z0-9])$(retired_prefix)" "$ref") || rc=$?
  else
    out=$(git -C "$dir" grep -nP "(?<![A-Za-z0-9])$(retired_prefix)") || rc=$?
  fi
  case "$rc" in
    0) printf '%s\n' "$out" | cut -d: -f"$fields" ;;
    1) echo "no hit" ;;
    *) echo "the search failed (git grep exit $rc): this is not a result" >&2 ;;
  esac
  return "$rc"
}

step1() {
  echo "Step 1: the retired prefix is in no code, test or fixture, and the delete is listed from the host catalog."
  local places rc=0
  git -C "$HOST_DIR" grep -qP '^# Actions$' -- docs/actions/README.md || { record 1a fail "git grep -P is not available: the search cannot run"; return 0; }
  places=$(locate "$HOST_DIR" 1,2) || rc=$?
  echo "host: $places"
  if [ "$rc" -ne 0 ] || [ "$(printf '%s\n' "$places" | wc -l | tr -d ' ')" != 1 ] || [ "${places%%:*}" != docs/actions/MIGRATING.md ]; then
    record 1a fail "the host search must find exactly one place, the rename row of docs/actions/MIGRATING.md (exit $rc)"
  else
    record 1a pass "the host holds the retired prefix only in the rename row of docs/actions/MIGRATING.md"
  fi
  if [ -n "${SDK_DIR:-}" ]; then
    rc=0
    echo "sdk (origin/main):"
    locate "$SDK_DIR" 1-3 origin/main || rc=$?
    record 1b observed "sdk search exit $rc (0 hits, 1 none, 2 or more failed to run)"
  fi
  if [ -n "${K8S_DIR:-}" ]; then
    rc=0
    echo "kubernetes (origin/feature/ui-next):"
    locate "$K8S_DIR" 1-3 origin/feature/ui-next || rc=$?
    record 1c observed "kubernetes search exit $rc (0 hits, 1 none, 2 or more failed to run)"
  fi
  require_context
  ask 1d "In the app, open the Deployments list of namespace $namespace and open a row menu. Is Delete listed? It is read from the host catalog."
}

step2() {
  echo "Step 2: delete a Deployment. The delete is destructive: it is asked, and the question carries the dependents count."
  require_context
  echo "Needs a build with the history provider and recording on for this connection and kind. Without it the confirmation says that the graph gave no count: record that as what you saw."
  echo "Wait until the Deployments list has loaded the ReplicaSet of gadgets."
  ask 2a "Delete the Deployment gadgets (namespace $namespace) from its row menu. In the confirmation window: does the header name gadgets? Is a count of dependency links by resource type shown, or the statement that the graph gave no count? Is a name or the word delete asked to be typed? Confirm."
  # Gone means: the read worked (exit 0) and found nothing. A connection or authorization error is not a deletion.
  local found rc=0
  found=$(k --namespace "$namespace" get deployment gadgets --ignore-not-found -o name) || rc=$?
  if [ "$rc" -ne 0 ]; then
    record 2b fail "the cluster could not be read (kubectl exit $rc): this is not a deletion"
  elif [ -n "$found" ]; then
    record 2b fail "gadgets still exists after the confirmed delete"
  else
    record 2b pass "the read worked and found no gadgets"
  fi
  ask 2c "Open the History tab of the Deployments page or the Graph page's Actions view. Is the delete listed, with the action id omniview/resource.delete.v1?"
}

replicas_of() { k --namespace "$namespace" get deployment widgets -o 'jsonpath={.spec.replicas}'; }

step3() {
  echo "Step 3: scale with a preview, then cordon. Both are writes with no confirmation of their own."
  require_context
  local before after_preview after_run unschedulable
  before=$(replicas_of)
  record 3a observed "widgets has $before replicas before anything is done (2 expected)"
  [ "$before" = 2 ] || { echo "widgets must start at 2 replicas: stopping step 3" >&2; return 0; }
  ask 3b "Open the Scale action of the widgets Deployment (parameters dialog). Enter 3 replicas. Press Preview. Do NOT press Continue yet. Does the preview show replicas going from 2 to 3? (Answer skip if no preview appeared.)"
  after_preview=$(replicas_of)
  record 3c observed "widgets has $after_preview replicas after the preview prompt"
  ask 3d "Press Continue. Scale has no confirmation of its own, so it runs at once. Does Activity show the run as succeeded?"
  after_run=$(replicas_of)
  record 3e observed "widgets has $after_run replicas after Continue (3 expected)"
  ask 3f "Cordon the cluster's node from its row menu. Cordon is a write with no declared confirmation: expect NO confirmation window and NO dependents count, and an Activity record. Did it run at once?"
  unschedulable=$(k get nodes -o 'jsonpath={.items[0].spec.unschedulable}')
  record 3g observed "the node's unschedulable flag after the cordon prompt: ${unschedulable:-unset}"
  k uncordon "$(k get nodes -o 'jsonpath={.items[0].metadata.name}')"
  echo "Read the 3x lines together: a preview that showed 2 to 3 (3b pass), 2 replicas after it (3c), then 3 after Continue (3e) is the proof. A failed or skipped prompt is not one."
}

step4() {
  ask 4 "Link one plugin for development from a checkout first: the development tools (omniview_dev_*) are listed only while a plugin is linked. Enable the MCP relay and the plugin's switch. Start an MCP client against the relay and list its tools. Are the development and graph tools there? Then ask for a connection action that no plugin opted in: it must be absent from the list, and a call by its name must answer exactly as a name that never existed (unknown tool). Compare the two answers."
}

step5() {
  ask 5 "Throwaway plugin, kept out of the tree, with three connection actions: (a) Presentation.Agent explicitly true, (b) Agent unset, (c) Agent explicitly true and ConnectionOwner set to a second running plugin. Prerequisites for (a) and (b): a ready connection of the throwaway plugin itself that the agent policy allows (the relay is on, the plugin's switch is on, the connection is exposed to agents); without one no connection action is offered. Prerequisites for (c), all of them and beside that own connection: the owner's manifest exports the connection and the borrower's requires it; the person has shared the connection; the borrower negotiates prepared dispatch (an action of a plugin that does not is not listed); the connection is exposed to agents for the borrowing plugin; and Settings, AI Tools holds an explicit allow for it under its owner (an inherited setting is not an allowance, and the owner's block wins). Expect: (a) is listed and runs after consent (every call is asked); (b) is not listed; (c) is listed, the call runs on the owner's connection, and after you stop the owner the next call is refused with the delegation's words. Record the plugin RPC count of one warm call of (c) (target: one) in the note."
}

step6() {
  ask 6a "Display. Throwaway plugin: declare Availability.Provider on an action (with a Reason) and make the plugin answer denied with a sentence. Open the row menu: the plugin gets one access call for up to 32 arm-declaring items. Is the item disabled, with the plugin's sentence quoted and attributed to the plugin? A disabled item cannot be run: nothing more is tested here."
  ask 6b "Run-time recheck. This needs a plugin that answers allowed to the access call at menu open and denied to the next one (for example, it reads a flag file that you flip after the menu opened). No such plugin is in the tree: the unit tests use a scripted fake provider, so mark this skip until one is built. With it: open the menu (item enabled), flip the flag, press Run. Expect the hub to ask the plugin again and refuse the run (FORBIDDEN) with the plugin's sentence quoted, before any question or record."
}

step7() {
  ask 7 "From a throwaway plugin page call runAction on one of its own catalog actions and on another plugin's id. Expect outcome ok, and outcome denied."
}

step8() {
  record 8 skip "an extension item with a handle target is not built: it waits for plugin pages to receive handles"
}

steps=("$@")
[ "${#steps[@]}" -gt 0 ] || steps=(1 2 3 4 5 6 7)
for s in "${steps[@]}"; do
  case "$s" in 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8) ;; *) echo "unknown step $s" >&2; exit 2 ;; esac
done

setup_consent
for s in "${steps[@]}"; do
  "step$s"
done

echo
echo "Results are in $results:"
cat "$results"
