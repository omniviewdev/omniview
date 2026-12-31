---
kind: fixed
area: connections
since: 0.37.0
title: A sign-in that is needed is not forgotten
---

While Omniview read the list of connections of a plugin, it could find that a login was refused. If the connection was missing from that list and came back later, Omniview had forgotten the refusal, and a page could open a sign-in that you had not asked for.
