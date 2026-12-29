---
kind: new
area: sdk
title: Pages that hold several lists
audience: plugin-author
---

A custom page can name the parameters that say which page it is, for example `pageParams: ['kind']`. Its other parameters then count as filters: a click that changes only those stays in the tab, and a click that changes a named one can go to a tab that is already open. List pages don't need it. A plugin that names them needs this version of Omniview: older ones refuse to install it.
