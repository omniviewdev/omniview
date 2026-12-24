---
'@omniviewdev/runtime': minor
---

`GraphLinkedRequest.links`: a linked read follows the links that keys make, as a neighbourhood does. Left out, it follows the strong ones; `off` answers the declared relationships only, and `all` includes weak links.

Only the host and authenticated windows it created follow links. Browser pages, audit sessions, plugin reads and agents get the plain answer, whatever they name. A connection that the caller may not read whole is answered without links too, when the read is of recorded resources.

Resources that are live only are listed after the recorded ones of each root, within `perRoot`, and counted. A read of another instant tells the recorded links alone. `coverage.left` and the link gaps of the coverage say how far the links can be trusted.

With links followed, a count is a lower bound (`atLeast`) unless everything that could be linked is known to have been counted: show it as "at least" rather than as the number.
