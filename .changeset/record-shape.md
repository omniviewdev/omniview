---
'@omniviewdev/runtime': minor
---

A record carries the display name the plugin gave it and the facts a reader asks for, and a reader that names fields is told only those fields.

`HostRecord` has two new optional members, `displayName` and `facts`, and `HostFactValue` (a string, a list of strings, a map of strings, a boolean or a number) is exported from `@omniviewdev/runtime/ui/v2` with them. `displayName` is what the plugin called the object (`SourceObservation.DisplayName`), and is absent when the plugin gave none or declares the type sensitive (the host's search names such a record by its id too). A reader that takes whole records is told it; a reader that names `fields` is told it when its projection names `displayName`. `facts` holds the derived facts that the reader's projection names and the object's type declares: a reader whose projection names none is told none, and a name the type does not declare finds nothing.

A `useBinding` or `useResources` reader that gives a projection with `fields` is told those fields of each body (RFC 6901 pointers, as the projection already said) and no others, and a record that is cut says so in its coverage (`partial`). `Coverage` has a new optional member, `projectedFrom`: on a cut record it holds the coverage the record had before the cut, so a reader can tell a record that was only cut from one whose acquisition was incomplete. The host cuts the body for each reader: the rows that the host holds, and what another reader of the same list is told, stay whole. A reader that names no field is told the whole body, as before.

`route` and `targetId` stay on every `HostRecord` that a page reads, but the host no longer repeats them in each record it sends: a view tells them once, with the answer to its open and with the end of each snapshot, and the runtime gives each record the two. That cuts about 80 bytes from every row of a list on the bridge. A page that reads records through `useBinding`, `useResources` or `extensionRootOf` meets no change; a view of a binding now issues roots for its records, as a view of a resolved target did.
