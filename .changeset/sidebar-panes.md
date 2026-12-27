---
'@omniviewdev/runtime': minor
---

`SidebarV1` (`@omniviewdev/runtime/ui/pages/v1`) has a new optional member `panes`: more trees under the main one, as many as the plugin has, each in a pane with a title, actions and a status of its own. The hook of a tree (`useTree`) runs only while the tree can be seen, and says that it loads, what there is, or why there is nothing (`TreeV1`). A person sizes, closes and opens a pane, and the window remembers it. A host that predates it draws the main tree alone. `docs/views/MIGRATING.md` ("A sidebar can have more trees") has the details.
