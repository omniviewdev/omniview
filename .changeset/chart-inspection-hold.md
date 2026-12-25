---
'@omniviewdev/kit': minor
---

The time cursor of `LineChart` and `BarChart` now lets its time go. `inspection.onChange` is called with `null` when the pointer leaves the plot and on Escape, so its parameter is `number | null`: a callback that takes only a number no longer fits. A click or a key holds the time while the chart has the focus. Readings are worded when they are shown, so a series of tens of thousands of points opens without a stall.
