---
'@omniviewdev/runtime': minor
---

A watch that follows links is told when the host's live key index changes. `GraphWatchResetCause` gains `links`: a delta of such a watch whose `reset.cause` is `links` holds no change, and says that the keys of a connection the watch reads changed, of a kind that a link it follows is joined through, or that a list of one of its types ended or failed, so that links that no history holds opened or closed; the watcher reads again what it follows. The nudge carries no data, and a watcher is told only of the connections its own reach reads.

`GraphHistoryCoverage.linksUnwatched` is removed: a link of the live index is followed by the watch of its neighbourhood, so nothing it marked is unwatched.
