import type { TabsState, TabsStore } from '../../../shell/core/tabs';

/** What a tab made since `before` is said with, where the person did not see it take the place of the page: beside a tab that keeps its page, or behind the one on screen. */
function saidOf(
  called: (id: string) => string,
  before: TabsState,
  now: TabsState,
  id: string,
): string | undefined {
  const tab = now.tabs[id];
  if (!tab || before.tabs[id]) {
    return undefined;
  }

  const title = called(id);
  const from = tab.beside === 'pins' ? before.active : tab.beside;
  const kept = from === undefined || from === null ? undefined : now.tabs[from];
  if (from !== null && from !== undefined && kept !== undefined) {
    return tab.beside === 'pins'
      ? `${called(from)} is pinned. ${title} opened beside it`
      : `Your edit to ${called(from)} stays in its tab. ${title} opened beside it`;
  }

  return now.active === null || now.active === id ? undefined : `${title} opened in a new tab`;
}

/** Says, once and politely, the tabs that open where the person is not looking. Returns what ends it. */
export function sayNewTabs(tabs: TabsStore, say: (words: string) => void): () => void {
  const called = (id: string) => tabs.selectors.identity(tabs.getSnapshot(), id)?.shortTitle ?? '';
  let before = tabs.getSnapshot();
  return tabs.subscribe(() => {
    const now = tabs.getSnapshot();
    const was = before;
    before = now;
    if (now.order === was.order) {
      return;
    }

    for (const id of now.order) {
      const words = saidOf(called, was, now, id);
      if (words !== undefined) {
        say(words);
      }
    }
  });
}
