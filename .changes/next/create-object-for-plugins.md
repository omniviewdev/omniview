---
kind: new
area: sdk
audience: plugin-author
title: A page can create one object
---

A page of yours can create one object with `createObject` from `@omniviewdev/runtime/ui/v2`, and follow it with `useRun`, `useRuns` and `RunLine`. Omniview asks the person, sends the request once and follows it, also after a restart. A plugin that imports these names needs Omniview 0.39.0 or later: older versions refuse to install it. `docs/actions/AUTHORING.md` has the steps.
