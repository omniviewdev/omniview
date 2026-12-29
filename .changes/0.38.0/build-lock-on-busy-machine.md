---
kind: fixed
area: sdk
title: A dev build no longer fails on a busy machine
audience: plugin-author
since: 0.37.0
---

On a busy machine, omniview-dev could say it cannot get the workspace build lock though nothing held it. It now takes a free lock.
