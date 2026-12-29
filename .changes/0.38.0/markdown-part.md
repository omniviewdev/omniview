---
kind: improved
area: sdk
audience: plugin-author
title: More from the Markdown component
---

`Markdown` of `@omniviewdev/kit` takes an `outline` for a table of contents, a `baseUrl` for relative links, `renderers` for its blocks and `fences` for code of your own languages. With `streaming` it follows a text that is still being written. HTML in the text is drawn as elements from a fixed list, and never as raw HTML. These properties need Omniview 0.38.0. How much is drawn at once has a limit, but a text that somebody wrote to be slow to lay out can still hold the window, as before.
