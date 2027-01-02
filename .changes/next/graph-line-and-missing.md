---
kind: new
area: sdk
title: Topology hints for lines and for what is gone
audience: plugin-author
---

A visual pack can color the lines of a resource and say what the color means (`line`), and name what a resource leads to, so that Topology can draw it as not found (`missing`). A plugin that uses either needs Omniview 0.39.0 or later: older versions refuse the pack. `docs/plugins/graph-hints.md` has both.

A stack of cards in a graph now shows the mark of its type. A plugin has nothing to do for it.
