---
kind: changed
area: sdk
audience: plugin-author
title: Fills instead of outlines in the kit
---

Cards, fields, buttons, chips and tables of `@omniviewdev/kit` show themselves by a fill and draw no outline, except in high contrast. A plugin gets this without a change. Four defaults are different: an `IconButton` without a `variant` has no ground at rest, the boxes of a `DataTable` come with the pointer or the keyboard (`boxes: 'always'` keeps them), every second row of a table on a page is tinted, and `GroupHeader` puts its rows on a card. `GroupHeader` has no `bleed` any more, because it draws no line: take the property out.
