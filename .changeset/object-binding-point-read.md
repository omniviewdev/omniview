---
"@omniviewdev/runtime": patch
---

Follow plugin-sdk v0.58.0: the generated `Feature` enum gains `FeaturePointReads` (`"pointReads"`).

An `object` binding of a type whose catalog declares the dimension that selects its ID (`Dimension.SelectsID`) now reads that one record from the plugin instead of the collection that holds it, and its reader is admitted for that record alone. A binding of any other type reads the collection, as before. See `docs/views/MIGRATING.md`.
