---
'@omniviewdev/runtime': patch
---

Reload of a plugin that is linked to its source folder reads its `plugin.yaml` again. A change of what it declares, such as a list of files, was seen only after a restart of Omniview or a new link. A `plugin.yaml` that cannot be read is said, and the plugin runs on as it was. A plugin that declares no code is still linked again before it may run any, and so is one that newly declares a backend.
