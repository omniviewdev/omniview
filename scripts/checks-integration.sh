#!/usr/bin/env bash
# The hand proof of checks, problems and fixes on a kind cluster (docs/checks/DECISIONS.md, C4 and C5). CI does not run
# it. It starts no cluster and no application: start both yourself, then name the cluster's context, which has to be one
# of kind. It writes only into the namespace omniview-checks-proof of that cluster.
#
#   scripts/checks-integration.sh CONTEXT up      the paused Deployment and the workload that restarts
#   scripts/checks-integration.sh CONTEXT flap    pauses and resumes the Deployment three times, for the flapping row
#   scripts/checks-integration.sh CONTEXT state   what the cluster holds of both
#   scripts/checks-integration.sh CONTEXT down    removes the namespace
#
# In the application, with the cluster connected, after `up`. Write down what you saw of each step.
#   1. Problems lists "Deployment rollout is paused" for held, and "A container keeps stopping" for the restarting Pod.
#   2. Open the paused finding. Preview its fix: the dry run shows /spec/paused removed and "Projected to clear".
#   3. Apply it. The consent window names the change and says the same. Say yes. The run is verified as cleared.
#   4. Roll it back: the window asks again, and the finding returns.
#   5. Run `flap`. The finding says that it is flapping and stays listed between the pauses (cooldown 60 s, flapping
#      after 3 open and clear cycles in 10 minutes: decision 16 is confirmed or changed by what you see).
#   6. Search: is:flapping, check:kubernetes/deployment.paused, name:held. Snooze it, then suppress it.
#   7. Turn the check off: its rows leave. Disconnect the cluster: nothing of it reads as fixed.
set -euo pipefail

context=${1:-}
verb=${2:-}
namespace=omniview-checks-proof
here=$(cd "$(dirname "${BASH_SOURCE[0]}")/../test/integration/checks" && pwd)

usage() {
  sed -n '2,/^set -euo/{/^set -euo/!s/^# \{0,1\}//p;}' "${BASH_SOURCE[0]}" >&2
  exit 2
}

[[ $context == kind-* ]] || usage
k() { kubectl --context "$context" "$@"; }
# Anybody can give another cluster such a name: the server it points at has to be on this machine, as kind's is.
server=$(kubectl config view --minify --context "$context" -o jsonpath='{.clusters[0].cluster.server}')
[[ $server =~ ^https://(127\.0\.0\.1|localhost|\[::1\]):[0-9]+$ ]] || {
  echo "The server of $context is not on this machine: $server" >&2
  exit 2
}

case $verb in
  up)
    k create namespace "$namespace" --dry-run=client -o yaml | k apply -f -
    k -n "$namespace" apply -f "$here/paused.yaml" -f "$here/restarting.yaml"
    # A Deployment that is paused from an earlier run is resumed, or its rollout never ends.
    k -n "$namespace" patch deployment held --type=merge -p '{"spec":{"paused":false}}'
    k -n "$namespace" rollout status deployment/held --timeout=120s
    k -n "$namespace" rollout pause deployment/held
    ;;
  flap)
    # Three resumes need a paused Deployment to start from, which it is not where step 4 was left out.
    k -n "$namespace" patch deployment held --type=merge -p '{"spec":{"paused":true}}'
    sleep 15
    for _ in 1 2 3; do
      k -n "$namespace" rollout resume deployment/held
      sleep 15
      k -n "$namespace" rollout pause deployment/held
      sleep 15
    done
    ;;
  state)
    k -n "$namespace" get deployment held -o jsonpath='{.metadata.name} paused={.spec.paused}{"\n"}'
    k -n "$namespace" get pods
    ;;
  down)
    k delete namespace "$namespace" --ignore-not-found
    ;;
  *) usage ;;
esac
