---
'@omniviewdev/runtime': minor
---

`useFindings(context.findings, target)` reads what your plugin's checks found on one of your plugin's own resources: each open finding's id, check, severity, sentence, whether it is stale, its part and when it was first and last seen, with no evidence. It says apart that nothing was found, that the resource is not checked and why (`no-check`, `not-yet`, `could-not-judge`, `off`, `turned-off` or why its type is not read), that some checks could not judge it, and that the answer is not known. A host that predates it has neither the name nor `context.findings`. A contributed view is given neither. The answer is of your own checks: the Findings section of the page can still show findings of a person's or another plugin's checks.
