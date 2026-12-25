---
'@omniviewdev/runtime': minor
---

A run that needs the person's confirmation and cannot ask for one now answers the code `CONFIRMATION_UNAVAILABLE` ("Omniview could not ask for a confirmation."), not `UNAVAILABLE`, which stays the code of a source that is away. `runAction` answers it as an `error` outcome, and no write was sent to the plugin (one that answers a dry run may have received the input as a dry run). Only the host raises it. A caller that tested `UNAVAILABLE` for a confirmation that could not be asked tests `CONFIRMATION_UNAVAILABLE` now; one that also runs on an older host keeps both.
