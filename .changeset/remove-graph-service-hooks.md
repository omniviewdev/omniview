---
"@omniviewdev/runtime": minor
---

Remove the host's live graph service from `@omniviewdev/runtime`; read the neighbourhood of a resource with `GraphQueryClient.Neighbourhood`.

Breaking: `GraphClient` (from `@omniviewdev/runtime/api`), `useRelatedResources`, `useDependencyTree`, `useResourceGraph`, `relationshipLabel`, `toRelatedResources`, `sameGraphNode`, and the `GraphNode`, `GraphEdge`, `DependencyNode`, `DependencyTree`, `SubgraphNode`, `Subgraph`, `RelatedRequest`, `RelatedResult`, `HostGraphObservationRequest`, `HostGraphObservationOpened` and `HostGraphObservationSnapshot` models are no longer exported. The host no longer binds `GetRelated`, `GetRelationshipChain`, `GetDependencyTree`, `GetSubgraph`, `OpenGraphObservation`, `SyncGraphObservation` or `CloseGraphObservation`; nothing in the host or in the new-UI lines of its first-party plugins called them. `GraphQueryClient.Neighbourhood` answers a connection that has no recorded history from a live walk, with its edges marked `live`.

Also breaking: `ResourceClient.ResolveRelationships` (from `@omniviewdev/runtime/api`) and the `ResolvedRelationship` and `RelationshipTarget` types are no longer exported, and the host no longer binds `ResolveRelationships`; nothing in the host or in the new-UI lines of its first-party plugins called it. Read what a resource is related to with `GraphQueryClient.Neighbourhood`.
