import { useMemo, useState } from 'react';
import type { ConnectionsState } from '../../plugins/host/connections';
import { HOST_PLUGIN, type HostPageDefinition, type HostPageProps } from '../../plugins/host/hostPages';
import { pageMemoryOf } from '../../plugins/host/pageMemory';
import type { CredentialsClient } from './core/types';
import { PAGE } from './core/words';
import { CredentialsList } from './CredentialsList';
import styles from './CredentialsPage.module.css';
import { Detail } from './Detail';
import { useCredentials } from './hooks';
import { StatePanel } from './StatePanel';
import { createCredentialsStore, type ConnectionSource, type Schedule } from './store';

// The Credentials page of the host: every credential of every credential-capable plugin, the ones that were entered and the ones a plugin issues, what state each is in, and which connections use it. The list is the host's list page, with the filter bar the
// plugins' resource lists have, and the detail is the quick-view panel of the window's other pages; when there is no list to draw (the store cannot be used, nothing is there yet) the main area is one centred panel and the detail goes. This slice only
// READS: nothing on the page creates, replaces, renames, deletes, binds or clears a credential, and no secret reaches it (the service answers metadata only). The page keeps its store (`store.ts`) for as long as the tab lives, and the store listens
// to the host only while the page is on screen.

/** The id of the page in a route: `{ plugin: 'host', contribution: 'credentials' }`. */
export const CREDENTIALS_PAGE = 'credentials';
export const CREDENTIALS_ROUTE = { plugin: HOST_PLUGIN, contribution: CREDENTIALS_PAGE } as const;

/** What the page reads of the host. The real one is `service.ts`; a test or a probe gives the in-memory one (`testing.ts`). */
export type CredentialsPageDeps = {
  readonly client: CredentialsClient;
  /** Runs a callback after a delay, for the page's two waits (the burst of events, the read that waits on the keychain). Default: the platform's timers. */
  readonly schedule?: Schedule | undefined;
};

/** What a window with no connection API reads: nothing, ever. */
const NONE: ConnectionsState = { loaded: true, failed: false, connections: [] };
const NO_CONNECTIONS: ConnectionSource = { subscribe: () => () => undefined, getSnapshot: () => NONE };

function CredentialsPageView({ tabs, tabId, connections, deps }: HostPageProps & { readonly deps: CredentialsPageDeps }) {
  const [store] = useState(() => createCredentialsStore({ client: deps.client, connections: connections?.store ?? NO_CONNECTIONS, schedule: deps.schedule }));
  const snapshot = useCredentials(store);
  const memory = useMemo(() => pageMemoryOf(tabs, tabId), [tabs, tabId]);
  const { body } = snapshot;
  return (
    <div className={styles.page} data-cu-page="" data-cu-body={body.kind}>
      <div className={styles.list} data-cu-part="list" data-cu-body={body.kind}>
        {body.kind === 'panel' ? <StatePanel panel={body.panel} store={store} reading={snapshot.reading} /> : <CredentialsList snapshot={snapshot} store={store} memory={memory} />}
      </div>
      {body.kind === 'panel' ? null : <Detail row={snapshot.selected} store={store} />}
    </div>
  );
}

/** The Credentials page over `deps`: the host page the window registers (`registerHostPage`). Its palette command, "Credentials", comes from the registry. */
export function createCredentialsPage(deps: CredentialsPageDeps): HostPageDefinition {
  return {
    id: CREDENTIALS_PAGE,
    title: PAGE.title,
    icon: 'key-round',
    layout: 'split',
    Page: (props) => <CredentialsPageView {...props} deps={deps} />,
  };
}
