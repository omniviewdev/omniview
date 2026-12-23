---
'@omniviewdev/kit': minor
---

A log feed line may give its time as `atUs`, microseconds since the Unix epoch, which `LogView` then orders by, shows and copies. `LogView` holds at most 32 Mi characters of line text and counts what that drops. `SensitiveValue` writes sizes as the kit's other amounts of bytes (`1,023 B`).
