---
kind: fixed
area: connections
since: 0.37.0
title: A disconnect asks before it cuts off a delete of several
---

When you deleted, changed or fixed several objects at once, a disconnect, a quit or an update of the plugin could go ahead between two of them without a question, and the rest was left. A question that was open closed by itself the same way. Now it asks once about the whole. If you say yes, or press **Stop** in Activity, what is already sent is finished and nothing more is sent. Activity then says how many were done, where it said that their outcome was unknown or that the rest had failed.
