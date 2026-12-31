---
kind: fixed
area: updates
platforms: windows
since: 0.37.0
title: A feature build on Windows installs beside Omniview
---

The Windows setup of a feature channel now installs as `Omniview (<channel>)`, with its own folder, Start menu shortcut and entry in Settings > Apps, and leaves your normal Omniview alone. A feature channel does this once its builds have this change: until then its setup still installs over Omniview, as the Nightly setup always does. If an earlier setup put a test build in the normal folder, run the stable setup once to get the normal app back, then run the test build's setup again to have both.
