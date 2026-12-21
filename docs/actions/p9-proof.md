# Host catalog phase: proof and smoke script

The phase moved the host's own actions into one catalog and gave agents, plugin pages and providers new ways to reach an action. This page says what proves each part, and which proofs were run by hand and which were not.

## Status

The proof script, [`p9-proof.sh`](p9-proof.sh), is written and was syntax-checked with `bash -n`. **It has not been run.** No step of it was run against a real cluster, a real agent or a real pair of plugins. Every row below that says "Not run" is a step that a person still owes. The tests named in the last column are the automated evidence that exists today. They run against fakes, and none of them replaces a step.

**The residual risk.** A delegated agent action (a connection action that names a `ConnectionOwner`) has not run against a real pair of plugins: a borrower and an owner that exports its connections. The tests drive a fake provider, a fake delegator and the relay's own code. They hold that one grant is made for the call, bound to the plugin, the owner, the connection and the action, that it is retired when the call ends, and that the plugin's handler never holds it. They do not show a real owner's connection being used. Step 5 is that run.

**What is not built.** The phase has one open change, P9 PR 12: an extension menu item that takes its target from a linked read's handle. It is blocked on G8 PR 7, the work that gives a plugin page the handle of a linked read. Until then the item `{ kind: 'action', id }` runs the contributor's own plugin-scoped action, and the proof of that item (step 8) cannot be run.

## What merged

| Change | Pull request |
| --- | --- |
| SDK: the provider access arm, `ResolveRelationships` removed, delegation for connection actions (tagged v0.57.0) | plugin-sdk #183, #184, #187 |
| P9 PR 4: the host's delete takes the host id form | host #1466 |
| P9 PR 5a: the host catalog (Go) | host #1476 |
| P9 PR 5b: the window reads the host catalog; the UI's copy of the delete descriptor is gone | host #1486 |
| P9 PR 6: one action target | host #1475 |
| P9 PR 7: dependents in the delete review and in destructive confirmations | host #1479 |
| P9 PR 8: agents run connection and plugin actions that opted in, on a borrowed connection too | host #1488 |
| P9 PR 9: the provider access arm, advisory only | host #1483 |
| P9 PR 10: a Preview step in the parameters dialog | host #1463 |
| P9 PR 11: `runAction` | host #1487 |
| `callAction` runs reads only (follow-up of PR 11) | host #1496 |
| P9 PR 13: SDK v0.57.0 adopted, `ResolveRelationships` removed from the host | host #1464 |
| P9 PR 14: the Kubernetes plugin drops its stub and takes the tag | Kubernetes plugin #465 |
| P9 PR 12: actions on a linked resource | **Not built** |

## What this change checked itself

