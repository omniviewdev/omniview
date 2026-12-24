# CUP3 · A list page can leave its header quiet after a Refresh that ended well

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-polish`, branch `feat/credentials-page-quiet-refresh`, stacked on `feat/credentials-page-refusal` (CUP2, PR #1000). PR: <https://github.com/omniviewdev/omniview/pull/1001> (non-draft).

The Credentials page said "Updated" in its header after Refresh, for a moment, beside a list that already says its own state (the countdowns, the times, the footer). The notice is the shared list page's acknowledgement of a person's Refresh (`ui-next/page/useRefreshFeedback.ts`), drawn for every list.

## What changes

- **Shared files** (additive; the default is unchanged, so no other list changes): `ui-next/page/definition.ts` (`ListPageDefinition.refreshNotice?: 'updated' | 'none'`), `ui-next/page/ListPage.tsx` (passes it to the hook), `ui-next/page/useRefreshFeedback.ts` (option `acknowledge`, default `true`) and its test. With `none`, the slot says "Refreshing…" while the read runs and "Refresh did not finish" (with Retry) for a failure, as every list does, and says nothing when it ended well; the polite announcement of the end is kept.
- The Credentials page's definition asks for `none` (`CredentialsList.tsx`); its test fails with the option off.

## What ran

`vitest run ui-next/page ui-next/shell/credentials-page`: 33 files, 687 tests pass. The page test fails when the definition says `updated`. Both `tsc` projects and `eslint ui-next/page ui-next/shell/credentials-page --report-unused-disable-directives`: exit 0.

## Not verified

Not run in a window: the header's slot is the shared page's, and the probe does not draw a Refresh.
