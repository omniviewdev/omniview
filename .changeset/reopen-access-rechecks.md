---
'@omniviewdev/runtime': patch
---

The host asks again who may read before it reopens any resource source, a collection included: after a backoff, a refresh or a binding recovery. Each reader is asked as itself: one that is no longer admitted is dropped and the source is reopened for the others, a read action's follow of a record it may no longer read ends with `FORBIDDEN`, and a source that no one is left to read is not reopened.
