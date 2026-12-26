---
"@omniviewdev/runtime": minor
"omniview": patch
---

The Ports tool says `Ended`, and why, for a port forward whose tunnel broke or whose connection went, where it said `Running` until somebody came back to the window. Start again starts it on the port it had, and Stop ends that start while it is under way. An ended forward is removed, not stopped, and Remove ended takes all of them away.

The runtime's `ClosePortForwardSession` takes the time a forward was made as an optional second argument, so that a close that is late does not end a later forward that was given the same id.
