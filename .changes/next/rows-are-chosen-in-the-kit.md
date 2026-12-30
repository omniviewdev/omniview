---
kind: changed
area: sdk
audience: plugin-author
title: DataTable has a chosen row
---

A `DataTable` chooses the row that is pressed or has the focus, and nothing has to change for it. `onRowActivate` is called for Enter and a double click, no longer for one press; without it a row opens as the first link or button of its identity cell does. `onRowFocus` says which row is chosen, for what is shown beside the table. The table is a `grid` to assistive technology, with `aria-selected` on the chosen row (a tick is its box's to say): a test that looks for the role `table` looks for `grid`.
