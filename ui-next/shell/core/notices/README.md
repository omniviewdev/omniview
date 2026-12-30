# Notification model

The store supplies notifications to the bell, toasts and notification centre. Runs come from the host's durable activity feed, which keeps them and their read mark. The store draws them beside its own records and saves nothing of them (see Runs). It can still read legacy operation history from saved notices.

```ts
import { createNoticesStore } from './notices';

const store = createNoticesStore({
  initial,
  open,
  run,
  availability,
  commandAvailability,
  current,
  inline,
  announce,
  pluginName,
  openCenter,
});
const plugin = store.forSource('cloud'); // what a plugin is handed: its source is baked in
plugin.notify({ title: 'Connection needs attention', severity: 'warning' });
```

## The snapshot

`store.getSnapshot()` is always current and immutable. A part of it that did not change is the **same object**, so `useSyncExternalStore` selectors and `React.memo` need no comparison of their own.

| Slice    | What it is                                                                                                         |
| -------- | ------------------------------------------------------------------------------------------------------------------ |
| `recent` | notices and restored operation history, newest first (the centre orders them by `byNeed` when it opens)            |
| `counts` | notification counts, including unread                                                                              |
| `bell`   | the unread count and the worst unread severity (QA-SF-13)                                                          |
| `toasts` | `{ items, paused, suspended }`: at most three items, the two newest and a summary above them when more are waiting |
| `muted`  | the sources that are muted, and until when                                                                         |
| `undo`   | what a Clear removed, for ten seconds                                                                              |

Listeners are told at most once a frame (16 ms): the first change after a quiet moment at once, the rest together at the end of the frame. `stats()` counts snapshots, views, folded and rate-limited notices; the performance tests use it.

## The contract a plugin gets

A plugin never creates a store. A source-scoped `Producer` can post a notice or report an error.

```ts
type Producer = {
  readonly source: string; // stamped by the host; a plugin cannot claim another
  notify(spec: NoticeInput): NoticeHandle; // title (<= 80), detail (<= 120), severity, details (<= 8 KiB), key, group, target, actions (<= 4), origin
  fromError(error: unknown, context?: ErrorContext): NoticeHandle | undefined; // the host's `apperror` envelope as a notice; a cancellation is undefined
};
```

