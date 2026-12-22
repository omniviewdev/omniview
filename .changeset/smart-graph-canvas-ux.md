---
"@omniviewdev/kit": minor
---

`GraphCanvas`, flow layout:

- The first draw fits every card above the footer. A view the person moved is still never fitted again, and later changes of the footer do not move it.
- An opened stack or docked set can be closed again, with "Stack N again" or "Dock N again" in the footer, or the `-` key. The selected and failing members stay out.
- Fit is highlighted when no card is in view, or when a card is out of view at or below the zoom that would show them all.
- Reference and placement lines off the spine are drawn faintly until an end, or the line, is pointed at, focused or selected. `GraphSceneEdge` gains `quiet`, so that an engine can do the same.
- A boundary's tag keeps off the header strip of a frame.
- `shapeGraph` takes `openings` and answers with `refold`: what each opened card would fold now.
