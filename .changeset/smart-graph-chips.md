---
"@omniviewdev/runtime": minor
"@omniviewdev/kit": minor
---

Draw what was read of a resource on its card in a flow, and open a hover card on a rest. `CanvasNode.chips` is drawn (as many of the first three chips as the card's line has room for, each whole, and a count of the rest, repainted in place at most four times a second for a card), `CanvasNode.findings` is drawn as one badge of the severity scale, and `GraphCanvas` takes `renderNodeHover`, `renderEdgeHover` and `onVisibleNodes`. Cards are 184 by 64 at every zoom, the line of an equivalent pair is drawn double, and the count of a card's leaves stands inside its upper left corner. The Kit exports `isSeverity`.

`useGraphSignalDemand` (`ui/v2`) batches the subjects in view for signals. `sceneOf` takes `isSeverity`, `pictureAt` and `parseInstant`, says the restarts, ready and age chips from `SceneWords.chips`, and carries the findings and signal alerts of a live node when `liveStatus` is on.
