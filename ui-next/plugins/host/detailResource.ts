import type { PageHeaderCommands, PageHeaderProps, PageOperation } from '@omniviewdev/kit';
import type { ContributionV1, DetailPageViewV1, DetailSource, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useLayoutEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { PageTab, TabId } from '../../shell';
import { useActionHeader } from './actions/header';
import type { WindowActionHost } from './actions/host';
import { useDetailActionPage } from './actions/pages';
import { HOST_DELETE_ENTRY } from './actions/types';
import type { PluginEntry } from './pluginStore';
import type { ConnectionNames } from './connectionName';
import { useMenuNotice } from './pageMenus';
import { useGuardedHeader } from './pageFailures';
import type { RelationshipsSource } from './relationships/port';
import { deleteIdentity, type ResourceDeletes, type BindPageDelete } from './resourceDelete';
import type { ScopeSelectionStore } from './scopes';

// What a page of one object does with the object it shows, whoever drew it: a plugin's detail page and the host's own page of an object run the actions, the Delete and the links of the object through here.

type Reference = DetailPageViewV1['resourceReference'];

const idle = () => () => undefined;

const DELETE_PENDING: PageOperation = {
  title: 'Delete resource', state: 'running', text: 'Deletion requested', progress: 'indeterminate',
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
  readonly operationFallback: PageOperation | undefined;
};

/** `evidence` is the page's view of its object: the plugin's own, or the host's for its page. `bind` is the page's Delete binding (`usePageResourceDelete`). */
export function useDetailCommands({ actions, entry, tabId, location, connection, selection, chosen, deletes, bind }: DetailCommandsOptions, evidence: DetailPageViewV1): DetailCommands {
  const { source, resourceReference } = evidence;
  const key = useMemo(() => resourceReference === undefined ? undefined : deleteIdentity(resourceReference), [resourceReference]);
  const [lastKey, setLastKey] = useState(key);
  if (key !== undefined && key !== lastKey) {
    setLastKey(key);
  }

  const identity = key ?? lastKey;
  const requested = useSyncExternalStore(identity === undefined ? idle : deletes.subscribeReceipts, () => (
    connection !== undefined && identity !== undefined && deletes.wasRequested(entry, connection, identity)
  ));
  const running = useSyncExternalStore(identity === undefined ? idle : deletes.subscribeReceipts, () => (
    connection !== undefined && identity !== undefined && deletes.isRunning(entry, connection, identity)
  ));
  const { refresh, state, view } = source;
  const { header, readDisplayed } = useDetailActionPage({ actions, entry, tabId, location, connection, selection, chosen }, evidence);
  useLayoutEffect(() => {
    bind(state.kind === 'ready' && view !== undefined ? { scope: chosen, key, refresh, readDisplayed } : null);
  }, [bind, evidence, state.kind, view, chosen, key, refresh, readDisplayed]);
  const own = useGuardedHeader(view?.commands, entry.id);
  // The header's menus are of the object: they stay through its versions, and end when it is another one or no longer this page's to read.
  const menuRevision = JSON.stringify([entry.generation, connection, identity, state.kind === 'not-found' || state.kind === 'denied']);
  const onMenuNotice = useMenuNotice();
  const guardedCommands = useActionHeader(own, 'instance', header?.target, header?.capture ?? (() => {
    onMenuNotice('Still reading. Nothing was done.');
    return undefined;
  }), state.kind === 'not-found', state.kind === 'ready' ? menuRevision : undefined);
  const gone = requested && state.kind === 'not-found';
  return {
    guardedCommands,
    menuRevision,
    onMenuNotice,
    source: gone ? { ...source, state: { ...state, title: 'Resource no longer exists' } } : source,
    gone,
    operationFallback: requested && !gone && view !== undefined ? DELETE_PENDING : running && view !== undefined ? DELETE_RUNNING : undefined,
  };
}

/** What the contributors to a page of an object read of its links, over the one watch the Relationships section follows: nothing while the page names no object, or the window has no hub to read. */
export function linkedPageOf(plugin: string, connection: string | undefined, reference: Reference, relationships: RelationshipsSource | undefined, names: ConnectionNames, tab: TabId) {
  return relationships === undefined || connection === undefined || reference === undefined ? undefined : {
    subject: { plugin, connection, reference }, relationships, names,
    // The object as the header's menu names it, to the items that open what is linked to it.
    menu: { plugin, connection, reference: () => reference, tab },
  };
}
