---
'@omniviewdev/runtime': patch
---

A list narrowed to one namespace reads the rows the host already holds for all of them. When the wider list ends, the host asks the page to open its own (a reset with the reason `reopen`), so the page stays live.
