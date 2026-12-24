---
"@omniviewdev/kit": minor
"@omniviewdev/runtime": minor
---

A resource opens its page from anywhere. Kit: `LinkTarget` gains a resource variant (`{ resource: LinkedResource }`, beside `{ page, params? }`, which is now `PageLinkTarget`); a `LinkHandler` opens it through its new `resources` member, and a link to a resource that the host has no page for is its text and no anchor; `ResourceRef` draws a resource as the mark of its plugin's kind of thing, its kind and its name, as a link, with states for a stub (the mark and the kind alone), a removed name and a resource no page shows. Runtime: `openResource(resource, activation?)` opens the page that shows a resource (from `@omniviewdev/runtime/ui/v2` and `@omniviewdev/runtime/api`); a window says how with `provideResourceOpener` (`api` only).

Breaking in types: a handler that reads `target.page` or `target.params` from a `LinkTarget` narrows first, or takes a `PageLinkTarget`, which `LinkHandler.hrefOf`, `onOpen` and `onIntent` now take. `palette.resourceTarget` returns a `PageLinkTarget`, the same shape it always had.
