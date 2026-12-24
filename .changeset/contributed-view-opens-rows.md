---
"@omniviewdev/kit": minor
"@omniviewdev/vite-plugin": patch
---

`Link` takes `to={{ linked: handle }}`: a view contributed to another plugin's page draws a row of its `linked` resources as a link, and a press opens the resource's page, as a link to the resource would. The build of a contribution refuses `openResource`, `runAction` and `telemetry`, which the host never gave one, and says what to use instead of `openResource`.
