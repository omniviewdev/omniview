---
'@omniviewdev/runtime': minor
---

`@omniviewdev/runtime/ui/v2` exports `ActionPreviewMode` (`'dryRun'`), and `ActionDescriptor` gains `preview?: ActionPreviewMode`: the descriptor says that the plugin answers a dry run of the action, the way the SDK's descriptor does. A plugin that reads a descriptor sees the member; nothing else changes for it.

The host asks for the dry run, from the parameters dialog of the action (a **Preview** step) and from a row menu or the palette for an action with no parameters. The client for that call (`previewAction`) and the types of its answer are host only: they are not exported through `ui/v2`, and a plugin page cannot preview or run anything through them. The surface snapshot `host/ui-runtime@2` moves to revision 6 with the two additions.
