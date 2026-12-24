---
"@omniviewdev/runtime": minor
---

Source view events reach a window as batches on one topic, and a page of a browser reads its own views' events with a pull that only `openSourceView` can make.

Breaking: `HostSourceViewOpened.topic` is removed, and so are the per-view topics `resource/source-view/<id>`: nothing emits them, and a listener on one never hears anything. Calling `openSourceView` is unchanged. Code that opened a view with `ResourceClient.OpenSourceView` and listened on its `topic` must listen to `resource/source-views` and take the events whose `viewId` is its own, or open the view with `openSourceView`, which does it.

`HostSourceViewBatch` is what the topic carries: `events`, the events that the window's views made since it was last told, in the order they were made, and in the answer to a pull `cursors`. A native window is sent the batch. A page of a browser, which the host cannot address, is sent the topic with no events, and `openSourceView` reads its views' events with a pull. `HostSourceViewOpened` has `pullCursor`, which is private to the opener: it is the right to read that view's events, it is never part of an event, and `openSourceView` keeps it. `ResourceClient` (`@omniviewdev/runtime/api`) has no pull of source view events, since a caller that shares the page could take the events of a view from the one that opened it.

A page makes one pull at a time, with the cursor of each view it holds, and presents the cursors of the batches it has told with its next pull until the host answers with no events. The host holds a batch until the next pull presents its cursor, so a reply that was lost is answered again with the same events, and a page tells no event twice. A pull that fails because the host is busy or cannot be reached (`RESOURCE_LIMIT`, `UNAVAILABLE`), or that never got an answer, is asked again with the same cursors after 100 ms, then 200 ms and so on up to 1.6 s, while a view is open and the page is visible. A hidden page pulls no more and pulls again when it is shown. A pull that the host refuses for good (not permitted, not found) ends the pull of its views and puts each in its error state; `refresh()` reads a view again once the host has accepted it. A run reads at most 32 batches in a row and lets the page have its turn between batches.

A view delivers to its subscribers on the next frame after an event: the host keeps the 100 ms between the batches it tells a window.
