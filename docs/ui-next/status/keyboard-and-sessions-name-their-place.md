# Status: the keyboard and the sessions name their place (grouping bugs G3, G4, G5, G13)

- Worktree: `~/Repos/omniviewdev/worktrees/session-place`, branch `fix/keyboard-and-sessions-name-their-place`, base cef33a5a; joined with three sibling changes on `fix/tab-is-the-place`.
- Goal: rule A, the active tab alone says where you are. The bottom panel is the window's, so its sessions name their connection; the keyboard goes with the person; nothing late takes the screen.

## Log

- 2026-12-27 G3: `enterPage` is the person's own move to a page, `usePageEntry` the page that arrives. The tab chords and the palette's rows use the first.
- 2026-12-27 G4: `sessionItem(state, id, page)`: a session names its connection (`Session.context`, the host's word) unless the page is in the same one and the strip spans no second. Short tab labels keep it. The seam's locator of the Logs tab takes the name with the connection.
- 2026-12-27 G5: a tab that is not on screen shows no other tab (`navigate`), every later open says where it was asked for (`follow`), and what a change of connection leaves undone is a notice.
- 2026-12-27 G13: the scope track keeps its size; in it the connection gives way last, and a name is cut in its middle (`CutName`, over `splitTitle`), as a session's connection is. Measured with the two stylesheets alone in WebKit and Chromium: at 288 px and at 256 px `staging-cluster` is whole beside a cut namespace.
- 2026-12-27 after the attack on the running app: a change of connection belongs to the page it was asked on (tab, place and visit). A move of the person or a newer choice ends it, the connection the tab is in included; what ends late, or fails late, is a notice. The picker's face says "Connecting to <name>" meanwhile. The header splits short names too. The shell probe and the seam (`scope`, `session`, `connections`) read the new drawing.
- 2026-12-27 long names (N2, N3 of the real app round): `cutNames` cuts a name of over 24 characters in a session tab, and of a qualifier of over 7 in a page tab what is drawn at any width, so that no two of a strip are drawn alike. A session tab is bounded, the end of the selected one is always in view, and the list of all tabs is the session strip's too (`StripList`).
- 2026-12-28 after the attack: a cut that could be read as another name of the strip is drawn with the code of its key (`cutNames`), so no text passes from one connection to another that was open with it, whatever is moved or closed. After one has closed, one opened later may be drawn as it was: nothing remembers. A place of several parts is cut part by part (`cutPlaces`): a connection has one code, that of its label, in every namespace, and the namespace is read beside it.
- Not run: the native window.
