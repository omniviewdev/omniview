# Action model P3

Goal: move action execution behind the authenticated host service, use private native approval for people and MCP agents, and record admitted changes without adding activity for reads. Worktree: `~/Repos/omniviewdev/worktrees/action-model/omniview`; branch `action-model/p3`.

- **2026-12-12:** Documented [the host cutover](../../actions/README.md#p3-host-service), [plugin migration](../../actions/MIGRATING.md#p3-host-bindings-and-native-confirmation), and [MCP approval](../../../README.md#mcp-resource-tools). No documentation blocker.
- **2026-12-12:** Clarified action entrypoints, protected AI Tools edits and clipboard copy, and how approvals and Activity identify agent sessions.
- **2026-12-12:** Recorded the [projection benchmark and native macOS evidence](../optimisations.md#16-action-model-p3-grouped-mcp-projection-and-native-approval), including fixture and load limits.

## Exit checks

No PR opened from this work. Documentation pass did not run exit checks, a native desktop or browser/server session, an inspector-enabled build, or end-to-end MCP. No performance measurements in this pass.
