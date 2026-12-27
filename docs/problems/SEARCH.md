# Searching problems

A query is words and keys separated by white space, at most 2 KiB and 32 terms. A word is found in what a row shows,
its label, sentence, source, target and connection name, whatever its case. `"two words"` is found as written. `-` before a word, a phrase or a key leaves out what has it.

| Key | Holds a row whose |
| --- | --- |
| `is:` | state is `open`, `suppressed`, `snoozed` or `resolving`, or which is `flapping`, `stale` or `unknown`; `symptom` has a cause, and `root` is a cause and has none |
| `caused-by:` | cause, at any step up its chain, has a name that holds the value |
| `severity:` | severity is `trace`, `debug`, `info`, `warning`, `error` or `fatal`; also `>=`, `>`, `<=`, `<` |
| `category:` | category is the value |
| `class:` | class matches the value, where `*` is any characters and `?` is one |
| `check:` | check is the value |
| `source:` | producer (`checks`, `connections`, `alerts`, `devtools`) or source name is the value |
| `plugin:` | plugin has this id |
| `connection:` | connection has this id or name |
| `kind:` | subject has this type id, or the type is called this: its display name or a short name, singular or plural. A row that gives the id only is found by the id's last part, singular or plural |
| `name:` | target's name holds the value |
| `scope.<dimension>:` | scope has this value in the dimension |
| `label.<key>:` | label of that key is the value |
| `since:` | last sighting is at or after the time |
| `until:` | first sighting is at or before the time |
| `count:` | count is the value; also `>=`, `>`, `<=`, `<` |

A time is RFC 3339, a date (`2026-03-10`, the whole of that day where you are), or how long ago: `30m`, `3h`, `2d`, `1w`.

One key given twice holds either value (`severity:error severity:fatal`). Different keys all hold. Comparisons, `since` and
`until` each hold by themselves (`severity:>=warning severity:<fatal`). Of `is:`, the states `open`, `suppressed`,
`resolving` and `snoozed` hold either; `stale`, `unknown`, `flapping`, `root` and `symptom` each hold.

## Causes

For a window that asks for causes, a problem that has one is counted under it: the list shows the cause, with the
number of problems under it, and asks for those when it is opened. A search narrows what is under a cause as it narrows the list. Where the cause does
not match, is snoozed, suppressed or not yours to see, the problems under it are rows of their own.

A cause that is no problem of its own, such as a thing that several problems name as missing, is found by its own words:
its name and its kind. It is a row then also where none of the problems under it matches, and it is a `root`.

While a list is on screen, nothing in it moves: a problem that was a row stays one, also where a cause for it has
appeared since. The new cause is a row of its own, which counts and opens what is under it now.

A key that is not in the table is refused. To search for text with a colon in it, quote it: `"main.go:12"`.
