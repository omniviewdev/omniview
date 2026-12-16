---
'@omniviewdev/runtime': minor
---

`GraphEdge` gains optional `attributes`: up to 8 recorded link facts in 512 bytes, such as the path where a resource is mounted. `GraphQueryClient` returns them in neighbourhoods, `Linked` results, paths and explanation chains. Edges that differ only in their attributes are distinct. Changes and diffs report a change of facts as one edge ending and another starting, without the facts themselves.

Edges recorded without facts, live edges and key joins omit the field. The plugin page's `ctx.history` handle never passes edge facts to the page.
