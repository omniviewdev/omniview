#!/usr/bin/env bash
# The hand-run of G5b PR 11b: what an Ingress of a real EKS cluster should link to in the AWS account, read from the cluster and the account
# themselves, so that a person can compare it with what the Relationships section shows. Steps, expected observations and the form to fill in
# are in docs/graph/HAND-RUN-LINKS.md; this script does the part that needs no window.
#
# It changes nothing. It runs read-only verbs and no others (`ro` refuses the rest, and refuses to read a Secret), it takes everything from its flags
# and from the environment the AWS CLI and kubectl already read, and it never prints a credential, a token, a kubeconfig or a body of a Secret. The
# account number is printed as its last four digits. It does not store anything unless you name --out, and then only what it printed.
#
# Needs: bash, jq, kubectl, aws (version 2). Run `docs/graph/hand-run-links.sh --help`.

set -euo pipefail

usage() {
  cat <<'EOF'
Usage: hand-run-links.sh --region REGION [options]

Reads an Ingress from the cluster and what it names from the AWS account, and prints the links that the Relationships section of that Ingress
should show, then the steps to take in the window. Read-only.

Options (each also has the environment variable named after it):
  --region REGION       AWS region of the cluster            (OV_RUN_REGION, or AWS_REGION)        required
  --profile NAME        AWS CLI profile                      (OV_RUN_PROFILE, or AWS_PROFILE)      default: the CLI's own choice
  --context NAME        kubectl context                      (OV_RUN_CONTEXT)                      default: the current context
  --namespace NAME      namespace of the Ingress             (OV_RUN_NAMESPACE)                    default: shop (the shape of estate-eks-small)
  --ingress NAME        name of the Ingress                  (OV_RUN_INGRESS)                      default: web (the shape of estate-eks-small)
  --out FILE            also write what is printed to FILE   (OV_RUN_OUT)                          nothing is written without it
  --print-commands      print every command it would run, and run none
  -h, --help            this text

Credentials are never taken as flags: the AWS CLI reads its own (profile, environment, SSO) and kubectl reads its kubeconfig. Use a read-only role.
EOF
}

region="${OV_RUN_REGION:-${AWS_REGION:-}}"
profile="${OV_RUN_PROFILE:-${AWS_PROFILE:-}}"
context="${OV_RUN_CONTEXT:-}"
namespace="${OV_RUN_NAMESPACE:-shop}"
ingress="${OV_RUN_INGRESS:-web}"
out="${OV_RUN_OUT:-}"
dry=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --region) region="${2:?--region needs a value}"; shift 2 ;;
    --profile) profile="${2:?--profile needs a value}"; shift 2 ;;
    --context) context="${2:?--context needs a value}"; shift 2 ;;
    --namespace) namespace="${2:?--namespace needs a value}"; shift 2 ;;
    --ingress) ingress="${2:?--ingress needs a value}"; shift 2 ;;
    --out) out="${2:?--out needs a value}"; shift 2 ;;
    --print-commands) dry=1; shift ;;
    -h | --help) usage; exit 0 ;;
    *) printf 'Unknown option: %s\n\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ -z "$region" ]; then
  printf 'Say the region: --region REGION (or OV_RUN_REGION).\n\n' >&2
  usage >&2
  exit 2
fi

if [ -n "$out" ]; then
  : >"$out"
  exec > >(tee -a "$out") 2>&1
fi

# ---------------------------------------------------------------------------------------------------------------------------------------------
# The only way a command is run: a read-only verb of kubectl or of the AWS CLI, and nothing else.

refuse() {
  printf 'REFUSED (not a read-only verb): %s\n' "$*" >&2
  exit 3
}

# ro COMMAND...   kubectl get RESOURCE ... | kubectl config current-context | aws SERVICE describe-*|list-*|get-caller-identity ...
ro() {
  case "$1" in
    kubectl)
      case "${2:-}" in
        get)
          # A Secret is never read, whichever way it is named, and neither is an arbitrary path of the API server.
          for word in "$@"; do
            case "$word" in
              *[Ss]ecret* | --raw*) refuse "$@" ;;
            esac
          done
          ;;
        config) [ "${3:-}" = current-context ] || refuse "$@" ;;
        *) refuse "$@" ;;
      esac
      ;;
    aws)
      case "${3:-}" in
        describe-* | list-* | get-caller-identity) ;;
        *) refuse "$@" ;;
      esac
      ;;
    *) refuse "$@" ;;
  esac

  # The command is said on the error stream, so that what a call answers stays the answer.
  {
    printf '$'
    printf ' %q' "$@"
    printf '\n'
  } >&2
  if [ "$dry" -eq 1 ]; then
    return 0
  fi

  "$@"
}

kube=()
if [ -n "$context" ]; then
  kube=(--context "$context")
fi

awsopts=(--region "$region" --output text)
if [ -n "$profile" ]; then
  awsopts+=(--profile "$profile")
fi

