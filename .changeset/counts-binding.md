---
"@omniviewdev/runtime": minor
---

`useBinding` reads a new source, `counts`: how many resources a connection has of each of up to 256 types, in the namespaces of `scope`, in one binding that the host keeps current. `CountsBinding`, `CountsAnswer` and `TypeCount` are new. The host counts the lists it already holds and asks the plugin once for a type that nobody holds. A type with no number says why: `loading`, `noAccess` or `unavailable`.
