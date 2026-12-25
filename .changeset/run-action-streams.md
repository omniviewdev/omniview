---
'@omniviewdev/runtime': minor
---

`runAction` runs a streaming action that changes something. The page is answered when the plugin accepts the run: `{ status: 'ok', value, activityId }`, with a null `value`. The run goes on without the page, and its record in Activity ends as the plugin says, so a page that reads `activityId` must not say that the action succeeded. The signal stops the action until then and only the wait after it. The same request asked again while the run goes on is answered with the same run, and one plugin has at most eight such runs in a window. A finite action answers as before, without `activityId`. A host that predates this answers an `error` of class `UNSUPPORTED` for a streaming action.
