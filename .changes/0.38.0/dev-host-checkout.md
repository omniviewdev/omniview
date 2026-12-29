---
kind: changed
area: sdk
title: Update omniview-dev before the host
audience: plugin-author
action: If you work on Omniview itself, update `omniview-dev` to 0.38.0 before you move a host checkout past 0.37.0.
when: before
---

The 0.37.0 version of `omniview-dev` can't start a workspace that links the packages of a newer checkout.
