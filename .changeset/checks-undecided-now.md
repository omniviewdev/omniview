---
"omniview": patch
---

A check now counts the objects it cannot decide of at this moment. Before, one object that could not be judged for a moment left its type "not checked" until the next full check, and an object that changed was counted again at every change.
