---
'@omniviewdev/runtime': minor
---

The scene of a neighbourhood can draw a resource that a link reaches and the caller may not read, and gives the strength of a link without a lens.

- `Scene.stubs` and the type `SceneStub`: a stub is a node of its own, apart from `Scene.byId` (it is never a resource: no reference, nothing to read or open). Its id is made of what can be seen of it, the resource the link reaches it from, its plugin and type, and the kind, rule and strength of the link, never its place in the read. A scene draws stubs only when the caller gives `SceneWords.stub`, the words for it: a page that gives none gets the scene it always had, with no stub and no relationship that reaches one, and an empty `Scene.stubs`.
- `SceneWords.stub` (optional): what a stub is called on its card, in the list and to a screen reader.
- `CanvasEdge.strength` is now given for every line that keys made, whether or not a lens is chosen. It was given only with a lens, so a probable link was drawn dashed in a flow and not in rings.
