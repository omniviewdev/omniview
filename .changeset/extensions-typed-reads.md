---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': minor
---

Types from `plugin.yaml`, and three hooks for what a page's plugin lends a contributed view. **Breaking**: `useBinding({ of, … })` is gone; it is refused with the names of the hooks.

- `usePageObject()`, `useObject(row)` and `useObjects(type, options)` read the page's object, the object of a linked or listed row, and the objects of a type. What is told is a copy without write-only values; `DataState.error.reason` says `not_lent` or `not_running`.
- `ui/src/requires.gen.ts` is written from `requires` of `plugin.yaml`: one constant for each plugin asked of (`kubernetes.nodes`), for offers and hooks. The dev server and `omniview-requires` write it; a build refuses a stale one.
- `createViewDouble` in `@omniviewdev/runtime/ui/testing` draws a view with objects, rows, links and states.
