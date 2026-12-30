---
kind: fixed
area: connections
title: Saving an identity always ends
since: 0.38.0
---

Edit identity could stay at "Saving", with no way to cancel, when an SVG was still being added or a picture was still being dragged as you pressed Save. Save now waits until an SVG or picture is there. One that is added late no longer replaces what you chose since.
