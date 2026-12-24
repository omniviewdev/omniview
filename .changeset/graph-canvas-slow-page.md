---
"@omniviewdev/kit": patch
---

`GraphCanvas` answers input sooner on an ordinary computer while a structured graph (`layout="flow"`) is first drawn and while it changes. The cards and the frames of a large first drawing arrive in shorter steps. A graph that changes for a long time no longer keeps every layout it had in memory, and Tidy pressed while a resource leaves or arrives no longer breaks the canvas.
