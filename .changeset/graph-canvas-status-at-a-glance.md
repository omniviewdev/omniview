---
'@omniviewdev/kit': patch
---

GraphCanvas: the overview fills a card only by its status and marks a failing or attention one with its glyph; a new `CanvasNode.reason` leads a card's second line (cut with an ellipsis), and stands in the list's State cell, the spoken rows and `GraphRow.reason`; a `renderNodeHover` card must say the whole of that line; a stack shows its plain count, or "N of M" when some are affected or not all were observed (`GraphSceneNode.rollup.observed`, and `rollup.role` is now optional: healthy is claimed only when every member has that verdict); status and frame names stay readable in forced-colours mode.
