---
kind: improved
area: tables
title: Large lists open faster
---

With version 0.23.0 of the Kubernetes plugin, Omniview loads only the fields a list shows instead of whole resources. In our test with 5,000 Pods, the full list was on screen in 1.6 seconds instead of 6.6, with a quarter of the data.
