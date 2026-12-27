---
'@omniviewdev/kit': patch
'@omniviewdev/runtime': patch
---

A row of `ListRows` that is a link holds no control inside its anchor: the anchor is the title and a detail of plain words, and its press covers the row. A button or a field in another cell takes its own press, and the row does not open with it. A test that finds such a row by its accessible name finds it by its title and detail, without the value at its end. The mark of a link that opens nothing stays in sight when its text is cut. `linkedRead` answers "no access" where the window may not read links, and no longer "did not load".