# in REGION: the same options for another region (an ACM certificate lives in the region of its own ARN).
aws_in() {
  local where="$1"
  shift
  local opts=(--region "$where" --output text)
  if [ -n "$profile" ]; then
    opts+=(--profile "$profile")
  fi

  ro aws "$@" "${opts[@]}"
}

step() {
  printf '\n== %s\n' "$*"
}

seen() {
  printf '   SEEN:   %s\n' "$*"
}

expect() {
  printf '   EXPECT: %s\n' "$*"
}

note() {
  printf '   NOTE:   %s\n' "$*"
}

for tool in jq kubectl aws; do
  command -v "$tool" >/dev/null 2>&1 || {
    printf 'Needs %s on the PATH.\n' "$tool" >&2
    exit 2
  }
done

printf 'Hand-run of the links of an Ingress (G5b PR 11b). Read-only. %s\n' "$(if [ "$dry" -eq 1 ]; then echo '(--print-commands: nothing is run)'; fi)"
printf 'Ingress %s/%s, region %s%s%s\n' "$namespace" "$ingress" "$region" "$(if [ -n "$profile" ]; then printf ', profile %s' "$profile"; fi)" "$(if [ -n "$context" ]; then printf ', context %s' "$context"; fi)"

# ---------------------------------------------------------------------------------------------------------------------------------------------
step 'R1. Who the CLI is, and the cluster'

if [ "$dry" -eq 1 ]; then
  ro aws sts get-caller-identity --query Account "${awsopts[@]}"
  ro kubectl config current-context
else
  account="$(ro aws sts get-caller-identity --query Account "${awsopts[@]}" | tail -n 1)"
  seen "account ending ...${account: -4}"
  active="$(ro kubectl config current-context | tail -n 1)"
  seen "kubectl context ${context:-$active}"
fi

# ---------------------------------------------------------------------------------------------------------------------------------------------
step "R2. The Ingress $namespace/$ingress"

if [ "$dry" -eq 1 ]; then
  ro kubectl get ingress "$ingress" -n "$namespace" "${kube[@]+"${kube[@]}"}" -o json
  note 'with --print-commands nothing is read: the steps R3 and R4 name what each read would be for.'
  hosts=''
  groups=''
  certs=''
  group_name=''
else
  body="$(ro kubectl get ingress "$ingress" -n "$namespace" "${kube[@]+"${kube[@]}"}" -o json)"
  trim='split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(length > 0)) | .[]'
  hosts="$(printf '%s' "$body" | jq -r '.status.loadBalancer.ingress[]?.hostname // empty')"
  groups="$(printf '%s' "$body" | jq -r '(.metadata.annotations["alb.ingress.kubernetes.io/security-groups"] // "") | '"$trim")"
  certs="$(printf '%s' "$body" | jq -r '(.metadata.annotations["alb.ingress.kubernetes.io/certificate-arn"] // "") | '"$trim")"
  group_name="$(printf '%s' "$body" | jq -r '.metadata.annotations["alb.ingress.kubernetes.io/group.name"] // empty')"

  seen "load balancer host names in status: $(printf '%s' "$hosts" | grep -c . || true)"
  seen "security group entries in the annotation: $(printf '%s' "$groups" | grep -c . || true)"
  seen "certificate ARNs in the annotation: $(printf '%s' "$certs" | grep -c . || true)"
  if [ -n "$group_name" ]; then
    seen "IngressGroup: $group_name (other Ingresses of the group share the load balancer)"
  fi
fi

# ---------------------------------------------------------------------------------------------------------------------------------------------
step 'R3. Do the load balancer and the security groups exist in the account'

expected=0
unresolved=0

if [ "$dry" -eq 1 ]; then
  ro aws elbv2 describe-load-balancers --query "LoadBalancers[].[LoadBalancerArn,DNSName]" "${awsopts[@]}"
  ro aws ec2 describe-security-groups --group-ids sg-EXAMPLE --query "SecurityGroups[].GroupId" "${awsopts[@]}"
else
  while IFS= read -r host; do
    [ -n "$host" ] || continue
    case "$host" in
      *[!A-Za-z0-9.-]*)
        seen 'a host name of the status holds a character that no host name has: skipped'
        continue
        ;;
    esac
    arn="$(ro aws elbv2 describe-load-balancers --query "LoadBalancers[?DNSName=='$host'].LoadBalancerArn | [0]" "${awsopts[@]}" 2>/dev/null | tail -n 1 || true)"
    if [ -n "$arn" ] && [ "$arn" != "None" ]; then
      seen "a load balancer holds that host name (kind of key: aws.elb.dns)"
      expected=$((expected + 1))
    else
      seen "no application or network load balancer holds the host name $host in $region"
      note 'a Classic ELB, a load balancer of another account or region, or one not listed yet: no row for it, and it is counted under "Points elsewhere".'
      unresolved=$((unresolved + 1))
    fi
  done <<EOF
