---
'@omniviewdev/runtime': patch
---

A graph binding from a plugin's code now works in the ui-next shell: the host names the plugin from the mount it performs (`PluginIdentityContext`), because the shell provides no `PluginContext`. A graph binding outside a plugin mount is still refused.
