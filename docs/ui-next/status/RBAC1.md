# Status: RBAC1 (the Overviews of ServiceAccount, Role, ClusterRole, RoleBinding and ClusterRoleBinding: who is bound to what, kept current by the backend)

- Agent: RbacOverview
- Goal: fill the detail Overviews of the five RBAC kinds with useful, live data. A ServiceAccount says which bindings reach it and the role each grants; a Role and a ClusterRole say their rules as a matrix of resources against verbs, what they aggregate and who they are bound to; a RoleBinding and a ClusterRoleBinding say the role they grant and their subjects, linked. Owner's rule for this row: NO derivation in the UI from lists of other objects; a fact about other objects comes from the plugin's backend or the host's history, and a gap is recorded here.
- Worktrees: host (this file) `~/Repos/omniviewdev/worktrees/host-rbac-overview` (branch `ui-next/rbac-overview-status`, docs only); plugin `~/Repos/omniviewdev/worktrees/k8s-rbac-overview` (branch `ui-next/rbac-overview`, base `origin/feature/ui-next`).
- Host change: none to code. No SDK, runtime or contract change was needed or made.

## Result

- Foundation plugin PR (merged): https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/403 as `3d2b0312` (`KindDetail.useSections`, a hook a kind's page runs to add Overview sections from its backend; NetworkOverview's Service and NetworkPolicy sections use it too).
- Plugin PR: PLUGIN_PR_PLACEHOLDER
- Screenshots (1440x900, Chromium through Playwright, browser server mode, real host with a kind v1.34 cluster): `docs/ui-next/status/RBAC1-assets/before/` and `after/`. The bindings had no page before: their `before` shots are the list, where a binding's name is plain text.
- Cluster: the namespace `rbac-demo` and the cluster-scoped `rbac-demo-*` ClusterRoles and ClusterRoleBinding of the kind cluster `kind-kind` were seeded for the shots (`/tmp/rbac-run/fixtures/rbac.yaml`) and are deleted at the end; both throwaway hosts were started by `/tmp/rbac-run/start.sh` and stopped by their recorded pids.

## What was built

| Page | What it says | From | How it stays current |
|---|---|---|---|
| ServiceAccount, `Access` list | The bindings that reach the account (RoleBinding and ClusterRoleBinding, in every namespace the connection reads), the role each grants (a link), the binding (a link), where it grants (`Namespace x` or `Cluster-wide`) and how it reaches the account (`names this account`, `as user …`, `as group …`: a binding to `system:authenticated` reaches every account) | The backend's service account permissions action (`kubernetes.workload-rbac-permissions.v1`, the Permissions tab's), asked for all namespaces with a window of one target; its evidence of bindings and roles is used and its grid is not. Go adds the subject that reaches the account (`via`) to each source. | The backend watches Roles, ClusterRoles, RoleBindings and ClusterRoleBindings and publishes the connection fact `kubernetes.rbac.workload_revision` (1 s after the first change of a burst). The page asks again when the fact is newer than the answer it holds, and on no other cause. Measured: a RoleBinding or a ClusterRoleBinding made or deleted shows in 0.9 to 1.0 s. |
| Role and ClusterRole, `Rules by resource` | The rules as a matrix: a row for each resource of each API group (as kubectl spells it, `deployments.apps/scale`) or path, a mark for each of get, list, watch, create, update, patch and delete, `some` (a dashed mark, the names in the tip) where a rule names objects, and the other verbs (`deletecollection`, `*`) in words. The first 12 rows and `View all N`. | The object's own `rules` (browser, pure function of the record) | The page's record is live: a change of the role comes from the host's own source and redraws it. |
| ClusterRole, `Aggregation` | The selectors of its `aggregationRule` (labels and expressions) and that the control plane fills in the rules; the `aggregate-to-*` labels that offer its rules to other roles | The object's own fields | As the record. |
| Role and ClusterRole, `Bound to` | A row for each subject of each binding that grants the role: a ServiceAccount is a link, a User and a Group are names; the binding is a link; Cluster-wide or the namespace. A binding with no subjects says so; a binding with more than 25 subjects says how many more. The heading counts only a whole answer. | The backend's new action `kubernetes.rbac-role-bindings.v1`: the viewer's own reads of the RoleBindings (and, for a ClusterRole, the ClusterRoleBindings and the RoleBindings of every namespace the connection admits) | As the Access list: the same watches and the same connection fact. Measured: a subject added to a binding, a binding made and a binding deleted show in 1.0 to 1.1 s. |
| RoleBinding and ClusterRoleBinding (new pages) | The role (a link, a Role of the binding's namespace or a ClusterRole), where it grants it (a RoleBinding grants a ClusterRole's rules in its namespace only, and says so), whether it has subjects, and the `Subjects` list: a ServiceAccount is a link, a User and a Group are names | The object's own `roleRef` and `subjects` | As the record. Measured: a subject added to a binding shows in 0.1 s. |

