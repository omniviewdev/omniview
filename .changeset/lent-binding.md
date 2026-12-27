---
'@omniviewdev/runtime': minor
---

In a contributed view on the page of a resource, `useBinding({ of, source: 'object' | 'resources' })` reads what the page's plugin lends the contributor: the page's own resource, the resource of a linked row (`handle`), or the resources of one type in the page's connection. The types are `LentBinding`. What is told is a copy without write-only values; `DataState.error.reason` says `not_lent` or `not_running`. A plugin that imports it needs a host that has it: an older host refuses the binding.