- **Actions** can open a route, run a registered command or call the producer's code. The store decides order, primary styling and whether an action is disabled. A notice may offer a Retry callback; this does not retry a durable host operation.
- **Never fails the caller**: bad input is refused with a sentence in `handle.refused` and one `onError` call; nothing throws into a plugin. A handle that outlives its record answers `false`.
- **Dedupe**: `key` is a quiet repeat (one record, counted from the first, no new toast, not news again, for ten minutes); `group` folds within a sliding 60 s window and is news again (it re-raises a toast the user dismissed); an identical message within 60 s folds as a repeat ("Title 3 times").
- **Rate limit**: per source, 5 a second and 20 a minute. What is over goes to **one row for the source** ("Cloud is posting many notifications", a `Mute for 1 hour` action, the folded titles as a log of at most 20 lines).
- **Unload** (`removePlugin(id)`, S88 and PO1): the plugin's callbacks are marked unavailable, its old producers are refused, and its rate bucket is forgotten. A warning toast whose decision is gone becomes timed; an error stays. `forSource(id)` after a reload gives a live producer again; callbacks in old records stay unavailable.
- **Contained code**: an action that throws or rejects is caught and reported. A failure notice is posted; the error's text belongs in diagnostics, not in the toast title.
- **What the host's own failures look like** (`noticeFromHostError`, the one mapping, P5/RC1): only the parsed envelope (`type`, `title`, `status` 100 to 599, `detail` <= 4096) is read; anything else becomes the generic "Operation failed" with none of its text. Title = the class title, detail = the sentence; `UNAUTHORIZED`, `FORBIDDEN`, `INTERNAL` and `PROVIDER_ERROR` keep the host's own text (a caller's `title` and `detail` are ignored for them); `PARTIAL_RESULT` is a warning; a cancellation (`omniview:cancelled`, `CANCELLED`) is `undefined`. Code, request id and suggestions go to diagnostics. `recovery`, `actions` and `instance` are not read.

## Runs

`store.drawRuns(source)` gives the toasts, the list and the bell a second source: the rows of the runs that failed, or that wait for an answer (`shell/activity/notice/source.ts`). A row looks and behaves as a record, and is one only while the source has it.

- Reading, clearing and Undo are asked of the source, and are true once its rows say so. A question is neither read nor cleared, and its toast stays: it goes with its answer, or when the person dismisses the toast.
- A toast comes only with `store.toastRun(id)`. A row alone raises none and says nothing to a screen reader.
- Rows have no limit of rate, do not count against the history, and may ask whatever their source. No plugin is given this: a producer has `notify` and `fromError`.

## Time: toasts, holds, mute

- An error toast stays until the user acts. So does a warning with **any** available action. A warning whose last action becomes unavailable becomes timed. Timed toasts close after **8 s**.
- **Holds** are model inputs: `hold('pointer'|'focus', on)` pauses every clock as one; `hold('modal'|'center', on)` also **suspends** the stack (`items` is empty) and pauses; `hold('yield', on)` is the view saying the stack has no room anywhere and is not drawn: it pauses the clocks and leaves the stack in the list (the view still measures it). Resuming gives each timed toast at least two seconds. **Never lose a message unseen** (the lead's ruling of 2026-11-21): a timed toast that expired while the stack was not drawn would leave the screen without anyone having seen it, so no clock runs while the stack is not drawn (the mock's clocks keep running while its stack yields: a recorded deviation). The notification centre (O1b-2) is where such a message is read afterwards, but it is the person's to open, not the screen's to rely on.
- Reading a record, acting on it, or muting its source drops its toast. `mute(source, until?)` is an hour by default, `'forever'` or a time; it persists.
- **One presenter while the centre is open** (the lead's ruling of 2026-11-21, O1b-2): the centre's list presents every record, so while `hold('center')` is on, **no toast is raised or kept for a record that arrives or changes** (it is in the history at once and is said once through `announce`, as a record without a toast is, S86), and a repeat of a record that had a toast drops it, silently (its row shows the count). A toast that was there before the centre opened waits with the stack and comes back with what it had left (at least two seconds) when the centre closes, unless its record was read meanwhile (the centre reads a row that was in sight for a second, S81; opening or acting on a row reads it at once), and then it does not come back. A modal (the palette) is not this: what arrives while it is open waits and is drawn when it closes (S89a: the records and their actions stay queued). The written rule S89a says "non-modal surfaces do not suspend feedback" (`research/int-ui/16-ide-shell.md:445`); the mock's one-presenter rule says a raised toast is dropped while a centre row of its record is on screen (`shell-notify.js:37`; its code, `presented()` at 1144 and `toastEntries()` at 1154, line 1160, leaves the toast out while the row is on screen): they disagree, and the lead chose one presenter, because the same notice drawn twice at once is noise.
- More than three toasts: the two newest, and a summary (the worst severity of the rest, QA-SF-13). Questions keep the lower places and are folded only with each other, under a summary that cannot be dismissed; the rest always has one place. `showSummary()` calls the host's `openCenter`.

## Persistence

`serialise()` writes the versioned notice history and mutes. `restoreNotices(raw, { now })` validates and bounds that history (500 records and 7 days by default). Legacy operations saved while active return as `unknown`, unread, with no progress or Cancel. Restored records raise no toast or announcement. Callback actions, including a saved Retry, come back disabled. `createNoticesSaver({ store, write })` writes after 400 ms of quiet.

## Live-region rules (S86, S86a, S89a)

The model says **what**; the host's live region only speaks it. There are two channels and a record is never in both.

1. **A record with a toast** is announced by the toast. A `ToastItem` carries `urgent`: `true` only for an error the user caused (assertive, `role="alert"`); everything else is polite (`role="status"`). The toast's text is the record's title and detail, once; the clock pausing, the stack reflowing and the summary updating say nothing.
2. **A new unmuted notice without a toast** goes through `announce(text, { urgent })`. Repeats and restored history are silent.
3. **The bell** is a count, never announced. **The summary toast** is one polite announcement when it appears, and not on its updates.
4. **Focus** is never moved by the model. A toast's action is a button the view makes focusable; `hold('focus', true)` tells the model that focus is inside.
