---
'@omniviewdev/runtime': minor
---

`useConnectionFindings` also gives `mutedTargets`: the objects that snoozed or suppressed findings are on, each with how many, and nothing else of them. A page that lists what fails by its own rules can leave these out. A host that predates it has no `mutedTargets`.
