---
"@omniviewdev/kit": patch
---

`GraphCanvas` answers input sooner while a structured graph (`layout="flow"`) is first drawn and while it changes, most of all in WebKit. A graph with a closed frame, its list and the choices of a merged line no longer fail when a resource leaves while the next drawing is on its way.
