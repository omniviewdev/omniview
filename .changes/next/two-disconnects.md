---
kind: fixed
area: shell
title: A disconnected connection stays disconnected
since: 0.37.0
---

When a connection was disconnected twice at once, such as from two windows, and the first try failed, an open page could start it again although the second try had worked. It now stays disconnected until you connect it.
