---
"omniview": minor
'@omniviewdev/kit': minor
---

In a table with checkboxes, Shift takes a range: Shift-click from one box to another, Shift with the up and down arrows, or Shift with Space. It takes the rows as they are shown. Where the row the range would start at has moved, is no longer checked, or the sort or filter has changed, Shift takes the one row pressed. `DataTableSelection` gains `onRange` and `view`; a table that does not give `onRange` behaves as before.
