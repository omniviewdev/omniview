---
kind: changed
area: sdk
audience: plugin-author
title: Links and openPage keep a tab in its connection
---

Links and `openPage` no longer move a tab to another connection. They show the tab there that has the page, or open one. A page that relied on Back shows the way up in its header's `path`. `setParams` doesn't change the connection that a page's `subject` names.
