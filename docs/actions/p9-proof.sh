#!/usr/bin/env bash
# Hand-run proof of the host catalog phase (P9). See p9-proof.md for what each step proves.
#
# This script was written and syntax-checked (bash -n). It was NOT run against a real cluster,
# a real agent or a real pair of plugins when it was written. Do not read its existence as a result.
#
# THIS SCRIPT IS NOT READ-ONLY. It writes, and only this:
#   - a kind cluster named rm-p9-<pid> (kind makes Docker containers named after it) and its own
#     kubeconfig file, $OUT/kubeconfig. Your default kubeconfig and your current context are never
#     read or changed: every kubectl and kind call below names this file and this context.
#   - inside that cluster: the namespace p9-proof and two Deployments, widgets and gadgets. The app
#     then scales widgets to 3, cordons and uncordons the cluster's one node, and deletes gadgets;
#     the script cordons nothing itself except to undo the cordon with kubectl uncordon.
#   - $OUT/results.txt, the lines that record each step.
#   On exit it deletes the cluster it made, by that exact name, and nothing else. It never stops,
#   kills or prunes any other container. Steps 4 to 7 ask you to change your own running app and
#   throwaway plugins; the script writes nothing for them.
#
#   HOST_DIR   the omniview checkout          (default: the checkout this script is in)
#   SDK_DIR    the plugin-sdk checkout        (default: unset, step 1 skips it)
#   K8S_DIR    the kubernetes plugin checkout (default: unset, step 1 skips it)
#   OUT        where the files go             (default: a new directory under $TMPDIR)
#
# Usage: p9-proof.sh [step ...]     steps: 1 2 3 4 5 6 7 8 (default: 1 to 7; step 8 is not built)

set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
HOST_DIR=${HOST_DIR:-$(cd "$here/../.." && pwd)}
OUT=${OUT:-$(mktemp -d "${TMPDIR:-/tmp}/p9-proof.XXXXXX")}
results="$OUT/results.txt"
cluster="rm-p9-$$"
context="kind-$cluster"
kubeconfig="$OUT/kubeconfig"
namespace="p9-proof"
cluster_made=""
confirmed=""
: >"$results"

cleanup() {
  # Delete only the cluster this run made, by its exact name.
  if [ -n "$cluster_made" ]; then
    kind delete cluster --name "$cluster" --kubeconfig "$kubeconfig" || echo "could not delete cluster $cluster: delete it by that name" >&2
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

k() { kubectl --kubeconfig "$kubeconfig" --context "$context" "$@"; }

# Nothing is written until the person has read the list above and typed yes.
confirm_writes() {
  [ -z "$confirmed" ] || return 0
  echo "This script is not read-only. It will create the kind cluster $cluster, the file $kubeconfig,"
  echo "the namespace $namespace with Deployments widgets and gadgets, and will delete that cluster on exit."
  echo "It will not read or change your default kubeconfig or any other cluster or container."
  read -r -p "Type yes to allow that: " answer
  [ "$answer" = yes ] || { echo "not confirmed" >&2; exit 2; }
  confirmed=1
}

# A disposable target, made by this script: a throwaway cluster, its own kubeconfig, a named namespace and Deployments.
ensure_cluster() {
  confirm_writes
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

# Before any step that writes, the person confirms that the app is connected to this cluster and no other.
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
# Returns 0 for hits, 1 for none, 2 when the search could not run: a failed search is not "no hit".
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
    record 1b info "sdk search exit $rc (0 hits, 1 none, 2 failed to run)"
  fi
  if [ -n "${K8S_DIR:-}" ]; then
    rc=0
    echo "kubernetes (origin/feature/ui-next):"
    locate "$K8S_DIR" 1-3 origin/feature/ui-next || rc=$?
    record 1c info "kubernetes search exit $rc (0 hits, 1 none, 2 failed to run)"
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
  if k --namespace "$namespace" get deployment gadgets >/dev/null 2>&1; then
    record 2b fail "gadgets still exists after the confirmed delete"
  else
    record 2b pass "gadgets is gone"
  fi
  ask 2c "Open the History tab of the Deployments page or the Graph page's Actions view. Is the delete listed, with the action id omniview/resource.delete.v1?"
}

replicas_of() { k --namespace "$namespace" get deployment widgets -o 'jsonpath={.spec.replicas}'; }

step3() {
  echo "Step 3: scale with a preview, then cordon. Both are writes with no confirmation of their own."
  require_context
  local before after_preview after_run
  before=$(replicas_of)
  if [ "$before" != 2 ]; then record 3a fail "widgets starts at $before replicas, not 2"; return 0; fi
  echo "widgets replicas before: $before"
  ask 3b "Open the Scale action of the widgets Deployment (parameters dialog). Enter 3 replicas. Press Preview. Do NOT press Continue yet. Does the preview show replicas going from 2 to 3?"
  after_preview=$(replicas_of)
  if [ "$after_preview" = 2 ]; then
    record 3c pass "the cluster is unchanged after the preview, which showed the change: $after_preview replicas"
  else
    record 3c fail "the preview changed the cluster: $after_preview replicas"
  fi
  ask 3d "Press Continue. Scale has no confirmation of its own, so it runs at once. Does Activity show the run as succeeded?"
  after_run=$(replicas_of)
  if [ "$after_run" = 3 ]; then
    record 3e pass "the run set widgets to $after_run replicas"
  else
    record 3e fail "after Continue widgets has $after_run replicas, not 3"
  fi
  ask 3f "Cordon the cluster's node from its row menu. Cordon is a write with no declared confirmation: expect NO confirmation window and NO dependents count, and an Activity record. Did it run at once?"
  if [ "$(k get nodes -o 'jsonpath={.items[0].spec.unschedulable}')" = true ]; then
    record 3g pass "the node is cordoned"
  else
    record 3g fail "the node is not cordoned"
  fi
  k uncordon "$(k get nodes -o 'jsonpath={.items[0].metadata.name}')"
}

step4() {
  ask 4 "Link one plugin for development from a checkout first: the development tools (omniview_dev_*) are listed only while a plugin is linked. Enable the MCP relay and the plugin's switch. Start an MCP client against the relay and list its tools. Are the development and graph tools there? Then ask for a connection action that no plugin opted in: it must be absent from the list, and a call by its name must answer exactly as a name that never existed (unknown tool). Compare the two answers."
}

step5() {
  ask 5 "Throwaway plugin, kept out of the tree, with three connection actions: (a) Presentation.Agent explicitly true, (b) Agent unset, (c) Agent explicitly true and ConnectionOwner set to a second running plugin. Prerequisites for (c), all of them: the owner's manifest exports the connection and the borrower's requires it; the person has shared the connection; the borrower negotiates prepared dispatch (an action of a plugin that does not is not listed); the connection is exposed to agents for the borrowing plugin; and Settings, AI Tools holds an explicit allow for it under its owner (an inherited setting is not an allowance, and the owner's block wins). The relay is on and the plugin's switch is on. Expect: (a) is listed and runs after consent (every call is asked); (b) is not listed; (c) is listed, the call runs on the owner's connection, and after you stop the owner the next call is refused with the delegation's words. Record the plugin RPC count of one warm call of (c) (target: one) in the note."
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
  case "$s" in 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8) "step$s" ;; *) echo "unknown step $s" >&2; exit 2 ;; esac
done

echo
echo "Results are in $results:"
cat "$results"
