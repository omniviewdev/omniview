---
'@omniviewdev/runtime': minor
---

A page can run an action of its plugin with no connection. `callAction` and `runAction` take a request with `route: { connection: '' }` and neither `reference` nor `typeTarget` (`PluginActionRequest`). The plugin offers such actions in its own list (`PluginActions` of the plugin SDK), apart from those of its connections, and their handlers are given no client of any connection. Only a page that declares `scope: 'plugin'` may send one: the window refuses the call of any other page. The question to the person names the plugin and no connection. A request on a resource or a type that has no connection is refused as before, and so is an action that the plugin has only on a connection.
