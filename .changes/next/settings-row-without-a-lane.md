---
kind: changed
area: sdk
audience: plugin-author
title: A settings row has its control at the end
---

`SettingsRow`, and a `Field` with `layout="row"`, draw the words at the start and the control at the end, in a row as high as the control needs. `lane` of `SettingsRow` does nothing any more: a message takes its line only while there is one. A `Field` row has a trailing slot only where `trailing` is given; `null` keeps the slot empty.
