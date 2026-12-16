---
"@omniviewdev/runtime": minor
---

`useBinding` reads the schema of a type: a `schema` binding, and `resolveResourceSchema` is gone from `@omniviewdev/runtime/ui/v2`.

Breaking: `resolveResourceSchema` and the type `ResolveResourceSchemaOptions` are removed from `@omniviewdev/runtime/ui/v2`, and the entry that a plugin page is given no longer has a copy of it bound to the page's plugin. A plugin that read an editor schema with it reads it with `useBinding({ source: 'schema', plugin, connection, type })`. `data` is the `SchemaAnswer`: its `status` and the editor's draft-07 document rooted at `root`, as `resolveResourceSchema` rooted it, and `state` says how far to trust it. The host reads the type's default representation, so the binding names no target, and it resolves the schema once for every reader and again when the plugin's catalog changes revision. A `path` (an RFC 6901 pointer into a record's body) asks for one field and the fields below it. A list never opens one. `useEditorSchema` and `useSchemaFields` in the main entry are the old app's, and stay.

Added to `@omniviewdev/runtime/ui/v2`: the types `SchemaBinding`, `SchemaAnswer`, `FieldInfo`, `TypeOverlay`, `PathSegment`, `PathSegmentKind`, `BranchCondition`, `SchemaConstraint`, `SchemaFieldType` and `HostEvaluation`.
