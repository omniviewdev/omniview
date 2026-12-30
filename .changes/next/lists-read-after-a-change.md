---
kind: fixed
since: 0.37.0
area: plugins
audience: user
title: A list without live updates shows what you changed
---

Some lists get no live updates from their source. Such a list did not show an object that a change had made until you refreshed it. After a delete or a change of several, it was first read while the change still went on. Now it is read when the change has ended, also when it was stopped or its outcome is unknown. After a change of several it is read once more five seconds later, for a server that is behind. Lists with live updates work as before.
