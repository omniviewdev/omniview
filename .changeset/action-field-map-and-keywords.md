---
'@omniviewdev/runtime': minor
---

The `error` outcome of `runAction` has an optional `fields`: what the page's plugin said is wrong with the input, a JSON Pointer to one sentence each, at most 32. `AppError` (`parseAppError`) has the same member. A sentence is plugin text: show it as text, attributed to the plugin. `ActionDescriptor` has an optional `keywords`, the words the command palette also finds the action by.
