---
kind: fixed
area: connections
audience: plugin-author
since: 0.37.0
title: A quit asks before it cuts off a change to chosen objects
---

When a plugin's action changed the objects you had chosen through another plugin's connection, a disconnect, a quit or an update of the plugin did not ask, and cut it off. The change being sent was then "not known", and the rest was not made. Now you are asked, and **Stop** lets the change that is being made finish first. No published plugin has such an action.
