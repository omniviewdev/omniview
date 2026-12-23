---
'@omniviewdev/runtime': minor
---

A menu offer may carry `action: { kind: 'openLinked' }`, bound with `when: [{ linked: '<type>' }]`: on a resource's page and on its row in a list the menu has an "Open linked" row for the plugin, whose submenu lists what is linked to the resource of the plugin's own types. The host reads, draws and opens them; the plugin has no code for it and is told nothing.
