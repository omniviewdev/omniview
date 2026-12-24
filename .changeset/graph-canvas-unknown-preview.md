---
'@omniviewdev/kit': patch
---

`GraphCanvas` previews a node drawn as `unknown` (a resource that is only referred to, or one the caller may not read) as it previews a present one: a rest of the pointer asks `renderNodeHover` for it. A preview opens nothing; `live` alone says whether a node opens.