$hosts
EOF

  while IFS= read -r group; do
    [ -n "$group" ] || continue
    case "$group" in
      sg-*)
        found="$(ro aws ec2 describe-security-groups --group-ids "$group" --query 'SecurityGroups[0].GroupId' "${awsopts[@]}" 2>/dev/null | tail -n 1 || true)"
        if [ "$found" = "$group" ]; then
          seen "security group $group exists (kind of key: aws.vpc.id)"
          expected=$((expected + 1))
        else
          seen "security group $group is not in $region of this account"
          unresolved=$((unresolved + 1))
        fi
        ;;
      *)
        seen "the annotation names a group by NAME ($group), which is no key"
        note 'a name is never a key: it is counted under "Points elsewhere" and gets no row.'
        unresolved=$((unresolved + 1))
        ;;
    esac
  done <<EOF
$groups
EOF
fi

# ---------------------------------------------------------------------------------------------------------------------------------------------
step 'R4. Do the certificates exist (each in the region of its own ARN)'

if [ "$dry" -eq 1 ]; then
  ro aws acm describe-certificate --certificate-arn arn:aws:acm:REGION:ACCOUNT:certificate/ID --query Certificate.Status --region "$region" --output text
else
  while IFS= read -r cert; do
    [ -n "$cert" ] || continue
    cert_region="$(printf '%s' "$cert" | cut -d: -f4)"
    case "$cert_region" in
      *[!a-z0-9-]*)
        seen 'a certificate ARN of the annotation is not an ARN: skipped'
        continue
        ;;
    esac
    status="$(aws_in "${cert_region:-$region}" acm describe-certificate --certificate-arn "$cert" --query Certificate.Status 2>/dev/null | tail -n 1 || true)"
    if [ -n "$status" ] && [ "$status" != "None" ]; then
      seen "a certificate exists, status $status (kind of key: aws.arn)"
      expected=$((expected + 1))
    else
      seen "a certificate of the annotation cannot be read in ${cert_region:-$region}"
      unresolved=$((unresolved + 1))
    fi
  done <<EOF
$certs
EOF
fi

# ---------------------------------------------------------------------------------------------------------------------------------------------
step 'R5. With no security group annotation: the groups of the load balancer, one step on'

if [ "$dry" -eq 1 ]; then
  ro aws elbv2 describe-load-balancers --query "LoadBalancers[?DNSName=='HOST'].SecurityGroups[]" "${awsopts[@]}"
else
  if [ -z "$groups" ]; then
    while IFS= read -r host; do
      [ -n "$host" ] || continue
      case "$host" in *[!A-Za-z0-9.-]*) continue ;; esac
      listed="$(ro aws elbv2 describe-load-balancers --query "LoadBalancers[?DNSName=='$host'].SecurityGroups[]" "${awsopts[@]}" 2>/dev/null | tail -n 1 || true)"
      if [ -n "$listed" ] && [ "$listed" != "None" ]; then
        seen "the load balancer holds $(printf '%s' "$listed" | wc -w | tr -d ' ') security group(s)"
        expect 'they are on the LOAD BALANCER'"'"'s Relationships section (one step on), and not on the Ingress'"'"'s'
      fi
    done <<EOF
$hosts
EOF
  else
    note 'the Ingress names its groups: nothing to read one step on.'
  fi
fi

# ---------------------------------------------------------------------------------------------------------------------------------------------
step 'What the Relationships section of the Ingress should show, from what was read'

if [ "$dry" -eq 1 ]; then
  note 'run without --print-commands to have this worked out.'
else
  expect "$expected row(s) of the other plugin, one for each load balancer, security group and certificate that exists: each marked with its key kind, none Probable"
  expect "$unresolved reference(s) that match nothing: counted under \"Points elsewhere\" at most, never named, no row"
  note 'these are counts and kinds; the window shows names, and this script prints none of them.'
fi

cat <<'EOF'

== The steps in the window (docs/graph/HAND-RUN-LINKS.md, S1 to S15)

   Open the document and take the steps in order; each has what to expect and a row of the evidence table to fill in. In short:
   S1  the build links a history provider (OMNIVIEW_HISTORY_SELF_CHECK=1 prints history-in-build=true)
   S2  both connections are recorded; connect the AWS connection and open the Ingress at once: "Links incomplete", not an empty list
   S3  the rows above, each with its key kind; none Probable
   S4  "Why linked" on each: Joined by <kind>, Reason Joined by keys, Rule, Strength Sure
   S5  a row opens under the AWS plugin and its connection
   S6  "Links as of <time>" once the AWS types are listed, and "Refresh links" once for each press
   S7  a second press at once: "Refresh available at <time>", neutral, and it goes when the next answer comes
   S8  "Points elsewhere" for the references that match nothing; nothing named
   S9  a resource the window may not read: one "Not readable" row with its kind (when your setup has one)
   S10 Settings, Probable links on resource pages: on shows "Probable as read" and marks Probable rows; off removes them at once
   S11 the AWS connection not recorded: the same rows, from the live index
   S12 a second connection to the same cluster reads the same rows
   S13 the Graph page, Links: Sure, then Sure and probable
   S14 the load balancer's own page: its groups, one step on
   S15 the owed evidence (screenshots, the version line, the self-check line)

   Nothing in these steps writes to the cluster or the account. The AWS plugin lists with its own read calls; use a read-only role.
EOF
