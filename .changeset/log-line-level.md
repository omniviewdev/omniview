---
"@omniviewdev/runtime": minor
---

Breaking: `LogLevel` of `@omniviewdev/runtime/ui/v2` (how serious a line of a log session is, as the backend says, `fatal` included) is `LogLineLevel`. The kit has a `LogLevel` of its own, the levels its log view tells apart, which has no `fatal`: the two packages gave one name to two types, and no type name is now exported by both. A plugin that names the runtime's `LogLevel` names `LogLineLevel`; `LogLine.level` is typed by it.
