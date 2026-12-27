---
'@omniviewdev/kit': minor
---

`LineChart` takes `annotations`: up to 32 events and intervals on the plot, each with a button under it that isolates it. It also takes `inspection`: a time cursor over readings the caller prepared, moved with the pointer or the arrow, Page, Home and End keys. Charts that share `timeMs` and `onChange` show the same instant. The reading is printed above the plot, and a missing sample is said in words. A chart with neither prop is unchanged.
