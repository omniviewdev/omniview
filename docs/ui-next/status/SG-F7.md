# Smart Graph F7 — Roles and lenses

Goal: one scene builder for plugin and host, with roles, grouping and caller-selected facts.

Worktree: `~/Repos/omniviewdev/worktrees/smart-graph/f7` · `wip/smart-graph-f7` · started from `1d494cb0c4`.

## Progress

- 2026-12-17 — Generated the public runtime inventory from the existing and changed reports. The SDK schema accepted revision 1 (39 additions; 1,394 items). Regeneration was identical. All 43 targeted contract and graph tests passed, with strict script typechecking and three clean diagnostics.

- 2026-12-17 — Kit 301, runtime 134 and host 853 focused tests passed. Application and test typechecks, lint, Kit/runtime builds and API reports passed, including contributor refusal semantics. Sixteen WebKit and Chromium captures use the production Kit with the pure runtime graph entry on the Helm and service reads. The desktop runtime entry itself requires Wails. Kubernetes vendoring and the joint host surface follow separately.

- 2026-12-17 — Separated the runtime projection, model, host request, extension admission and Kubernetes helper migration. The public surface inputs are the Kit report and runtime UI v2 report. The host has the K0 contract model, not a generated K3 index. Do not assign revision numbers by hand.
