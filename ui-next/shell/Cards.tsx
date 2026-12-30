import { HoverCardHost, type HoverCardContent } from '@omniviewdev/kit';
import { useCallback, type ReactNode } from 'react';
import type { TabsStore } from './core/tabs';
import { useMaybePanel } from './panel/context';
import { pageContextOf } from './panel/hooks';
import { SessionCard } from './panel/SessionCard';
import { sessionName } from './panel/words';
import { TabCard } from './tabs/TabCard';
import { TAB_CARD_PREFIX } from './tabs/words';

/**
 * The window's one hover host, and what it opens a card of: a tab of the strip (a key made by `tabCardKey`) and a session tab of the panel (its id, ch16 SCD1). Each card's content subscribes to its own tab or session, and a key that
 * names none has no card. The host is above the shell's providers, so what a card needs of the model it is handed here.
 */
export function Cards({
  tabs,
  children,
}: {
  readonly tabs: TabsStore;
  readonly children: ReactNode;
}) {
  const panel = useMaybePanel()?.store;
  const render = useCallback(
    (key: string): HoverCardContent | undefined => {
      if (key.startsWith(TAB_CARD_PREFIX)) {
        const id = key.slice(TAB_CARD_PREFIX.length);
        const item = tabs.selectors.stripItem(tabs.getSnapshot(), id);
        return item === undefined
          ? undefined
          : { label: `${item.identity.name}, details`, content: <TabCard store={tabs} id={id} /> };
      }

      const item = panel?.selectors.sessionItem(panel.getSnapshot(), key, pageContextOf(tabs));
      return item === undefined
        ? undefined
        : {
            label: `${sessionName(item)}, details`,
            content: <SessionCard id={key} />,
            announce: `${item.name}. Press Down Arrow to reach its actions.`,
          };
    },
    [tabs, panel],
  );
  return <HoverCardHost render={render}>{children}</HoverCardHost>;
}
