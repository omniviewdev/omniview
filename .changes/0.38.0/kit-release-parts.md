---
kind: new
area: sdk
audience: plugin-author
title: New components in the kit
---

`@omniviewdev/kit` has five new small components: `FieldPath` draws a dotted object path and keeps its last part, `StepStrip` shows up to six steps in order, `GlyphPicker` offers a searchable grid of glyphs, `ValueChange` shows an old and a new value on one line, and `Picture` keeps the room for an image until it has loaded.

`Timeline` rows can leave a gap as not recorded, show as loading, take a glyph before their name and share a `stem` that gives way first. `DataTable` columns take a `stem` too, a loading table takes `pendingRows` to keep its height, and `SwatchPicker` offers the visual tones. A plugin that uses any of these needs Omniview 0.38.0 or later.
