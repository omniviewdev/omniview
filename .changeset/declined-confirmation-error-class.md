---
'@omniviewdev/runtime': minor
---

A confirmation that the person declines in the host's confirmation window is now its own error class, `DECLINED` (`ErrorTypes.ACTION_DECLINED`, `omniview:action/declined`, status 499, the host's words "Declined" and "The request was not approved."), and no longer `FORBIDDEN`. `parseAppError` reads it as such; a call that fails with `FORBIDDEN` is a refused permission and nothing else. The host logs a declined or cancelled bound call below Error level.
