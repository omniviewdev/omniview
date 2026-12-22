---
'@omniviewdev/runtime': patch
---

The `useBinding` a plugin's bundle imports names the bundle's plugin in every binding, not only a graph one: a `resources`, `object`, `schema` or `read` binding that names another plugin is read as the bundle's own. `useBinding` takes a binding as data alone (own enumerable members), so a getter, a `toJSON` or a member of a prototype says nothing of it.
