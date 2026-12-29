import { useMenu, type MenuItem } from '@omniviewdev/kit';
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { LeftOpen } from '../../../shell/activity/leftopen/model';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import { copyToClipboard, dispositionOf, platformOf, type ModifierEvent } from '../../../shell';
import type { OpenHow } from '../../../shell/core/tabs';
import { editIdentityItem, type HostConnections } from '../connections';
import { type ConnectionsState } from '../../../shell/connections/types';
import type { PluginSource } from '../../loader/pluginSource';
import type { OpenSubject } from '../../../shell/panel/subject';
import { Home, type HomeAnnouncement, type HomeConnectionRow, type HomeProps } from './Home';
import { homeEntriesOf, homeModelOf, rowKeeper } from './homeModel';
import type HomeLeftOpen from '../leftopen/HomeLeftOpen';
import type HomeResolved from '../problems/HomeResolved';
import type { OrganizationState } from '../../../shell/organization/types';
import type { HostProblems } from '../problems/store';
import { useReadAgain } from './readAgain';
import { HOME_PAGE_ID, type HostPageDefinition, type HostPageProps } from '../hostPages';

// Home as a page of the host (HM1, HM2; ch16 S8, S9, S34: "Home is an ordinary tab and several may exist"): the same content the empty window shows (decision A17), in a tab. `HomeContent` is that one content: both draw it, so they
// cannot differ. It reads what the window knows (the plugins and the connections), joins it with what the host says of them (`homeModel.ts`), and decides what a choice means; `Home` draws what it is given. A window with no connection
// API (`connections` absent) lists none and says nothing of them.

/** What a window with no connection API reads: nothing, ever. */
const NONE: ConnectionsState = { loaded: true, read: new Set(), failed: false, connections: [] };
const NO_CONNECTIONS = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): ConnectionsState => NONE,
};

/** What is drawn while the host is asked. */
const NO_MODEL = homeModelOf([], NONE);

const NOT_SAID: OrganizationState = { phase: 'unread' };
const NO_ORGANIZATION = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): OrganizationState => NOT_SAID,
};

/** What Home asks of the window's problems, to show what resolved. */
export type HomeProblems = {
  readonly host: HostProblems;
  readonly open: OpenSubject;
  /** Shows the Problems tool. */
  readonly showProblems: () => void;
  /** What the person left open, which stands over what resolved, and the way to Activity for all of it. Absent: the window keeps none. */
  readonly leftOpen?: HomeLeft | undefined;
};

export type HomeLeft = { readonly list: LeftOpen; readonly showActivity: () => void };

const unsubscribed = (): (() => void) => () => undefined;
const noneLeft = (): boolean => false;

const PLATFORM = platformOf(navigator);

/** Why Open is refused on a row whose start is under way: said on the item itself, where the person looks, and not by an item that does nothing. */
const STILL_CONNECTING = 'This connection is still connecting. Open it when it has connected.';
const COPY_FAILED = "Couldn't copy the name. The clipboard isn't available here.";

type HomeContentProps = {
  /** The window's plugin store: the plugins Home offers and the connections of the ones that contribute. */
  readonly plugins: PluginSource;
  /** What the window knows of the connections and what choosing one does. Absent: the window has none, and Home lists none. */
  readonly connections: HostConnections | undefined;
  /** The window has no tab: Home says so under its title. */
  readonly empty: boolean;
  /** A plugin was chosen: its id, and the click or key that chose it. */
  readonly onOpenPlugin: HomeProps['onOpenPlugin'];
  /** Opens the registry: no plugin is installed. Absent: one is, or it is not known yet (the host's one rule, `PluginHost.tsx`). */
  readonly onAddPlugin?: HomeProps['onAddPlugin'];
  /** Absent: the window has no list of problems. */
  readonly problems?: HomeProblems | undefined;
};

/**
 * What Home is, wherever it is drawn: the tab's page and the empty window both draw THIS (decision A17).
 *
 * THE MENU OF A ROW is defined here (`useMenu`) and Home only makes each row a context trigger of it, keyed by the row's record (its plugin and key, `homeModel.ts`), never by its element. The menu host resolves the key when the menu opens,
 * against the rows as they are then, so the items are the connection's own: Open and Open in new tab start it if it needs starting and open it (`actions.go`, as a press on the row does), and Copy name puts its name on the clipboard and says
 * so. A connection whose start is under way is refused, on the items and with the reason, not silently; and a menu that is open when a connection starts connecting is put away, because what it offered is not so any more (`revision`).
 *
 * THE HANDLERS ARE THE SAME BETWEEN RENDERS (`useCallback`), as Home's rows are drawn again when one changes (`Home.tsx`, WHAT IT COSTS).
 */
