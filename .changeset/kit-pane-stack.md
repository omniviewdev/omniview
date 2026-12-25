---
'@omniviewdev/kit': minor
---

`PaneStack` stacks any number of titled panes in one height. A person drags the edge between two open panes or uses its keys, closes and opens a pane by its title, and with `onMove` drags a header or presses Alt with Up or Down to change the order. A pane that nobody sized is no higher than what is in it, an open one has at least 88 px, and the stack scrolls where they do not fit. The caller keeps the shares, what is closed and the order. `@omniviewdev/kit/splitter` is the resize engine under it, which the window's sidebar and bottom panel use too.

When the row of a `Tree` that has the focus leaves with an update, the focus goes to the row next to it and is no longer lost to the page.
