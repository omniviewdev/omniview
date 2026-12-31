---
kind: fixed
area: activity
since: 0.38.0
title: A yes to a disconnect holds back what was not yet sent
---

A plugin can turn a change down unmade because what it offers has just changed, and Omniview then sends it once more. If your yes to a disconnect, a plugin stop or a quit came at that very moment, an action could still be sent again, and a delete of several could still send one more object it had not sent yet. Now neither goes out. A run of several reads as stopped; a single action may still say that it failed because what the plugin offers changed.
