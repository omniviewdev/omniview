---
'@omniviewdev/runtime': minor
---

The reads of the graph history are the client `GraphQueryClient` (`@omniviewdev/runtime/api`), which replaces `GraphHistoryClient` with the same functions: `Info`, `History`, `actionRuns`, `Neighbourhood`, `Find`, `Changes`, `Coverage`, `Statement`, `Catalog`, `Subscribe` and `Unsubscribe`.

`GraphHistoryPopulation` has no `environment`: a population is its `type` and its `scope` in the connection that was asked about, and the host never sends an environment handle to a window. A read of versions answers at most 1000 versions, where it answered at most 500. The envelope of a statement is version 2, which names a connection where version 1 named an environment (`connection` replaces `env` in a node's `ref`, an edge's `src_ref` and `dst_ref` and in `meta.unobserved`); a window rejects a version it does not know.
