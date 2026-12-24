---
'@omniviewdev/runtime': minor
---

**BREAKING for code that reads the body of a record.** `record.body` is the plain JSON of the object. It was a tagged tree that `valueToJSON` unwrapped. `exactBody(record)` and `exactAt(record, path)` give the exact `Value`, for what compares, edits or sends it. `tellBody(value)` of `@omniviewdev/runtime/ui/testing` makes the body of a test's record. See `docs/views/MIGRATING.md`.
