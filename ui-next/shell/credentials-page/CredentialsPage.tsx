import type { PageHeaderCommands } from '@omniviewdev/kit';
import { useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import type { ConnectionsState } from '../connections/types';
import { type HostPageDefinition, type HostPageProps } from '../hostPages';
import { HOST_PLUGIN } from '../hostPages';
import { pageMemoryOf, usePageMemory } from '../pageMemory';
import { isPlainObject } from '../core/tabs/json';
import { useMaybeNotices } from '../notices/context';
import { BindSheet, type BindMode } from './BindSheet';
import { revocationNotice } from './core/revocations';
import type { CredentialsClient } from './core/types';
import { ENTRY, ISSUED, PAGE, SLOTS } from './core/words';
import { ConnectionsView } from './ConnectionsView';
import { CredentialMotion } from './CredentialState';
import { CredentialsList } from './CredentialsList';
import styles from './CredentialsPage.module.css';
import { Detail } from './Detail';
import { EntrySheet, type EntryMode } from './EntrySheet';
import { useCredentials } from './hooks';
import { IssuedSheet } from './IssuedSheet';
import { MarksProvider, usePluginMarks } from './marks';
import { ResetDialog } from './ResetDialog';
import { RevocationBanner, RevocationsSheet } from './Revocations';
import { createRailBadge } from './railBadge';
import { StatePanel } from './StatePanel';
import {
  createCredentialsStore,
  type ConnectionSource,
  type CredentialsStore,
  type Schedule,
} from './store';

// The Credentials page of the host: every credential of every credential-capable plugin, the ones that were entered and the ones a plugin issues, what state each is in, and which connections use it. The list is the host's list page, with the filter bar the
// plugins' resource lists have, and the detail is the quick-view panel of the window's other pages; when there is no list to draw (the store cannot be used, nothing is there yet) the main area is one centred panel and the detail goes. This page READS, RESETS the store behind a typed confirmation where only a reset ends its state, and changes one credential at a time behind a form or a
// confirmation of its own (enter, replace, rename, delete) and one binding at a time behind the form of its own (bind, change, clear: it applies at the next start unless the person chooses to restart the connection): no secret comes back from the host (the service answers metadata only; what a person types goes in the one call that keeps it). The page keeps its store (`store.ts`) for as long as the tab lives, and the store listens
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
const NONE: ConnectionsState = { loaded: true, read: new Set(), failed: false, connections: [] };
const NO_CONNECTIONS: ConnectionSource = {
  subscribe: () => () => undefined,
  getSnapshot: () => NONE,
  refresh: async () => undefined,
};

/** The two sides of the same facts: the credentials, and the slots of each connection. */
type View = 'credentials' | 'connections';

/** The side a tab's memory says the page is on: the credentials, unless the person went to the connections. */
const viewOf = (kept: unknown): View =>
  isPlainObject(kept) && kept.view === 'connections' ? 'connections' : 'credentials';

/** The tab's memory with the side set; every other member of it (the list's own: its search, its filters, its scroll) is kept. */
const withView = (kept: unknown, view: View): Record<string, unknown> => ({
  ...(isPlainObject(kept) ? kept : {}),
  view,
});

function CredentialsPageBody({
  tabs,
  tabId,
  store,
}: Pick<HostPageProps, 'tabs' | 'tabId'> & { readonly store: CredentialsStore }) {
  const snapshot = useCredentials(store);
  const memory = usePageMemory(tabs, tabId);
  const [asking, setAsking] = useState(false);
  const [entry, setEntry] = useState<EntryMode | undefined>(undefined);
  const [binding, setBinding] = useState<BindMode | undefined>(undefined);
  // The issued sheet is open when this is a text: the key of the issuer the gallery chose, or empty where the person chooses it there.
  const [issuing, setIssuing] = useState<string | undefined>(undefined);
  // The sheet that lists the leases that are not revoked yet is open when this is true: the page's notice opens it.
  const [listing, setListing] = useState(false);
  // Which side the page is on is kept in the tab's memory, with what else the lists keep there, so that the page's own entry (the rail's key) can take it back to the credentials: the page opens on the credentials.
  const side = useSyncExternalStore(tabs.subscribe, () => viewOf(memory.read()));
  const { body } = snapshot;
  // What is not revoked yet, said over the list: only where there is a list to say it over.
  const notice = body.kind === 'list' ? revocationNotice(snapshot.revocations.entries) : undefined;
  // The dialog is open while the person is asked, and only where a reset may be made (a state that only a reset ends, or a reset that failed), and while the reset runs, whatever the host says of the store meanwhile: it goes when the reset ended (the main area
  // says how). Confirming hands the dialog to the store's `resetting`, so that it never shows its question again between the two.
  const dialog = snapshot.resetting || (asking && snapshot.canReset);
  const ask = (): void => {
    setAsking(true);
  };

  // The gallery's cards and the issued sheet are made of what the plugins declare: what a plugin could not say when it was asked is asked again as either opens.
  const openNew = useCallback((): void => {
    void store.declareMissing();
    setEntry({ kind: 'create' });
  }, [store]);
  const openIssued = useCallback((): void => {
    void store.declareMissing();
    setIssuing('');
  }, [store]);
  // A new credential needs a store that can be used and a running plugin that keeps credentials, and so does a new issued one.
  const newReason =
    snapshot.status?.usable === false
      ? ENTRY.unusable
      : snapshot.offering.length === 0
        ? ENTRY.noPlugin
        : undefined;

  const showCredentials = useCallback((): void => {
    memory.write(withView(memory.read(), 'credentials'));
  }, [memory]);
  const showConnections = useCallback((): void => {
    memory.write(withView(memory.read(), 'connections'));
  }, [memory]);
  // The header's commands, with the list and beside a panel that keeps them: a new credential (filled), a new issued one (both say why where they cannot be made), and the connections' side.
  const commands = useMemo<Pick<PageHeaderCommands, 'primary' | 'secondary'>>(
    () => ({
      primary: {
        id: 'new-credential',
        label: ENTRY.create.title,
        icon: 'plus',
        onSelect: openNew,
        disabledReason: newReason,
      },
      secondary: [
        {
          id: 'new-issued',
          label: ISSUED.open,
          icon: 'plus',
          onSelect: openIssued,
          disabledReason: newReason,
        },
        { id: 'connections', label: SLOTS.open, icon: 'plug', onSelect: showConnections },
      ],
    }),
    [openNew, newReason, openIssued, showConnections],
  );
  // A panel keeps them where the store can be used and there is something to do: the panel of a store with nothing in it is where the first credential is made. A store that is locked, damaged or has no keychain keeps its Refresh only.
  const withCommands =
    snapshot.status?.usable === true && body.kind === 'panel' && body.panel.commands;

  return (
    <div className={styles.page} data-cu-page="" data-cu-body={body.kind}>
      {side === 'connections' && (body.kind === 'list' || withCommands) ? (
        <ConnectionsView
          snapshot={snapshot}
          store={store}
          memory={memory}
          onBind={setBinding}
          onCredentials={showCredentials}
        />
      ) : (
        <>
          <div
            className={styles.list}
            data-ov-area="content"
            data-cu-part="list"
            data-cu-body={body.kind}
            data-cu-notice={notice === undefined ? undefined : ''}
          >
            {notice === undefined ? null : (
              <RevocationBanner
                notice={notice}
                onShow={() => {
                  setListing(true);
                }}
              />
            )}
            {body.kind === 'panel' ? (
              <StatePanel
                panel={body.panel}
                store={store}
                reading={snapshot.reading}
                onReset={ask}
                onNew={newReason === undefined ? openNew : undefined}
                commands={withCommands ? commands : undefined}
              />
            ) : (
              <CredentialsList
                snapshot={snapshot}
                store={store}
                memory={memory}
                commands={commands}
              />
            )}
          </div>
          {body.kind === 'panel' ? null : (
            <Detail
              row={snapshot.selected}
              store={store}
              revocations={snapshot.revocations}
              onEntry={setEntry}
              onBind={setBinding}
              onIssued={openIssued}
            />
          )}
        </>
      )}
      {dialog ? (
        <ResetDialog
          revocations={snapshot.revocations}
          usable={snapshot.status?.usable === true}
          pending={snapshot.resetting}
          onCancel={() => {
            setAsking(false);
          }}
          onConfirm={() => {
            void store.reset();
            setAsking(false);
          }}
        />
      ) : null}
      {listing ? (
        <RevocationsSheet
          entries={notice?.entries ?? []}
          rows={snapshot.rows}
          settled={snapshot.loaded && !snapshot.reading && snapshot.problems.length === 0}
          onClose={() => {
            setListing(false);
          }}
        />
      ) : null}
      {entry === undefined ? null : (
        <EntrySheet
          mode={entry}
          offering={snapshot.offering}
          declared={snapshot.declared}
          declaredAll={snapshot.declaredAll}
          unread={!snapshot.declaredAll && snapshot.loaded && !snapshot.reading}
          issuers={snapshot.issuers}
          store={store}
          onIssued={(issuer) => {
            setEntry(undefined);
            setIssuing(issuer);
          }}
          onClose={() => {
            setEntry(undefined);
          }}
        />
      )}
      {issuing === undefined ? null : (
        <IssuedSheet
          initialIssuer={issuing}
          offering={snapshot.offering}
          rows={snapshot.rows}
          declared={snapshot.declared}
          declaredAll={snapshot.declaredAll}
          words={snapshot.words}
          store={store}
          onClose={() => {
            setIssuing(undefined);
          }}
        />
      )}
      {binding === undefined ? null : (
        <BindSheet
          mode={binding}
          rows={snapshot.rows}
          connectionsOf={snapshot.connectionsOf}
          store={store}
          onClose={() => {
            setBinding(undefined);
          }}
        />
      )}
    </div>
  );
}

/**
 * The page and the marks of the window's plugins: every part of the page draws a plugin by the mark the rail draws for it (read from the window's plugin store), and one the store does not list, a backend with no interface, by what its manifest declares (read with
 * the page's own list of plugins).
 */
function CredentialsPageView(props: HostPageProps & { readonly deps: CredentialsPageDeps }) {
  // How a change the host made ended is said in a short confirmation, a toast of the window's own: the sheet closes and the list and the header stay as they were. The window's notices are one object for as long as the window lives, and the store is made once with them.
  const notices = useMaybeNotices();
  const { deps, connections } = props;
  const [store] = useState(() =>
    createCredentialsStore({
      client: deps.client,
      connections: connections?.store ?? NO_CONNECTIONS,
      schedule: deps.schedule,
      announce: (outcome) => {
        notices?.store.notify({
          severity: outcome.severity,
          title: outcome.title,
          detail: outcome.line,
          initiator: 'user',
        });
      },
    }),
  );
  const snapshot = useCredentials(store);
  const marks = usePluginMarks(props.plugins, snapshot.declaredMarks);
  return (
    <MarksProvider value={marks}>
      <CredentialMotion value={snapshot.stale ? 'still' : 'auto'}>
        <CredentialsPageBody tabs={props.tabs} tabId={props.tabId} store={store} />
      </CredentialMotion>
    </MarksProvider>
  );
}

/** The Credentials page over `deps`: the host page the window registers (`registerHostPage`). Its palette command, "Credentials", and its entry in the rail's bottom group come from the registry. */
export function createCredentialsPage(deps: CredentialsPageDeps): HostPageDefinition {
  return {
    id: CREDENTIALS_PAGE,
    title: PAGE.title,
    icon: 'key-round',
    layout: 'split',
    // The rail's bottom group (CU7): the page is one click from every window.
    // The count of what needs a person, made for the window and not from the page's store: the rail is on screen when the page is not (`railBadge.ts`).
    rail: {
      order: 0,
      badge: ({ connections }) =>
        createRailBadge({
          client: deps.client,
          connections: connections?.store ?? NO_CONNECTIONS,
          schedule: deps.schedule,
        }),
    },
    // The key that names the page, pressed while the page is on its Connections side, is the page's front again.
    opened: (tabs, tab) => {
      // The page is being opened in this tab now, so its memory is the current one.
      const memory = pageMemoryOf(tabs, tab, () => true);
      if (viewOf(memory.read()) !== 'credentials') {
        memory.write(withView(memory.read(), 'credentials'));
      }
    },
    Page: (props) => <CredentialsPageView {...props} deps={deps} />,
  };
}
