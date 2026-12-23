---
'@omniviewdev/runtime': minor
---

A menu offer may carry `action: { kind: 'openLinked' }`, bound with `when: [{ linked: '<type>' }]`: on a resource's page and on its row in a list, the person is offered `Open <name>` for what is linked to it of your plugin's own types. The host draws and opens them; the plugin has no code for it and is told nothing.
