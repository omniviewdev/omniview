---
"@omniviewdev/kit": minor
---

New part `ObjectTree`: an object drawn as a tree of its fields, for a page that shows a record it did not shape. It takes a value (JSON data) and, optionally, a field model, and it fetches nothing.

- A row shows the field's name, its value in one line (cut with `…` after 160 characters) and, for a group, how many it holds. A group opens and closes with the chevron, Right and Left, Enter and `*`; Down, Up, Home, End and a typed word move between rows. Only the rows in view are in the document when there are many.
- `field(path)` is the field model: the type, description, choices, required and read-only state of the field at a path (array positions in the path are numbers). With it, a row shows the type, a star after a required name, a lock on a read-only field and a tip with the description and choices; a field it returns nothing for carries a quiet mark and is named "not in the schema" to a screen reader. Without it, no mark is drawn.
- An array of objects whose field has `listKeys` is drawn as a table: the list keys first, then the other scalar members (at most six columns), the names of the columns on the array's row and the rest of an element under its row.
- The search field above the tree finds a name or a value anywhere in the object, opens the groups above each hit and leaves out what did not hit. `search={false}` leaves it to the caller.
- `onCopy` is called with a path (a JSON Pointer, and the segments) or a value (all of it, never the cut text) from the row's menu (it needs a `MenuHost` above) and from the copy key on a focused row. The kit reaches no clipboard: the caller writes the text.

Exports `ObjectTree` and the types `ObjectTreeProps`, `ObjectValue`, `ObjectPath`, `ObjectField`, `ObjectCopy` and `ObjectKind`.
