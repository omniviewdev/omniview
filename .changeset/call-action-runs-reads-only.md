---
'@omniviewdev/runtime': minor
---

Breaking: `callAction` from `@omniviewdev/runtime/ui/v2` runs an action that reads and no other. The host refuses an action whose descriptor says `write` or `destructive` with `FORBIDDEN`, before anything is asked or recorded, and the sentence of the refusal says to use `runAction`. An action with no effect or an unknown one is not admitted to the catalog, and answers `INVALID_REQUEST`. A page that ran a write or a destructive action through `callAction` moves to `runAction`. A page runs the host's own `callAction`, so this holds on every host release that carries the change, whatever runtime version the plugin was built against; the first such host release is the one after v0.36.0.

A read that declares a confirmation (a stored secret shown on request, say) still asks the person first. The questions that a page's reads put to the person count against the same share of the confirmation line as `runAction`'s (one window holds at most half of it), and a declined confirmation is remembered for a short time through either call. The Kubernetes plugin needs `feature/ui-next` at or after `b1f65b49` (its Data tab Save moved to `runAction`); an older build's Data tab Save is refused on a host with this change until the plugin is updated.
