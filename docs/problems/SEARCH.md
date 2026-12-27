# Searching problems

A query is words and keys separated by white space, at most 2 KiB and 32 terms. A word is found in what a row shows,
its label, sentence, source, target and connection name, whatever its case. `"two words"` is found as written. `-` before a word, a phrase or a key leaves out what has it.

| Key | Holds a row whose |
| --- | --- |
| `is:` | state is `open`, `suppressed`, `snoozed` or `resolving`, or which is `flapping`, `stale`, `unknown` or a `note`; `symptom` has a cause, and `root` is a cause and has none |
| `caused-by:` | cause, at any step up its chain, has a name that holds the value |
| `severity:` | severity is `trace`, `debug`, `info`, `warning`, `error` or `fatal`; also `>=`, `>`, `<=`, `<` |
| `category:` | category is the value |
| `class:` | class matches the value, where `*` is any characters and `?` is one |
| `check:` | check is the value |
| `source:` | producer (`checks`, `connections`, `alerts`, `devtools`, `actions`) or source name is the value |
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
`resolving` and `snoozed` hold either; `stale`, `unknown`, `flapping`, `root`, `symptom` and `note` each hold.

A note is a row of severity `info` that could be evaluated: what may break later, or what is weakly secured. It is no
problem. It is not counted, the list leaves it out while nothing is searched, and it is not listed once it resolves. The
`info` chip of the list shows the notes, also those that are stale, with the number of rows that it lists, and among them what was not checked where only notes would have been said. A search that you type finds them as it finds any row.

## Causes

For a window that asks for causes, a problem that has one is counted under it: the list shows the cause, with the
number of problems under it, and asks for those when it is opened. A search narrows what is under a cause as it narrows the list. Where the cause does
not match, is snoozed, suppressed or not yours to see, the problems under it are rows of their own.

Snoozing a cause also snoozes the problems under it, 1,000 at most (past that the cause alone), and the question says
how many. Those that are under it when the question is answered as they were when it was asked are snoozed with it;
failed and stalled runs are left as rows, and so is a problem that comes under the cause later. One that was snoozed
with its cause shows again when it says another thing, gets worse or gets a cause that it did not have. All of them do
when the snooze of the cause ends, when the cause is seen to be well, and when a live connection no longer has it
though all of the cause's type was read: it was deleted or its check turned off, also while Omniview was closed. A
connection that stops, a plugin that stops or crashes, and a type that was read in part or not at all free none of them. After Omniview restarts they are hidden again
from when the cause is listed. Any snooze ends when its problem gets worse.

What resolved together with its cause is one line, with the number that was under it.

A cause that is no problem of its own, such as a thing that several problems name as missing, is found by its own words:
its name and its kind. It is a row then also where none of the problems under it matches, and it is a `root`.

While a list is on screen, nothing in it moves: a problem that was a row stays one, also where a cause for it has
appeared since. The new cause is a row of its own, which counts and opens what is under it now.

The number of the list's tab is the number of rows that the list holds while nothing is searched, those that could not be
evaluated left out, and the number of the chip is the number of rows that the notes are listed in. A cause under which only
notes stand, and that is a note or no problem of its own, is a note. A cause that joins a problem and notes is a problem,
also where the cause itself is of severity `info`, and so is every note between the cause and the problem. The other notes
under it are not counted under it while nothing is searched: they are behind the `info` chip, which names their cause.

A key that is not in the table is refused. To search for text with a colon in it, quote it: `"main.go:12"`.
