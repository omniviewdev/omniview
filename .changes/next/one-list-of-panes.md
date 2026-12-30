---
kind: changed
area: sdk
audience: plugin-author
title: Panes are one list, and a menu's group has glyphs on all its items or on none
---

`PaneStack` scrolls as a whole and gives no pane a height: `weight` and `defaultWeight` do nothing, and a `Tree` in it takes `height="content"`. `size` of a sidebar pane does nothing either. A `Menu` draws the `icon` of its items only where every item between two separators has one; a `visual`, an `identity`, a `brand` and a `mark` are always drawn.
