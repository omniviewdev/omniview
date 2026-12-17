---
"@omniviewdev/kit": minor
---

Breaking: `GraphCanvas` no longer accepts `layout="layers"`. Use `layout="flow"` and `direction="down"` for a hierarchy. Omit `layout` to keep a centred neighbourhood in rings. For a flow's text alternative, use `view="list"` on the same canvas.
