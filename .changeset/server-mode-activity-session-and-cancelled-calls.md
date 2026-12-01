---
'@omniviewdev/runtime': patch
---

`ActivityProvider` reads the host's activity records again each time the page's events socket opens again. Nothing is replayed to a socket, so a record the host made or changed while the page's socket was down (server mode) was missing until the next heartbeat made the provider subscribe again; it asks the host for a snapshot instead and makes no new session. The provider's first read is still its subscription's.

In the host, a bound call that the page cancels (`cancel()` on the promise a `Call` returns) now also hangs up on its own request, after the `CancelCall` has been sent. The host answers a cancelled call with an error that nothing reads, and a browser reported that answer as a failed request (HTTP 422, code `CANCELLED`) and a console error. This is the workspace's patch of `@wailsio/runtime` (`patches/@wailsio__runtime@3.1.0.patch`).
