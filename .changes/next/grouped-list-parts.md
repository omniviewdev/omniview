---
kind: new
area: sdk
audience: plugin-author
title: Headings and choosing many rows in tables
---

A nested `DataTable` can draw a parent row as a heading over all columns with `nest.heading`: a name that can be a link, a number, words, commands, a box for everything below it and a field to rename it in place. `selection` takes `boxes: 'near'`, `keys: 'space'`, `press: 'row'` and `selectable`. The menu button of a row is drawn when it is needed (under the pointer, with the focus, and in a chosen row) unless `rowMenuShown: 'always'` asks for it in every row. `rowMenuKey` tells the menu which heading a row was opened under. `handle` gives `reveal`, which brings a row into view. Boxes that come with the pointer are the default; the rest is off unless a table asks for it. A plugin that uses any of these needs Omniview 0.39.0 or later.
