---
"@omniviewdev/kit": minor
"@omniviewdev/runtime": minor
---

The kit's canvas draws `CanvasNode` and `CanvasEdge`. They were `GraphNode` and `GraphEdge`, the names the hub's model gives a resource of a neighbourhood and a relationship between two of them; the other types of the canvas (`GraphCanvasProps`, `GraphKind`, `GraphNodeState`, `GraphEdgeState` and the rest) keep their names. `CanvasEdge` gains `strength?: 'strong' | 'weak'`: a weak connection is drawn dashed, in the ink that its state and mark give any connection, and the list and what a screen reader hears say "weak". `GraphSceneEdge` gains `weak`, so that an engine draws it too.

Breaking: a plugin that names `GraphNode` or `GraphEdge` from `@omniviewdev/kit` names `CanvasNode` and `CanvasEdge`. Nothing is kept under the old names. A plugin that builds a `GraphSceneEdge` for its own engine sets `weak`.

Runtime: the types of the scene helpers (`Scene`, `SceneGhost`) name the kit's `CanvasNode` and `CanvasEdge` and have the same shapes. `@omniviewdev/runtime/ui/v2` is otherwise unchanged by this.
