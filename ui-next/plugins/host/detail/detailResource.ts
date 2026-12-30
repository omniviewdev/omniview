import type { PageHeaderCommands, PageHeaderProps, PageOperation } from '@omniviewdev/kit';
import type {
  ContributionV1,
  DetailPageViewV1,
  DetailSource,
  ScopeSelectionV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { PageTab, Route, TabId, TabsStore } from '../../../shell';
import type { TabRoute } from '../../../shell/core/tabs';
import { useActionHeader } from '../actions/header';
import type { WindowActionHost } from '../actions/host';
import { useDetailActionPage } from '../actions/pages';
import { HOST_DELETE_ENTRY } from '../actions/types';
import type { PluginEntry } from '../../loader/pluginStore';
import type { ConnectionNames } from '../../../shell/connections/connectionName';
import { useMenuNotice } from './pageMenus';
import { useGuardedHeader } from './pageFailures';
import type { RelationshipsSource } from '../relationships/port';
import { deleteIdentity, type ResourceDeletes, type BindPageDelete } from './resourceDelete';
import type { ScopeSelectionStore } from '../scopes';

// What a page of one object does with the object it shows, whoever drew it: a plugin's detail page and the host's own page of an object run the actions, the Delete and the links of the object through here.

type Reference = DetailPageViewV1['resourceReference'];

const idle = () => () => undefined;

const DELETE_PENDING: PageOperation = {
  title: 'Delete resource',
  state: 'running',
  text: 'Deletion requested',
  progress: 'indeterminate',
};
const DELETE_RUNNING: PageOperation = { ...DELETE_PENDING, text: 'Deleting' };

/** The host's own delete, as its catalog lists it now: what Delete is called and looks like, and whether any page offers one. */
export function useHostDeleteEntry(actions: Pick<WindowActionHost, 'subscribe' | 'store'>) {
  return useSyncExternalStore(actions.subscribe, () => actions.store.hostEntry(HOST_DELETE_ENTRY));
}

export type DetailCommandsOptions = {
  readonly actions: WindowActionHost;
  readonly entry: PluginEntry & { readonly phase: 'ready'; readonly contribution: ContributionV1 };
  readonly tabId: TabId;
  readonly location: PageTab['location'];
  readonly connection: string | undefined;
  readonly selection: ScopeSelectionStore | undefined;
  readonly chosen: readonly ScopeSelectionV1[] | undefined;
  readonly deletes: ResourceDeletes;
  readonly bind: BindPageDelete;
};

/** What the header of a page of one object runs on it, and what the page says while a delete of it is on its way or once it is gone. */
export type DetailCommands = {
  readonly guardedCommands: PageHeaderCommands | undefined;
  readonly menuRevision: PageHeaderProps['menuRevision'];
  readonly onMenuNotice: (title: string) => void;
  readonly source: DetailSource;
  readonly gone: boolean;
  /** Whether a delete of the object was asked for in this window. */
  readonly requested: boolean;
  readonly operationFallback: PageOperation | undefined;
};

/** `evidence` is the page's view of its object: the plugin's own, or the host's for its page. `bind` is the page's Delete binding (`usePageResourceDelete`). */
export function useDetailCommands(
  {
    actions,
    entry,
    tabId,
    location,
    connection,
    selection,
    chosen,
    deletes,
    bind,
  }: DetailCommandsOptions,
  evidence: DetailPageViewV1,
): DetailCommands {
  const { source, resourceReference } = evidence;
  const key = useMemo(
    () => (resourceReference === undefined ? undefined : deleteIdentity(resourceReference)),
    [resourceReference],
  );
  const [lastKey, setLastKey] = useState(key);
  if (key !== undefined && key !== lastKey) {
    setLastKey(key);
  }

  const identity = key ?? lastKey;
  const requested = useSyncExternalStore(
    identity === undefined ? idle : deletes.subscribeReceipts,
    () =>
      connection !== undefined &&
      identity !== undefined &&
      deletes.wasRequested(entry, connection, identity),
  );
  const running = useSyncExternalStore(
    identity === undefined ? idle : deletes.subscribeReceipts,
    () =>
      connection !== undefined &&
      identity !== undefined &&
      deletes.isRunning(entry, connection, identity),
  );
  const { refresh, state, view } = source;
  const { header, readDisplayed } = useDetailActionPage(
    { actions, entry, tabId, location, connection, selection, chosen },
    evidence,
  );
  useLayoutEffect(() => {
    bind(
      state.kind === 'ready' && view !== undefined
        ? { scope: chosen, key, refresh, readDisplayed }
        : null,
    );
  }, [bind, evidence, state.kind, view, chosen, key, refresh, readDisplayed]);
  const own = useGuardedHeader(view?.commands, entry.id);
  // The header's menus are of the object: they stay through its versions, and end when it is another one or no longer this page's to read.
  const menuRevision = JSON.stringify([
    entry.generation,
    connection,
    identity,
    state.kind === 'not-found' || state.kind === 'denied',
  ]);
  const onMenuNotice = useMenuNotice();
  const guardedCommands = useActionHeader(
    own,
    'instance',
    header?.target,
    header?.capture ??
      (() => {
        onMenuNotice('Still reading. Nothing was done.');
        return undefined;
      }),
    state.kind === 'not-found',
    state.kind === 'ready' ? menuRevision : undefined,
  );
  const gone = requested && state.kind === 'not-found';
  return {
    guardedCommands,
    menuRevision,
    onMenuNotice,
    source: gone ? { ...source, state: { ...state, title: 'Resource no longer exists' } } : source,
    gone,
    requested,
    operationFallback:
      requested && !gone && view !== undefined
        ? DELETE_PENDING
        : running && view !== undefined
          ? DELETE_RUNNING
          : undefined,
  };
}

/** What the contributors to a page of an object read of its links, over the one watch the Relationships section follows: nothing while the page names no object, or the window has no hub to read. */
export function linkedPageOf(
  plugin: string,
  connection: string | undefined,
  reference: Reference,
  relationships: RelationshipsSource | undefined,
  names: ConnectionNames,
  tab: TabId,
) {
  return relationships === undefined || connection === undefined || reference === undefined
    ? undefined
    : {
        subject: { plugin, connection, reference },
        relationships,
        names,
        // The object as the header's menu names it, to the items that open what is linked to it.
        menu: { plugin, connection, reference: () => reference, tab },
      };
}

/** Where a page of an object goes once that object is deleted: the list of its type, in the tab and at the route the page stands at. */
export type DeletedPage = {
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  readonly route: TabRoute;
  /** `undefined` where the type has no list to go to. */
  readonly list: Route | undefined;
};

/**
 * The page on which a delete was asked for leaves for its list once the object is gone: there is nothing left to see on it. Where the person came from that list they go back to it as they left it; else the list takes
 * the page's place. A person who left the page meanwhile is not moved, and a page that is opened for an object already deleted stays as it is.
 */
export function useReturnOnceDeleted(
  requested: boolean,
  gone: boolean,
  { tabs, tabId, route, list }: DeletedPage,
) {
  const [openedRequested] = useState(requested);
  const left = useRef(false);
  // The cleanup runs where the page is hidden or taken down with the delete still on its way.
  useLayoutEffect(() => {
    if (!requested || openedRequested) {
      return;
    }

    return () => {
      left.current = true;
    };
  }, [requested, openedRequested]);
  useEffect(() => {
    const now = tabs.getSnapshot();
    const tab = now.tabs[tabId];
    // Unsaved text on the page would be asked about, and the person asked for no leaving.
    if (
      !gone ||
      openedRequested ||
      left.current ||
      list === undefined ||
      now.active !== tabId ||
      tab?.location.route !== route ||
      tab.flags.unsaved
    ) {
      return;
    }

    const before = tab.history.entries[tab.history.index - 1];
    // One page lists many types and connections: its parameters say which.
    if (
      before !== undefined &&
      before.kind !== 'extension-view' &&
      before.plugin === list.plugin &&
      before.contribution === list.contribution &&
      Object.entries(list.params).every(([name, value]) => before.params[name] === value)
    ) {
      tabs.back(tabId);
    } else {
      tabs.navigate(tabId, { route: list }, { history: 'replace', source: 'page' });
    }
  }, [gone, openedRequested, tabs, tabId, route, list]);
}
