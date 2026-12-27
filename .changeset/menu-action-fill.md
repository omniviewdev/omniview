---
'@omniviewdev/runtime': minor
'omniview': patch
---

A menu item that runs an action on another plugin's connection may carry `fill`, such as `action: { kind: 'action', id, fill: { node: 'id' } }`: Omniview puts that fact of the object the menu is on into the parameter, so that the person does not type it. The question names the object and lists what was taken from it apart from what was given, and Omniview refuses the run when it has seen the object go or be replaced by the time the person answers. An older Omniview leaves an item with `fill` out. One that is older than the reader of later manifests refuses the whole manifest.
