# Hand-run of the links on a real cluster (G5b PR 11b)

**Status: not run.** This document is the script and the form for a run that needs a real EKS cluster, its AWS account, a build that links a history provider and a person at a window. None of that was available when it was written, so every row of the evidence table says `Not run`. Whoever runs it fills the table in and commits it with their name and the date; until then the claim "the Ingress proof holds on a real cluster" is not made.

What a person can read from the cluster and the account without a window is done by [`hand-run-links.sh`](hand-run-links.sh). Everything that is seen in the window is a numbered step below.

## What the tests already hold, and what only this run can

| Held by | What |
| --- | --- |
| `backend/pkg/graphquery/links_ingress_test.go` and the `ingressNeighbourhood*.json` goldens beside it | The Ingress proof on the Reference through both joins: the load balancer, the groups and the certificates, with the kind of key and the rule that joined each; the cold index and the polled index "as of"; a second connection to the same cluster reads the same links. |
| `ui-next/plugins/host/relationships/RelationshipsSection.ingress.test.tsx` (#1495) | What the section draws from exactly those goldens. |
| `ui-next/plugins/host/relationships/*.test.ts(x)` (#1495) | The rows, `Why linked`, the stub row, the index marks, the refresh and its refusal, the setting. |
| #1490 | The Graph page's Links toggle and its stubs, in the same words. |
| #1501 (L5 PR 5a, merged) and #1502 (L3 PR 6, open when this was written) | The hub side of the connection-to-cluster links and of the estate fixture `estate-eks-small`, through both joins, from the plugins' captured declarations. |
| **This run** | That the real plugins, listing a real account and cluster, produce those answers, and that a person reads them as the section says. Nothing in the tests can say it: the key values, the lists and the polled index are the real ones here. |

`estate-eks-small` is a replay (a recorded set of the AWS plugin's responses and a set of cluster objects), with a synthetic account and synthetic identifiers. It cannot be pointed at with credentials. "Against the estate" means: a real cluster of the same shape, with an Ingress `shop/web` that names a load balancer, security groups and certificates of the AWS account, as the fixture's Ingress does. The script's defaults (`--namespace shop --ingress web`) follow it; the real identifiers are read from your Ingress.

## Before the run

1. **A build that links a history provider**, as [`docs/development-native-toolchain.md`](../development-native-toolchain.md) ("Linking a history provider") says. Check it before anything else: `OMNIVIEW_HISTORY_SELF_CHECK=1 <the built host binary>` must print `history-in-build=true` and end. A build without one has no history and no section to look at.
2. **The plugins**: the AWS plugin `main`, which declares the keys of security groups, certificates, load balancers and listeners and records those types (G5b PR 10; L3 PRs 4 and 5; L5 PR 4), and a Kubernetes plugin build that declares the Ingress and Service keys. Write down their commits.
3. **Credentials of your own, read-only.** Use a role that can only read (the AWS managed `ReadOnlyAccess` or `ViewOnlyAccess` is enough for what the plugin lists and for this script). The script and the window both take them from where the AWS CLI and kubectl already keep them: a profile, SSO, the environment. Nothing here asks for a key, and none must be pasted into this file, a terminal log, a screenshot or a PR.
4. **A cluster and an Ingress** like the estate's: an Ingress of the AWS Load Balancer Controller whose status holds the host name of a load balancer, and that may carry `alb.ingress.kubernetes.io/security-groups` and `alb.ingress.kubernetes.io/certificate-arn`.

## What changes in the cluster or the account: nothing

The script runs the commands in the table and no others. It refuses any other verb (`ro` in the script stops with `REFUSED`), refuses to read a Secret or the API server by raw path, and prints no token, no kubeconfig and no Secret. It prints the account as its last four digits.

| Command | Reads |
| --- | --- |
| `aws sts get-caller-identity --query Account` | the account number (shown as its last four digits) |
| `kubectl config current-context` | the name of the context |
| `kubectl get ingress NAME -n NAMESPACE -o json` | the Ingress (its annotations and status) |
| `aws elbv2 describe-load-balancers --query ...` | whether a load balancer holds a host name, and its security groups |
| `aws ec2 describe-security-groups --group-ids ID --query ...` | whether a group exists |
| `aws acm describe-certificate --certificate-arn ARN --query Certificate.Status` | whether a certificate exists (in the region of its own ARN) |

`--print-commands` prints them and runs none. The window's own steps cause the AWS plugin to list with its own read calls (and the host to record what it lists, on your machine); no step creates, changes or deletes anything. One step the plan names, "a change to a security group appears in the Ingress's `Changes`", needs a change to a group, which no step here makes: see "Owed".

Run it:

```sh
docs/graph/hand-run-links.sh --region eu-west-1 --profile my-read-only-role --context my-cluster --out hand-run-links.txt
```

`--out` writes only what was printed, which holds no credential. Check the file before you share it: it holds the names of your Ingress group and the counts and kinds of what it found.

## What to record, and what not to

Record marks, counts and kinds: `Links incomplete`, `Links as of`, the kinds of key (`aws.elb.dns`, `aws.vpc.id`, `aws.arn`), "3 rows". Do not record the account number, ARNs, host names, security group identifiers or cluster names; the popover may show a value, and a screenshot of it is yours to crop. Redact before you commit anything.

## The steps

`R1` to `R5` are the script's. `S1` to `S15` are yours, in order. A step's result is one of `Held`, `Differs` (say how, in the observations), `Not reproducible with this setup` (say why) or `Not run`.

| Step | Where | Do | Expect | Result |
| --- | --- | --- | --- | --- |
| R1 to R5 | terminal | Run the script as above. | The count of rows to expect (`EXPECT`), the references that match nothing, whether the Ingress names its groups (R5). | Not run |
| S1 | terminal | `OMNIVIEW_HISTORY_SELF_CHECK=1 <host binary>` | `history-in-build=true`. | Not run |
| S2 | Settings → Resource history | Record the Kubernetes and the AWS connections (the default, **All**, records both while they are connected). Connect the Kubernetes connection, open the Ingress's detail page, then connect the AWS connection and watch the same page. | While the AWS connection has not listed: the `Links incomplete` mark in the section's heading, not an empty list and no claim that there is nothing. Counts are marked as at least. | Not run |
| S3 | the Ingress's detail page, Relationships | Read the `Uses` list once the AWS types are listed (press the page's Refresh if the rows have not appeared). | As many rows of the AWS plugin as the script's `EXPECT` says: the load balancer, each existing security group and each existing certificate, each with a mark of its key kind (`aws.elb.dns`, `aws.vpc.id`, `aws.arn`). None marked `Probable`. | Not run |
| S4 | the same rows | Open `Why linked: <kind>` on each row. | `Reason` `Joined by keys`; `Joined by` the kind; `Rule` `uses-<kind>`; `Strength` `Sure`; the value when the host tells it. Record which kinds show a value and which do not. | Not run |
| S5 | the same rows | Open a row (a security group, then a certificate). | It opens under the AWS plugin and the AWS connection, never the Kubernetes one. Record the plugin and connection of the tab it opens. The row's kind is named by the AWS plugin's catalog (a name, not a token). | Not run |
| S6 | the section heading | Read the marks after the AWS connection has listed. Press `Refresh links` once. | `Links as of <time>` for the types that nothing keeps current. One press asks each polled connection once; the button is busy while the call is under way. | Not run |
| S7 | the section heading | Press `Refresh links` again at once. | A neutral `Lists again at <time>` mark (no warning tone): the ask is kept and the connection lists once at that time. After any next answer, the mark is gone. A failed call, if you can make one happen without changing anything (disconnect your network), says `Refresh failed`. | Not run |
| S8 | the section heading | Compare with the script's count of references that match nothing (a group named by name; a Classic ELB host). | `Points elsewhere` with that count (the count covers the whole neighbourhood, so it can be higher); nothing named; no row for it. If the script found none, none shows. | Not run |
| S9 | the section | If your setup has a connection the window may not read that holds a resource a link reaches. | One row under `Not readable` for it: its plugin's mark and its kind, no name, no link, no value anywhere (inspect the popover, the page's accessible names with the browser's inspector). The section's count is not exact. | Not run (needs a connection outside the window's reach; if you have none, write `Not reproducible with this setup`) |
| S10 | Settings → Resource history → Links | Turn `Probable links on resource pages` on, read the section, turn it off. | On: the heading says `Live` as it did before, and any row that only probable links reach is marked `Probable` with the sentence "Probable: a shared value suggests it; not proof" in its popover. Off: those rows are gone at once, before anything is read again. A cluster with no probable link shows no such row: record that. | Not run |
| S11 | Settings → Resource history | Leave the AWS connection out of the recorded connections (it is not recorded, but is connected). Read the Ingress's section again. | The same rows, now joined from the live key index. Where you read the Ingress's changes (the Graph page's changes list), the AWS end is named as not recorded. | Not run |
| S12 | the section of the same Ingress read through a second connection to the same cluster | Add or use a second context of the same cluster and open the Ingress there. | The same rows. | Not run (if you have one connection only: `Not reproducible with this setup`) |
| S13 | the Graph page, opened from the Ingress | Links: `Sure`, then `Sure and probable`. | `Sure`: the same links as S3, in the same words. `Sure and probable`: any probable links, dashed, marked `Probable`; one that opens or closes reaches the page without another choice of Links. | Not run |
| S14 | the load balancer's own detail page (AWS plugin) | Read its Relationships. | Its security groups (the ones the script's R5 lists when the Ingress names none), and the Ingress that points at it, marked with the same key kind from the other end. | Not run |
| S15 | terminal and window | Take the evidence in "Owed". | | Not run |

## Evidence

Fill in after the run. One line each; no identifiers (see "What to record").

| Item | Value |
| --- | --- |
| Run by, date | |
| Host commit and the version line of the build | |
| `history-in-build` line (S1) | |
| AWS plugin commit, Kubernetes plugin commit | |
| Cluster shape (how many Ingresses in the group, annotations present) | |
| Rows expected by the script, rows seen (S3) | |
| Kinds of key shown, and which show a value (S3, S4) | |
| Marks seen, in order, after connecting (S2, S6) | |
| Refresh: first press, second press (S6, S7) | |
| `Points elsewhere` count against the script's count (S8) | |
| Probable rows with the setting on (S10) | |

### Observations

Write what differed from "Expect", and what surprised you, under the step's number.

```text
S2:
S3:
S4:
S5:
S6:
S7:
S8:
S9:
S10:
S11:
S12:
S13:
S14:
```

## Owed to the owner

These need a real run, a window or a write that the author of this document could not make. None is faked here.

- The run itself, and the table above filled in (all of S1 to S14).
- A screenshot of the Ingress's section with its rows and marks (S3), one of an open `Why linked` (S4), one of `Links incomplete` before the first list (S2), and one of `Links as of` with `Lists again at` (S6, S7): redacted, in the PR or in `docs/evidence/` if the owner wants them kept.
- The self-check line (S1) and the version line of the build, pasted as text.
- A recorded exchange: the hub's `Neighbourhood` answer for the real Ingress, as the window received it, with identifiers redacted, to set beside `ingressNeighbourhoodRecorded.json`. It needs the developer tooling of a build that links a provider; the window's own tools show it only in a development build.
- "A change to a security group appears in the Ingress's `Changes`" (the plan's goal): it needs a change to a group, for example a tag on a group of a sandbox account that the owner chooses. It is a write, so no step here makes it. `TestIngressChangesHoldTheChangeOfASecurityGroupAndNameTheAWSEndWhenItIsNotRecorded` holds it on the Reference.
- `Path` from the Ingress to a security group on a real cluster: the Graph page has no control for it; `TestIngressPathReachesASecurityGroupThroughTheLinksOfTheHistory` holds it on the Reference.
- A connection the window may not read (S9), if the owner wants the stub row seen on real data.
