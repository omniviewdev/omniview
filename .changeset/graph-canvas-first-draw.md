---
"@omniviewdev/kit": patch
---

`GraphCanvas` answers input sooner while a structured graph (`layout="flow"`) is first drawn and while it changes, most of all in WebKit. A graph with a closed frame no longer fails when a member of that frame leaves while the next drawing is on its way.
