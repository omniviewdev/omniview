---
kind: changed
area: sdk
title: omniview-dev needs plugin SDK 0.88.0 or newer
audience: plugin-author
action: If omniview-dev refuses your plugin's SDK version, run `go get github.com/omniviewdev/plugin-sdk@v0.88.0 && go mod tidy` in the plugin.
when: before
---

This is for published builds. Before, 0.86.0 was the oldest version it took. Plugins that are already installed keep working.
