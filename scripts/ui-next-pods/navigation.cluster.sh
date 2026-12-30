#!/usr/bin/env bash
# A cluster of a real size for the navigation check, and nothing in it that moves: an API server with an audit log, no kubelet and no controllers, holding the objects of navigation.profile.mjs
# (300 Pods, 60 Nodes, 60 custom resource types). Started by hand on the machine that measures; no CI job runs it.
#
#   navigation.cluster.sh start <work>   writes <work>/kubeconfig (contexts `navigation` and `flk-second`, the same cluster) and <work>/audit.log
#   navigation.cluster.sh stop  <work>
#
# It needs etcd, kube-apiserver and kubectl in KUBEBUILDER_ASSETS or on the PATH: KUBEBUILDER_ASSETS="$(setup-envtest use -p path)" (sigs.k8s.io/controller-runtime/tools/setup-envtest).
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
[[ -z "${KUBEBUILDER_ASSETS:-}" ]] || PATH="$KUBEBUILDER_ASSETS:$PATH"
etcd_port="${OMNIVIEW_CHECK_ETCD_PORT:-23790}"
api_port="${OMNIVIEW_CHECK_API_PORT:-26443}"

stop() {
  local name pid
  for name in api etcd; do
    [[ -f "$1/$name.pid" ]] || continue
    pid="$(cat "$1/$name.pid")"
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 1 50); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.2
    done
    rm -f "$1/$name.pid"
  done
}

start() {
  mkdir -p "$1"
  cd "$1"
  [[ ! -f api.pid ]] || { echo "$1 has a cluster already: stop it first" >&2; exit 1; }
  rm -rf etcd audit.log
  mkdir -p certs
  openssl genrsa -out certs/sa.key 2048 2>/dev/null
  # A token for a server that listens on loopback and holds nothing but the profile.
  echo 'navigation-local,admin,1,system:masters' >tokens.csv
  cat >audit.yaml <<'YAML'
apiVersion: audit.k8s.io/v1
kind: Policy
omitStages: [RequestReceived]
rules:
  - {level: Metadata, users: [admin]}
  - {level: None}
YAML
  etcd --data-dir etcd --listen-client-urls "http://127.0.0.1:$etcd_port" --advertise-client-urls "http://127.0.0.1:$etcd_port" --listen-peer-urls http://127.0.0.1:0 >etcd.log 2>&1 &
  echo $! >etcd.pid
  kube-apiserver --etcd-servers="http://127.0.0.1:$etcd_port" --bind-address=127.0.0.1 --secure-port="$api_port" --cert-dir=certs --token-auth-file=tokens.csv --authorization-mode=RBAC \
    --service-account-key-file=certs/sa.key --service-account-signing-key-file=certs/sa.key --service-account-issuer=https://kubernetes.default.svc --service-cluster-ip-range=10.96.0.0/16 \
    --allow-privileged=true --disable-admission-plugins=ServiceAccount,TaintNodesByCondition --audit-policy-file=audit.yaml --audit-log-path=audit.log >api.log 2>&1 &
  echo $! >api.pid
  cat >kubeconfig <<YAML
apiVersion: v1
kind: Config
clusters: [{name: navigation, cluster: {server: "https://127.0.0.1:$api_port", insecure-skip-tls-verify: true}}]
users: [{name: admin, user: {token: navigation-local}}]
contexts: [{name: navigation, context: {cluster: navigation, user: admin}}, {name: flk-second, context: {cluster: navigation, user: admin}}]
current-context: navigation
YAML
  export KUBECONFIG="$PWD/kubeconfig"
  for _ in $(seq 1 120); do
    kubectl get --raw /readyz >/dev/null 2>&1 && break
    kill -0 "$(cat api.pid)" 2>/dev/null || { tail -n 20 api.log >&2; exit 1; }
    sleep 0.5
  done
  # The Namespaces and the types first: what follows needs them. The status of an object is a resource of its own.
  node "$here/navigation.profile.mjs" first | kubectl apply --server-side -f - >/dev/null
  node "$here/navigation.profile.mjs" objects | kubectl apply --server-side -f - >/dev/null
  node "$here/navigation.profile.mjs" status | kubectl apply --server-side --subresource=status --force-conflicts -f - >/dev/null
  echo "$(kubectl get pods -A --no-headers | wc -l | tr -d ' ') Pods, $(kubectl get nodes --no-headers | wc -l | tr -d ' ') Nodes, $(kubectl get crd --no-headers | wc -l | tr -d ' ') types: $KUBECONFIG"
}

case "${1:-}" in
  start | stop) [[ $# -eq 2 ]] || { echo "usage: navigation.cluster.sh start|stop <work>" >&2; exit 2; }; "$1" "$2" ;;
  *) echo "usage: navigation.cluster.sh start|stop <work>" >&2; exit 2 ;;
esac