export function HomeContent({
  plugins,
  connections,
  empty,
  onOpenPlugin,
  onAddPlugin,
  problems,
}: HomeContentProps) {
  const entries = useSyncExternalStore(plugins.subscribe, plugins.getSnapshot);
  const source = connections?.store ?? NO_CONNECTIONS;
  const state = useSyncExternalStore(source.subscribe, source.getSnapshot);
  const organization = connections?.organization;
  const { subscribe, getSnapshot } = organization ?? NO_ORGANIZATION;
  const organized = useSyncExternalStore(subscribe, getSnapshot);
  const offered = useMemo(() => homeEntriesOf(entries), [entries]);
  const [keep] = useState(rowKeeper);
  const model = useMemo(
    () =>
      homeModelOf(entries, state, organized.home, keep, undefined, organized.phase !== 'unread'),
    [entries, state, organized, keep],
  );
  // The host answers from its memory, before any plugin runs: what it knows is drawn as soon as it is told, and the page is not drawn twice for it.
  const asked = organization !== undefined && organized.phase === 'asked';
  // The host lists what the window does not hold: the window reads again, at once for each thing that the host says, and then as for an app that does not answer.
  const changed = connections?.store.changed;
  const missed = state.loaded && !state.failed && model.missed;
  useEffect(() => {
    if (missed) {
      void changed?.();
    }
  }, [missed, organized.home, changed]);
  useReadAgain(
    missed || state.failed || state.connections.some((one) => one.unanswered === true),
    changed,
  );
  const reading = asked || (!state.loaded && model.groups.length === 0);
  const host = problems?.host;
  const some = useSyncExternalStore(
    host?.subscribe ?? unsubscribed,
    () => host?.getSnapshot().resolved,
  );
  // The section's code comes when there is something to say. One that does not arrive leaves Home as it is, and is asked for again.
  const [Card, setCard] = useState<typeof HomeResolved>();
  useEffect(() => {
    if (some) {
      import('../problems/HomeResolved')
        .then((module) => {
          const { default: card } = module;
          setCard(() => card);
        })
        .catch(() => undefined);
    }
  }, [some]);
  // The same for what was left open. The list is read while Home is on screen; with nothing in it no code of the section is asked for.
  const left = problems?.leftOpen;
  const anyLeft = useSyncExternalStore(
    left?.list.subscribe ?? unsubscribed,
    left === undefined ? noneLeft : () => left.list.getSnapshot().length > 0,
  );
  const [LeftCard, setLeftCard] = useState<typeof HomeLeftOpen>();
  useEffect(() => {
    if (anyLeft) {
      import('../leftopen/HomeLeftOpen')
        .then((module) => {
          const { default: card } = module;
          setLeftCard(() => card);
        })
        .catch(() => undefined);
    }
  }, [anyLeft]);
  const [said, setSaid] = useState<HomeAnnouncement | undefined>(undefined);

  const go = useCallback(
    (plugin: string, key: string, how: OpenHow): void => {
      void connections?.actions.go(plugin, key, { how, source: 'home' });
    },
    [connections],
  );
  const open = useCallback(
    (plugin: string, key: string, event: ModifierEvent | undefined): void => {
      go(plugin, key, dispositionOf(event, { platform: PLATFORM }));
    },
    [go],
  );
  const signIn = useCallback(
    (plugin: string, key: string): void => {
      // A start never rejects: why it failed is what the row then says.
      void connections?.store.startOver(plugin, key);
    },
    [connections],
  );
  const cancel = useCallback(
    (plugin: string, key: string): void => {
      void connections?.store.cancel(plugin, key);
    },
    [connections],
  );
  const retry = useCallback((): void => {
    void connections?.store.refresh();
  }, [connections]);
  const confirm = useCallback(
    (noted: number): void => {
      // One that the host refuses leaves the question where it is.
      organization?.confirm(noted).catch(() => undefined);
    },
    [organization],
  );
  const tell = useCallback((text: string): void => {
    setSaid((before) => ({ serial: (before?.serial ?? 0) + 1, text }));
  }, []);

  const editIdentity = connections?.identity?.open;
  const itemsOf = (row: HomeConnectionRow): readonly MenuItem[] => {
    const copy: MenuItem = {
      kind: 'action',
      id: 'copy-name',
      label: 'Copy name',
      onSelect: () => {
        void copyToClipboard(row.given ?? row.name).then((copied) => {
          tell(copied ? `Copied ${row.given ?? row.name}` : COPY_FAILED);
        });
      },
    };
    const where = connections?.cards?.where(row.plugin);
    const isFavourite = model.favourites.rows.some(({ id }) => id === row.id);
    const card: readonly MenuItem[] =
      where === undefined
        ? []
        : where === 'app'
          ? [
              {
                kind: 'action',
                id: 'edit',
                label: `Edit in ${entries.find((entry) => entry.id === row.plugin)?.name ?? row.plugin}`,
                onSelect: () => {
                  onOpenPlugin(row.plugin, undefined);
                },
              },
            ]
          : [
              {
                kind: 'action',
                id: 'edit',
                label: 'Edit details…',
                onSelect: () => {
                  connections?.cards?.edit(row.plugin, row.key);
                },
              },
              {
                kind: 'action',
                id: 'favourite',
                label: isFavourite ? 'Remove from favorites' : 'Add to favorites',
                onSelect: () => {
                  void connections?.cards
                    ?.favourite(row.plugin, row.key, !isFavourite)
                    .then((done) => {
                      if (done) {
                        tell(
                          isFavourite
                            ? `Removed ${row.name} from favorites`
                            : `Added ${row.name} to favorites`,
                        );
                      }
                    });
                },
              },
            ];
    const remove = row.removable === true ? connections?.removeFromHome : undefined;
    if (row.closed === true) {
      return remove === undefined
        ? [...card, copy]
        : [
            ...card,
            copy,
            { kind: 'separator', id: 'remove-separator' },
            {
              kind: 'action',
              id: 'remove',
              label: 'Remove from Home',
              onSelect: () => {
                remove(row.plugin, row.key, row.name);
              },
            },
          ];
    }

    const refused = row.busy === true ? STILL_CONNECTING : false;
    return [
      {
        kind: 'action',
        id: 'open',
        label: 'Open',
        disabled: refused,
        onSelect: () => {
          go(row.plugin, row.key, 'smart');
        },
      },
      {
        kind: 'action',
        id: 'open-new',
        label: 'Open in new tab',
        disabled: refused,
        onSelect: () => {
          go(row.plugin, row.key, 'new');
        },
      },
      ...(editIdentity === undefined
        ? []
        : [
            { kind: 'separator' as const, id: 'identity-separator' },
            editIdentityItem(() => {
              editIdentity(row.plugin, row.key);
            }),
          ]),
      ...card,
      { kind: 'separator', id: 'copy-separator' },
      copy,
    ];
  };

  // The connections whose start is under way: what the items of an open menu depend on. A start that begins or ends puts an open menu away; any other change of a connection leaves it where it is.
  const starting = useMemo(
    () =>
      JSON.stringify(
        [...model.rows.values()].filter((row) => row.busy === true).map((row) => row.id),
      ),
    [model],
  );
  const menu = useMenu((contextKey) => {
    const row = contextKey === undefined ? undefined : model.rows.get(contextKey);
    return row === undefined ? undefined : itemsOf(row);
  }, starting);

  return (
    <Home
      entries={offered}
      model={asked ? NO_MODEL : model}
      connections={reading ? 'loading' : state.failed ? 'failed' : 'ready'}
      unread={organization !== undefined && organized.phase === 'unread'}
      onConfirm={confirm}
      onReadAgain={organization?.retry}
      reading={state.reading
        ?.map((id) => entries.find((entry) => entry.id === id)?.name ?? id)
        .join(', ')}
      empty={empty}
      menu={menu}
      announcement={said}
      onOpenPlugin={onOpenPlugin}
      onAddPlugin={onAddPlugin}
      onOpenConnection={open}
      onSignIn={signIn}
      onCancel={cancel}
      onRetry={retry}
      leftOpen={
        anyLeft &&
        LeftCard && (
          <PlacementBoundary placement="Home's left open" fallback={() => null}>
            <LeftCard {...left!} open={problems!.open} />
          </PlacementBoundary>
        )
      }
      resolved={some && Card && <Card problems={problems!} />}
    />
  );
}

function HomePage({ plugins, connections, openPlugin, addPlugin, problems }: HostPageProps) {
  return (
    <HomeContent
      plugins={plugins}
      connections={connections}
      empty={false}
      onOpenPlugin={openPlugin}
      onAddPlugin={addPlugin}
      problems={problems}
    />
  );
}

/** The Home page, registered with the window's host pages (`PluginHost.tsx`). */
export const homePage: HostPageDefinition = {
  id: HOME_PAGE_ID,
  title: 'Home',
  icon: 'house',
  singleton: false,
  reuse: true,
  layout: 'frame',
  Page: HomePage,
};
