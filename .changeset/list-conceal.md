---
'@omniviewdev/runtime': patch
---

A resources or object reader can ask the host to cover what may be secret (`BindingProjection.conceal`): the value is left out of the record and named in `HostRecord.covered`. The list of a custom type asks for it.
