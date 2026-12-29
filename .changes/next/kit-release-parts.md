---
kind: new
area: sdk
audience: plugin-author
title: Field paths, step strips and a glyph picker in the kit
---

`@omniviewdev/kit` has three new parts: `FieldPath` draws a dotted object path and keeps its last part, `StepStrip` shows up to six steps in order, and `GlyphPicker` offers a searchable grid of glyphs. `Timeline` rows can leave a gap as not recorded, show as loading, take a glyph before their name and share a `stem` that gives way first. `DataTable` columns take a `stem` too, a loading table takes `pendingRows` to keep its height, and `SwatchPicker` offers the visual tones. A plugin that uses any of these needs Omniview 0.38.0 or later.
