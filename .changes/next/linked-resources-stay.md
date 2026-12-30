---
kind: fixed
since: 0.37.0
area: topology
audience: user
title: Linked resources no longer vanish for a moment
---

Linked resources no longer vanish for a moment. While a type is listed again, listed only in part, or its connection is lost and comes back, the resources that were linked stay, marked as possibly not all. After ten minutes without a complete listing, those that were not seen again go, also when the computer slept in between. A type you may no longer read goes at once, and so does everything of a cluster or account that the connection no longer reaches.

A linked resource was also left out without a word, or stayed after it was deleted, when a namespace or region was emptied and used again, had nothing left after a reconnect, or when the deletion came together with the first resource of a new one. Counts now say "at least", and "none" is said only when everything is known.
