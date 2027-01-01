---
kind: fixed
area: plugins
since: 0.37.0
title: Plugins no longer open a console window on Windows
---

On Windows, each plugin that was running had an empty console window on the desktop, and closing that window stopped the plugin. Plugins now run without one.
