import { HoverCardHost, type HoverCardContent } from '@omniviewdev/kit';
import { useCallback, type ReactNode } from 'react';
import { useMaybePanel } from './context';
import { SessionCard } from './SessionCard';
import { sessionName } from './words';

/**
 * The window's hover host. Its optional resolver answers the legacy session tab keys (ch16 SCD1); other previews bind through the host's context.
 * The session card content subscribes to its own session, and a key with no visible session has no card.
 */
export function SessionCards({ children }: { readonly children: ReactNode }) {
  const store = useMaybePanel()?.store;
  const render = useCallback(
    (key: string): HoverCardContent | undefined => {
      const item = store?.selectors.sessionItem(store.getSnapshot(), key);
      return item === undefined
        ? undefined
        : { label: `${sessionName(item)}, details`, content: <SessionCard id={key} />, announce: `${item.name}. Press Down Arrow to reach its actions.` };
    },
    [store],
  );
  return <HoverCardHost render={store === undefined ? undefined : render}>{children}</HoverCardHost>;
}