| Check | Result |
| --- | --- |
| `bash -n docs/actions/p9-proof.sh` | Passes. |
| The search for the retired host prefix, as step 1 does it: `git grep -nP` for the prefix not preceded by a letter or a digit (so that `user:pw@host/path` is not a hit), over the host working tree at the commit this change is built on. | One hit: the rename row of `docs/actions/MIGRATING.md`. The host's own tests and constants write the prefix in two parts, so that this search finds only the row. |
| The same search over `origin/feature/ui-next` of the Kubernetes plugin. | No hit. |
| The same search over `origin/main` of the plugin SDK (`0206fd5`; the newest tag is v0.57.0). | **Two hits**, both in `pkg/ident/ident_test.go` (lines 52 and 212): the SDK's own tests list the retired prefix as an id that its parser refuses. They are test inputs in the SDK repository, which this change does not edit. The phase's goal, that a search finds only the migration row, therefore holds for the host and the Kubernetes plugin and not for the SDK. Writing the two cases in two parts, as the host does, would close it. |
| `rg` for `ResolveRelationships` and `delete.dependent` over the host. | Only the pages of `docs/actions` that explain the removals (`MIGRATING.md`, the author guide's note on dependents, and this page) and one `.changeset` file that records the runtime's removal of `ResourceClient.ResolveRelationships`. No code, test or fixture of the host holds either name. The Kubernetes plugin's `origin/feature/ui-next` has neither. |

## The steps

The script prompts for steps 2 and 4 to 7 and records "pass", "fail" or "skip" with a note. Run it from a dev build with a kind cluster (the script makes a throwaway one named `rm-p9-<pid>` and deletes only that one) and, for steps 5 to 7, a throwaway plugin kept out of the tree.

| Step | What a person does | Expected | Run? | Automated evidence that exists |
| --- | --- | --- | --- | --- |
| 1 | Search the checkouts for the retired prefix. Open a Deployments list and its row menu. | The search finds only the migration row. Delete is listed. | The search: run, see above. The row menu: Not run. | `TestOneCallListsTheHubsDeleteAndEveryFamilysTools`, `TestTheDeleteDescriptorIsDeclaredOnceInGo`, `TestListHostAnswersAWindowTheHubsEntriesAndNoFamilyTool` (`backend/pkg/actions`); `ui-next/page/ListPage.rowMenu.test.tsx` |
| 2 | Delete a Deployment. Confirm. Open History's action runs. | The review lists the owned ReplicaSets (exact list). The confirmation shows the count by type of what depends on it. The run is listed under `omniview/resource.delete.v1`. The consent window's header names the Deployment. | Not run | `TestOnlyADestructiveWindowRunsQuestionCarriesWhatDependsOnItsTarget`, `TestABulkQuestionCarriesTheCountOfEachTargetOfADestructiveAction` (`backend/pkg/actions`); `TestDeleteRunDigestIsTheHashOfTheDeleteID`, `TestTheOldDeleteStringIsAnUnknownAction` |
| 3 | Cordon a Node. Open the parameters dialog of Scale on a Deployment, press Preview, then Run. Read `kubectl get` before and after. | The cordon's confirmation shows the count of what runs on the node. The preview shows the replica change and the cluster is unchanged. The run changes it. | Not run | `ui-next/plugins/host/actions/ActionPreviewStep.test.tsx`; `TestPreviewRPCDispatch` (`backend/pkg/plugin/resource`) |
| 4 | Start an MCP client against the relay. List tools. Ask for a connection action that no plugin opted in. | The development and graph tools are listed. The action is not listed, and a call by its name answers as a name that never existed. | Not run | `TestAnActionThatDidNotOptInAnswersAnAgentAsOneThatDoesNotExist`, `TestASessionListsTheActionsThatOptedInAndNoOther` (`internal/mcprelay`) |
| 5 | With a throwaway plugin that declares a connection action with `Presentation.Agent: true`, one with no `Agent`, and one with `ConnectionOwner` set to a second running plugin that exports its connections. | The first is listed and runs after consent. The second is not listed. The third is listed, the call runs on the owner's connection, and stopping the owner makes the next call refuse with the delegation's words. One warm call makes one plugin call. | Not run | `TestAnActionThatBorrowsAConnectionRunsWithAGrantForOneCall`, `TestTheGrantEndsOnErrorAndOnCancellation`, `TestADelegatedDispatchLeavesNoTokenInAnyLogSpanOrError` (`backend/pkg/actions`); `TestADelegatedCallRunsOnTheBorrowedConnectionAndLeavesNoTokenAnywhere`, `TestADelegationRefusalReachesAnAgentAsTheClosedSentence` (`internal/mcprelay`) |
| 6 | With the throwaway plugin, declare `Availability.Provider` on an action. Open its menu. Make the plugin answer denied. Run the item anyway. | One access call on open. The item is greyed with the plugin's reason, quoted and attributed. The run asks the plugin again and refuses before any question. | Not run | `TestAccessAsksOnceForTheArmedItemsOfAMenu`, `TestRunOfAnActionWithoutTheArmMakesNoAccessCall`, `TestDeniedRunIsRefusedBeforeConsentRecordOrDispatchOnEveryLane` (`backend/pkg/actions`); `ui-next/plugins/host/actions/storeAccess.test.ts` |
| 7 | From a throwaway plugin page call `runAction` on one of its own catalog actions and on another plugin's id. | Outcome `ok`, and outcome `denied`. | Not run | `TestRunLaneIsAWindowRun`, `TestRunLaneRefusesAHostActionBeforeTheController`, `TestRunLaneBoundsRunsInFlightPerWindow`, `TestReadLaneRunsOnlyActionsThatRead` (`backend/pkg/actions`) |
| 8 | On a Kubernetes Ingress page, run an item contributed by another plugin with a handle target. | The other plugin's action runs on the Ingress's linked resource under that plugin's own confirmation. | **Cannot be run.** The item is not built. | None |

## What the phase guarantees, and what holds each guarantee

This list is for the reader of the code. It states only what the merged code does.

- **One id form for the host.** The delete is `omniview/resource.delete.v1`. A plugin may not declare an id that begins with `omniview/`, and the retired host prefix is refused as well. The history digest of a delete run is computed from the constant. (`TestDeleteActionIDIsTheHostIDForm`, `TestProviderCannotClaimHostActionNamespace`, `TestProviderCannotAdvertiseTheRetiredHostPrefix`)
- **One catalog of the host's entries.** `actions.HostCatalog` lists the hub's entries and every host family's tools with a plugin descriptor's checks. A window reads the hub's entries (and a family's tool only if it opts in to the palette, which none does) through `Service.ListHost`, and the UI holds no copy of the delete descriptor. No caller but a window or the host may read it. (`TestWhoMayListTheHostEntries`, `TestListHostRefusesEveryCallerButAnAuthenticatedWindow`)
- **One target.** `actions.Target` builds the request and the admission target for every lane, and every lane refuses an invalid target before any admission. A part is checked and reaches neither the plugin nor a record. (`TestEveryLaneRefusesAnInvalidTargetBeforeAnyAdmission`, `TestTargetPartReachesNeitherTheRequestNorTheInvocation`)
- **Dependents in a confirmation.** A destructive instance action that a window starts counts what depends on its target, from recorded history as that window, advisory, "at least" when bounded. The counts have one bound of five seconds in all, and a count that never returns holds at most 2 places of the graph's read pool for a window and 4 in all. An agent's question, an automation's and a write's carry none. (`TestOnlyAWindowIsAskedWithADependentCount`, `TestCountsThatNeverReturnCannotTakeThePoolOfTheViews`)
- **Preview is advisory and separate.** `Service.Preview` runs a dry run for the exact request. It asks for no approval and records nothing. The run that follows re-checks the descriptor, the policy and the confirmation. The host cannot verify that a plugin's dry run changed nothing, and the dialog says so.
- **The provider access arm is advisory.** `unknown` never blocks a run and never widens one. A plugin's reason is shown quoted and attributed to it. A request holds at most 32 action ids. The host waits 5 seconds for an answer and 10 seconds in all for the children of a batch, and one caller has at most 4 access calls running. (`TestAccessWaitIsBoundedByTheHostWhateverTheProviderDoes`, `TestRunIgnoresADenialThatArrivesAfterTheDeadline`)
- **`runAction` and `callAction`.** `runAction` answers `ok`, `error`, `cancelled` or `denied`. It asks the person when the action is destructive or declares a confirmation, and a write is recorded. A window has at most 4 runs in flight, and pages' questions hold at most 8 of the 17 places of the confirmation line and at most 4 for a window. A decline is remembered for 30 seconds for the same window, plugin, action and target, through either page lane. `callAction` runs reads only: a write or destructive action is refused with `FORBIDDEN`, and a descriptor with no effect never reaches the catalog (`INVALID_REQUEST`). (`TestRunLaneDoesNotAskAgainAfterADeclineForAWhile`, `TestDeclineMemoryHoldsAcrossTheTwoPageLanes`, `TestReadLaneRunsOnlyActionsThatRead`)
- **Agents and connection or plugin actions.** An action is offered only with `Presentation.Agent` set to an explicit `true`. Every call is approved by the person. A `ConnectionOwner` action borrows the owner's connection for one call through a token that the host makes immediately before the prepared plugin call and retires as the call returns. The decision about a borrowed connection is keyed by the borrowing plugin, the owner and the connection. An agent reaches a borrowed connection only when the person allowed it under its owner; the owner's block wins; an old allow does not carry over and an old restriction does. A record names the owner and the connection. (`TestAnActionThatDidNotOptInAnswersAnAgentAsOneThatDoesNotExist`, `TestAMainEraDecisionForABorrowedConnectionNeverWidens`, `TestABorrowedConnectionTheOwnerBlockedIsRefusedAsOneThatDoesNotExist`, `TestABorrowedRunIsRecordedWithItsOwner`)
- **The reserved namespace and plugin ids.** The `omniview/` action namespace is the host's. A plugin id follows `ident.CheckPluginID` (no underscore, not `omniview`), so `<plugin id>_<action id>` names one tool. An action id needs no `.vN` form.
- **Delegation in the SDK.** Plugin SDK v0.57.0 carries `ActionRequest.DelegationToken`, which only the host sets and which has no JSON member.

## What was not run, and why

- Steps 1 (the row menu), 2, 3, 4, 5, 6 and 7: they need a running app, a person at the native consent window, and for 3 a kind cluster. This change made no such run. The script is the way to make them.
- Step 8: not built.
- Every benchmark figure: owed to the 2-CPU container. [The budget rows](p9-budgets.md) say which.
- A hand check of the Preview step against the Kubernetes plugin (a Deployment scale: the replica change shows and the cluster is unchanged): the same as step 3.

## Follow-ups

- Plugin SDK: write the two refused-id cases of `pkg/ident/ident_test.go` in two parts, so that the search of step 1 finds no hit there.
- The AWS plugin was not checked for a `ResolveRelationships` method or for the retired prefix. The Vault plugin's `origin/main` pins SDK v0.53.0 and has no `ResolveRelationships`.
- The extension item's handle target and its `Service.ResolveTarget` are built when plugin pages receive handles.
- `targetOfSubject` has no caller outside its test. A screen that runs an action on a graph result or a signals subject is the first.
