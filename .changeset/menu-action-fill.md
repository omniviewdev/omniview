---
'@omniviewdev/runtime': minor
'omniview': patch
---

A menu item that runs an action on another plugin's connection may carry `fill`, such as `action: { kind: 'action', id, fill: { node: 'id' } }`: Omniview puts that fact of the object the menu is on into the parameter, so that the person does not type it. The question says that the value was taken from the object, and Omniview refuses the run when the object is gone or replaced by the time the person answers. An older Omniview leaves an item with `fill` out.
