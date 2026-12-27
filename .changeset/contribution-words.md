---
"@omniviewdev/runtime": minor
---

A plugin's test can check the words of its contribution: `wordyLabels(contribution, { names })` from `@omniviewdev/runtime/ui/testing` gives each static label, title and tip that is longer than a name, with its place. Neither the plugin's own name nor one of `names` is counted. It runs no hook of the bundle, so it covers static text only.
