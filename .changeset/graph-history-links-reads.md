---
'@omniviewdev/runtime': minor
---

A path, an explanation, a diff and a statement can follow the links that keys make, and a find can read an identifier. `GraphPathRequest.links`, `GraphExplainRequest.links`, `GraphDiffRequest.links` and `GraphStatementRequest.links` take the mode of a neighbourhood (`strong` when left out, `off`, or `all` for the weak links as well); an edge of the origin `keys` in their answers carries `via`, and `coverage.left` names the types that are live only, whose links they left out. A window of the host that follows links may name the second resource of a path or an explanation in another connection that it may read, and reads the populations of the connections it adds only where the host proves it may read every resource of them. A plugin's own reads follow no link and name their two resources in one connection, as before.

`GraphExplanation.keys` (`GraphKeyReason`) says what the keys of the two resources say, for a read that follows links: `matched` with the kind, the rule and its strength for each link of the chain and, for two resources that are not related and a read of now, `noKey`, `noMatch`, `noRule` or `cold`. A value of a kind that the host stores as a hash is never told.

`GraphFindRequest.identifier` (and `GraphHistoryFindRequest.identifier` of `ctx.history`) finds the resources that hold a value a person typed, read as every kind of key that accepts it. A resource of a connection that the caller may not read is absent, as one that does not exist is. The answer is one page, which says when more matched.

Every member is optional and absent when it is not asked for or has nothing to say. `GraphLinkedRequest` takes no mode: the history cannot join the links of recorded resources for a linked read yet.
