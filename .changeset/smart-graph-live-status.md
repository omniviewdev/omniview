---
"@omniviewdev/runtime": minor
"@omniviewdev/kit": minor
---

Draw the status of a resource on the cards and lines of a flow, off until a host turns it on. `CanvasNode.status` and `CanvasEdge.status` carry the caller's word and an optional role; every role has a glyph and a word, a stack or a folded group names its worst role and how many of its members are not healthy, and a fact that was not read draws no mark. `GraphCanvas` asks nothing of the host and runs nothing for it while no node or line carries a status. `worstStatusRole` orders the seven roles, and a `GraphPalette` carries the ink and tint of each. `sceneOf` takes `liveStatus`, `recordedStatus` and the Kit's `isStatusRole`, and draws a status only for a current, observed, live resource.
