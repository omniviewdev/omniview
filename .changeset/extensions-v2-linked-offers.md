---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': minor
---

Extensions v2. `@omniviewdev/runtime/ui/extensions/v2` replaces `v1`: a view or section offer declares `linked: { kinds, relationships?, includeWeak? }` and is given the resources of its own plugin that the page's resource is linked to (`linked` on a view's props, the second argument of a section), and a `when` condition can be `{ linked: kind }`. `defineRead`, `requestRead` and the `related` prop are gone, and the built manifest is `extensions.v2.json`. A plugin built on extensions v1 is refused with a sentence until it is rebuilt.
