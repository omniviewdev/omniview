---
kind: new
area: sdk
title: Run an action from a form and keep its outcome
audience: plugin-author
---

`useActionRun` from `@omniviewdev/runtime/ui/v2` sends an action once and says in words what came of it. If nobody knows the end, it holds the next run until the object was read again, or until the window is reloaded: check the object before you repeat an action that must not run twice. A plugin that imports it needs Omniview 0.39.0 or later: older versions refuse to install it.
