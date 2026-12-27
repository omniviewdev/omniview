---
'@omniviewdev/kit': minor
'@omniviewdev/runtime': patch
---

A panel whose data the person may not read says “No access”. “Not shared” is said only where the plugin was not given the data. `MissingValue` has the state `forbidden` for it, and `PanelBody` tells the two apart by the `reason` or `code` of the read's error, as `useBinding` gives them. A read that is refused when a window is shown again says which of the two it is.
