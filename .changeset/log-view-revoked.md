---
"@omniviewdev/kit": minor
---

A `LogFeed` may say `revoked` in its snapshot once access to what it gave has ended: `LogView` then lets go of every line, the names of the sources and every copy it handed out, at once. `LogViewRows` gains `revoked()`.