Every state is said in words and never as a zero: `Reading access`, `Not allowed to read access` (no Retry: asking again cannot change a refusal), `Sign in to read access`, `Couldn't read access` with Retry, `No binding names this account` only for an answer that read everything (otherwise `No binding found` and what could not be read), `Some bindings could not be read` with the part and why (`RoleBindings: access denied`), `Not kept current` when the connection does not deliver live facts or the watches do not cover the reads. The last answer stays drawn while the next is on its way and beside a read that failed after it; an answer that says what the last said keeps the last.

## Backend catalog

| ID | Class | Where | What, with the evidence | Interim in the UI |
|---|---|---|---|---|
| RB1-1 | SDK gap (UB1-8 again) | plugin SDK | No subscribable resource action or info getter. The answer for ONE object (who is bound to it) has to be asked again | the page asks again when the connection fact `kubernetes.rbac.workload_revision` is newer than its answer (`ui/src/rbac/useBackendRead.ts`) |
| RB1-2 | TANGENTIAL | plugin Go + SDK | The invalidation is per connection scope, not per object: any change of RBAC in the watched scope makes every open Access and Bound to card ask again (`pkg/plugin/resource/editor_workload_rbac_watch.go`, `changeWorkloadRBAC`); there is no delta and no count | one read each, debounced 1 s by the backend; an answer that says what the last said is not drawn again |
| RB1-3 | TANGENTIAL | plugin Go | The history cannot answer "bindings that grant this role": a RoleBinding's relationship to its role is declared resolve-only with no extractor (`pkg/plugin/resource/resourcers/relationships.go`, the `rolebindings` entry), because the kind of the role is in `roleRef.kind`; subjects are not declared at all, and an edge carries no attributes (UB1-4) | the new backend action. When the table can declare a role by `roleRef` kind and a subject as an edge, "Bound to" and "Access" can come from the history, and a Pod's account can be found from them |
| RB1-4 | TANGENTIAL | plugin Go | `Aggregated by` (the ClusterRoles whose `aggregationRule` selects this role's labels) is a fact about other objects and is not built | the Aggregation card says the selectors of the role's own rule and the `aggregate-to-*` labels it carries |
| RB1-5 | WIRE (additive) | plugin Go | Each source of the service account permissions action now carries `via`, the subject of the binding that reaches the account (`editor_workload_rbac_resolve.go`, `workloadServiceAccount.via`); the Permissions tab ignores it | none needed |
| RB1-6 | TANGENTIAL | plugin Go | Bounds: 128 bindings and 25 subjects of a binding in one answer (`editor_role_bindings.go`, `roleBindingsMaxSubjects`; the account's read has the same 128), 3 s for the lists, 8 s for the read. A larger answer says `limit` as an issue and the card draws no count | said in the card |
| RB1-7 | TANGENTIAL | kit | The tiles of Role and RoleBinding are the generic one (`GENERIC_TILE`): the kit's registry has no id-card or link glyph | unchanged |

## Checks run

PLACEHOLDER_CHECKS

## Not verified

The native window and WKWebView; Windows and Linux; a viewer whose credentials may not list RoleBindings or ClusterRoleBindings on a real cluster (the Go test and the card's words are tested; the real denial was not read); a connection scoped to some namespaces on a real cluster (the Go selection test holds that the read never widens the scope); a role with more than 128 bindings; the host's cluster check (`ui-next-pods.yml`) against this plugin (the pin is not bumped here).

## Dev tools

`/tmp/rbac-run/` (not committed): `start.sh` (start and stop a real host binary on a throwaway HOME with a plugin directory), `rebuild.sh` (build the plugin from the worktree and restart the host), `explore.mjs` (open an object's page through the sidebar, print it, screenshot), `live.mjs` and `live2.mjs` (watch the Access card, the Bound to card and a binding's Subjects while `kubectl` changes the cluster), `fixtures/rbac.yaml` (the namespace `rbac-demo`). The namespace and the cluster-scoped objects are deleted at the end.

## Log

- 2026-12-14: read UB1 and the Permissions tab's backend (`editor_workload_rbac*.go`); found the connection fact that already announces RBAC changes; built the foundation (`useSections`, #403) and merged it for NetworkOverview to use.
- 2026-12-14: built the backend action, the `via` of a source, the matrix, the aggregation card, the binding pages and the cards' hook; measured the live updates on a real host.
