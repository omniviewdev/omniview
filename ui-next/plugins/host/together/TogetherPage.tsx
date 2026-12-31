import { timeText, useMenu, type LinkHandler, type MenuItem } from '@omniviewdev/kit';
import { connectionIdentity, type HostRecord } from '@omniviewdev/runtime/ui/v2';
import type { FilterListPageV1, ListFilterSource } from '@omniviewdev/runtime/ui/pages/v1';
import {
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import { ListPage, type PageMemory } from '../../../page';
import {
  ColumnLayoutsContext,
  useColumnLayoutWait,
  type ColumnLayoutBinding,
} from '../../../page/columnLayout';
import { useReportSettled } from '../../../shell';
import type { HostConnections } from '../../../shell/connections/contracts';
import type { Route, TabId, TabsStore } from '../../../shell/core/tabs';
import { copyToClipboard } from '../../../shell/panel/logs/clipboard';
import type { PluginEntry } from '../../loader/pluginStore';
import type { Presence } from './arrivals';
import { StandingContext } from '../../../page/standing';
import { coverageOf, ends, standingOf, type Act, type Said } from './coverage';
import { shortNames } from '../../../shell/core/title';
import { useWindowWidth } from '../../../shell/frame/useRoom';
import { NARROW, SAID, SAID_NARROW, togetherDefinition } from './definition';
import { faceOfSet, holderOf, severalScope, type Gap, type TogetherHost } from './host';
import { dimensionsOf } from './lane';
import { openList, refreshAll, STILL_MS, type Members } from './list';
import type { ListRecords } from './route';
import { createRows, type RowOwner, type TogetherRow } from './rows';
import type { Together } from './sets';
import styles from './Together.module.css';
import { saidOf } from '../../../shell/doubt';
import { environmentOf } from '../organization/environments';
import { capital, counted, UNNAMED, type Nouns } from './words';

type Ready = Extract<PluginEntry, { readonly phase: 'ready' }>;

export type TogetherPageProps = {
  readonly host: TogetherHost;
  readonly set: Together;
  readonly entry: Ready;
  readonly pageId: string;
  readonly page: FilterListPageV1<unknown>;
  readonly records: ListRecords;
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  readonly memory: PageMemory;
  readonly connections: HostConnections;
  /** The links of a row open in its own connection. The same handler for a connection until the page is another. */
  readonly linksOf: (connection: string) => LinkHandler;
};

const clock = (time: string): string => timeText(Date.parse(time), 'clock');

const NOBODY: ReadonlySet<string> = new Set();
/** How long a press on Try again says that it tries, where the host has no word of it. */
const TRYING_MS = 3000;

/** What the button of a reason does. */
function useActs({
  host,
  set,
  connections,
  refresh,
  onTry,
  stale,
}: Pick<TogetherPageProps, 'host' | 'set' | 'connections'> & {
  readonly refresh: (connection?: string) => void;
  readonly onTry: (connection: string) => void;
  readonly stale: (connection: string) => boolean;
}) {
  const { store } = connections;
  const { plugin } = set;
  return (act: Act): void => {
    if (act.do === 'again') {
      refresh();
      return;
    }

    const { connection } = act;
    if (connection === undefined) {
      return;
    }

    switch (act.do) {
      case 'connect':
        void store.connect(plugin, connection);
        break;
      case 'signIn':
        void store.startOver(plugin, connection);
        break;
      case 'cancel':
        void store.cancel(plugin, connection);
        break;
      case 'open':
        host.open(plugin, connection);
        break;
      case 'read':
        // One that has rows is read by itself; the others are tried with all of them.
        onTry(connection);
        refresh(stale(connection) ? connection : undefined);
        break;
      case 'why':
        break;
    }
  };
}

/** All the reasons, each with what can be done about it, and one press for all that are only not connected. */
function whyItems(
  why: readonly Said[],
  set: Together,
  run: (act: Act) => void,
  reaches: Nouns,
  nameOf: (connection: string) => string,
): readonly MenuItem[] {
  const down = why.filter(({ act }) => act?.do === 'connect');
  return [
    // The reason heads its button, on a line of its own, so that a long name takes none of it. What nothing here helps stands without one.
    ...why.map(({ connection, name, words, note, act, other }): MenuItem => {
      const id = connection ?? `list:${words}`;
      if (connection === undefined) {
        const label = `${name} ${words}`;
        return act === undefined
          ? { kind: 'action', id, label, metadata: note, disabled: true, onSelect: () => undefined }
          : {
              kind: 'group',
              id,
              label,
              items: [
                {
                  kind: 'action',
                  id: `${id}.act`,
                  label: act.label,
                  metadata: note,
                  onSelect: () => {
                    run(act);
                  },
                },
              ],
            };
      }

      const whole = nameOf(connection);
      return {
        kind: 'group',
        id,
        label: capital(note === undefined ? words : `${words}, ${note}`),
        items: (act === undefined ? [undefined] : [act, other]).flatMap(
          (one, at): readonly MenuItem[] =>
            at > 0 && one === undefined
              ? []
              : [
                  {
                    kind: 'action',
                    id: `${id}.${one?.do ?? 'none'}`,
                    identity: connectionIdentity({
                      plugin: set.plugin,
                      key: connection,
                      name: whole,
                    }),
                    tip: whole === name ? undefined : whole,
                    ...(one === undefined
                      ? { label: name, disabled: true, onSelect: () => undefined }
                      : {
                          label: one.label,
                          // `Open prod-us` says it.
                          metadata: one.label === `Open ${name}` ? undefined : name,
                          onSelect: () => {
                            run(one);
                          },
                        }),
                  },
                ],
        ),
      };
    }),
    ...(down.length < 2
      ? []
      : [
          { kind: 'separator' as const, id: 'all-line' },
          {
            kind: 'action' as const,
            id: 'all',
            label: `Connect ${counted(down.length, reaches)}`,
            metadata: 'may open sign-in pages',
            onSelect: () => {
              for (const { act } of down) {
                if (act !== undefined) {
                  run(act);
                }
              }
            },
          },
        ]),
  ];
}

/** Whether the person is in the rows: the pointer has moved in them, the focus is in one, or a menu of one is open. */
function usePresence(root: React.RefObject<HTMLDivElement | null>): () => Presence {
  const seen = useRef({ over: false, touched: false, scrolled: -Infinity });
  useEffect(() => {
    const element = root.current;
    if (element === null) {
      return undefined;
    }

    const at = seen.current;
    const stop = new AbortController();
    const listen = { capture: true, passive: true, signal: stop.signal };
    const inRows = (target: EventTarget | null): boolean =>
      target instanceof Element && target.closest('tbody') !== null;
    element.addEventListener(
      'pointermove',
      ({ target }) => {
        seen.current.over = inRows(target);
        seen.current.touched ||= seen.current.over;
      },
      listen,
    );
    element.addEventListener(
      'scroll',
      () => {
        seen.current.scrolled = performance.now();
      },
      listen,
    );
    element.addEventListener(
      'pointerleave',
      () => {
        seen.current.over = false;
      },
      { ...listen, capture: false },
    );
    for (const event of ['pointerdown', 'wheel', 'keydown'] as const) {
      element.addEventListener(
        event,
        ({ target }) => {
          seen.current.touched ||= event !== 'keydown' || inRows(target);
        },
        listen,
      );
    }

    return () => {
      stop.abort();
      at.over = false;
    };
  }, [root]);
  return useCallback(() => {
    const element = root.current;
    const focus = element?.ownerDocument.activeElement;
    const focused =
      element !== null && focus instanceof Element && element.contains(focus)
        ? focus.closest('tbody') !== null
        : false;
    const menu = element?.ownerDocument.querySelector('[role="menu"]') !== null;
    return {
      engaged: focused || seen.current.over || (menu && seen.current.touched),
      touched: seen.current.touched || focused,
      moving: performance.now() - seen.current.scrolled < STILL_MS,
    };
  }, [root]);
}

/** The list of one kind over several connections: the plugin's own columns, search and filters over records that the host reads. It is read only, and it starts no connection by itself. */
export default function TogetherPage(props: TogetherPageProps) {
  const {
    host,
    set: given,
    entry,
    pageId,
    page,
    records,
    tabs,
    tabId,
    memory,
    connections,
    linksOf,
  } = props;
  const { tell } = host;
  const { definition } = page;
  const set = useSyncExternalStore(host.sets.subscribe, () => host.sets.get(given.id)) ?? given;
  const listed = useSyncExternalStore(connections.store.subscribe, connections.store.getSnapshot);
  const organized = useSyncExternalStore(
    connections.organization?.subscribe ?? ((): (() => void) => () => undefined),
    () => connections.organization?.getSnapshot(),
  );
  const home = organized?.home;
  const {
    members,
    names,
    reaches: said,
  } = useMemo(() => faceOfSet(set, listed.connections, home), [set, listed.connections, home]);
  const reaches = useMemo<Nouns>(
    () => ({ one: said.one, other: said.other }),
    [said.one, said.other],
  );

  // Which list it is: another type, or another narrowing, is another one. Other connections are the same one.
  const scope = JSON.stringify(
    dimensionsOf(entry.contribution.scopes, records).flatMap(({ dimension }) => {
      const values = set.scope?.[dimension] ?? [];
      return values.length === 0 ? [] : [{ dimension, match: 'oneOf', values }];
    }),
  );
  const type = (page.resourceType ?? '').slice(`type:${entry.id}/`.length);
  const key = JSON.stringify([set.id, type, scope, entry.generation ?? '']);
  const memberKey = JSON.stringify(
    set.folder === undefined
      ? ({ connections: members } satisfies Members)
      : ({ folder: set.folder.key, known: members } satisfies Members),
  );
  const list = useMemo(
    () =>
      host.lists.of(tabId, key, () => ({
        rows: createRows<unknown>({
          row: records.row as (record: HostRecord) => unknown,
          nameOf: (row, record) =>
            definition.rowLabel?.(row) ?? record.displayName ?? record.addressKey,
        }),
        ...openList(
          host.api,
          {
            plugin: entry.id,
            type,
            ...(scope === '[]' ? {} : { scope: JSON.parse(scope) as never }),
          },
          JSON.parse(memberKey) as Members,
          records.reads,
        ),
      })),
    // The members are told to the list that is open (below).
    // oxlint-disable-next-line react/exhaustive-deps
    [host, tabId, key],
  );
  const root = useRef<HTMLDivElement>(null);
  const presence = usePresence(root);
  useLayoutEffect(() => {
    list.watch(presence);
  }, [list, presence]);
  useEffect(() => {
    list.visible(true);
    return () => {
      list.visible(false);
    };
  }, [list]);
  const toldMembers = useRef({ list, memberKey });
  useEffect(() => {
    const was = toldMembers.current;
    toldMembers.current = { list, memberKey };
    if (was.list === list && was.memberKey !== memberKey) {
      list.change(JSON.parse(memberKey) as Members);
    }
  }, [list, memberKey]);
  // Who was in the folder last, for one that is gone.
  useEffect(() => {
    if (set.folder !== undefined) {
      const name = home?.folders.find(({ key: one }) => one === set.folder?.key)?.name;
      host.sets.change(set.id, {
        connections: members,
        ...(name === undefined ? {} : { folder: { key: set.folder.key, name } }),
      });
    }
  }, [host, set.folder, set.id, members, home]);
  // What each is called, for one that is removed.
  useEffect(() => {
    const known = members.flatMap((connection, at) =>
      names[at] === UNNAMED ? [] : [[connection, names[at]] as const],
    );
    host.sets.change(set.id, { names: { ...set.names, ...Object.fromEntries(known) } });
  }, [host, set.id, set.names, members, names]);

  const { union, arrived, failed, gone } = useSyncExternalStore(list.subscribe, list.getSnapshot);
  const nameOf = useCallback(
    (connection: string): string =>
      names[members.indexOf(connection)] ??
      union?.parts.find(({ member }) => member.connection === connection)?.member.name ??
      'Unnamed connection',
    [names, members, union],
  );
  const ended = union !== undefined && ends(union.state.phase);
  const owners = useMemo(
    () =>
      new Map(
        (union?.parts ?? []).map(({ member }): [string, RowOwner] => {
          const { connection, state, since } = member;
          const name = nameOf(connection);
          const row = home?.rows.find((one) => one.plugin === entry.id && one.key === connection);
          return [
            connection,
            {
              connection,
              name,
              identity: connectionIdentity({ plugin: entry.id, key: connection, name }),
              environment: saidOf(row && environmentOf(row))?.word,
              stale: state === 'stale' || ended,
              asOf:
                state !== 'stale' && !ended
                  ? undefined
                  : since === undefined
                    ? 'from before'
                    : `as of ${clock(since)}`,
            },
          ];
        }),
      ),
    [union, ended, nameOf, home, entry.id],
  );
  const made = useMemo(
    () =>
      list.rows.of(
        [...arrived.shown].flatMap(([connection, of]) => {
          const owner = owners.get(connection);
          return owner === undefined ? [] : [{ records: of, owner }];
        }),
      ),
    [list, arrived, owners],
  );
  // The same map while the names are the same: the table keeps its columns.
  const nameKey = JSON.stringify(names.map((name, at) => [name, members[at]]));
  const most = useWindowWidth() < NARROW ? SAID_NARROW : SAID;
  const short = useMemo(
    () => shortNames(new Map(JSON.parse(nameKey) as ReadonlyArray<[string, string]>), most),
    [nameKey, most],
  );
  // A reason is read whole beside a long name.
  const shortOf = useCallback(
    (connection: string): string => {
      const name = nameOf(connection);
      return short.get(name) ?? name;
    },
    [nameOf, short],
  );
  const [trying, setTrying] = useState<ReadonlySet<string>>(NOBODY);
  const reasonOf = useCallback(
    (connection: string) =>
      listed.connections.find((row) => row.plugin === entry.id && row.key === connection)?.reason,
    [listed.connections, entry.id],
  );
  const coverage = useMemo(
    () =>
      coverageOf({
        parts: union?.parts ?? [],
        answer: union?.answer,
        phase: union?.state.phase ?? 'loading',
        folder: set.folder === undefined ? undefined : gone === true ? 'gone' : 'here',
        held: arrived.held,
        early: arrived.early,
        broken: made.broken,
        nameOf: shortOf,
        reasonOf,
        trying,
        title: definition.title,
        nouns: definition.nouns,
        reaches,
        clock,
        app: entry.contribution.plugin.name,
      }),
    [union, gone, set.folder, arrived, made, shortOf, reasonOf, trying, definition, reaches, entry],
  );
  // The header has the mark of each on its tile.
  const { why } = coverage;
  useEffect(() => {
    host.gaps.say(
      set.id,
      new Map(
        why.flatMap(({ connection, words, mark }): ReadonlyArray<readonly [string, Gap]> =>
          connection === undefined || mark === undefined || mark === 'info' || mark === 'progress'
            ? []
            : [[connection, { role: mark, word: words }]],
        ),
      ),
    );
  }, [host, set.id, why]);

  const refresh = useCallback(
    async (connection?: string) => {
      try {
        await list.refresh(connection);
      } catch (error) {
        // What came of it is said of each connection, at the count.
        console.warn('[list] a list over several connections was not read again', error);
      }
    },
    [list],
  );
  const run = useActs({
    host,
    set,
    connections,
    refresh: (connection) => {
      void refresh(connection);
    },
    onTry: (connection) => {
      setTrying((now) => new Set(now).add(connection));
      setTimeout(() => {
        setTrying((now) => new Set([...now].filter((one) => one !== connection)));
      }, TRYING_MS);
    },
    stale: (connection) => owners.get(connection)?.stale === true,
  });
  const reasons = useRef<() => readonly MenuItem[]>(() => []);
  useLayoutEffect(() => {
    reasons.current = () => whyItems(why, set, run, reaches, nameOf);
  });
  const whyMenu = useMenu(() => reasons.current());

  const standing = useMemo(() => standingOf(union?.parts ?? []), [union]);
  const drawn = useMemo(
    () => togetherDefinition(definition, records, reaches, linksOf, short),
    [definition, records, reaches, linksOf, short],
  );
  const layouts = useContext(ColumnLayoutsContext);
  const columnLayout = useMemo<ColumnLayoutBinding | undefined>(
    () =>
      layouts === undefined
        ? undefined
        : { store: layouts.of(entry.id), scope: severalScope(page.resourceType, pageId) },
    [layouts, entry.id, page.resourceType, pageId],
  );
  const choosing = useColumnLayoutWait(columnLayout);
  const answered = coverage.state?.kind !== 'loading' || failed !== undefined;
  useReportSettled(answered && !choosing);

  const here = made.rows.length > 0;
  const all = coverage.complete;
  const contextKey = key;
  const source = useMemo<ListFilterSource<TogetherRow<unknown>>>(
    () => ({
      state:
        failed === undefined
          ? answered
            ? { kind: 'ready' }
            : { kind: 'loading' }
          : {
              kind: 'failed',
              message: 'The list could not be opened.',
              retry: () => {
                void refresh();
              },
            },
      rows: made.rows,
      complete: all,
      refreshing: false,
      // The page says of its own Refresh whether it finished.
      refresh: async () => refreshAll(list),
      filtering: {
        contextKey,
        received:
          failed !== undefined
            ? 'none'
            : here && !all
              ? 'page'
              : here || (answered && all)
                ? 'snapshot'
                : 'none',
        enumeration: all ? 'exhausted' : 'partial',
        access: 'readable',
      },
    }),
    [made, failed, answered, all, here, contextKey, refresh, list],
  );

  const { say, count, wait, state } = coverage;
  const without = useMemo(
    () => ({
      heading: `Not over several ${reaches.other}`,
      reason: `Read for one ${reaches.one} at a time`,
      columns: definition.columns
        .filter(({ id, header }) => header !== '' && !records.columns.includes(id))
        .map(({ id, header }) => ({ id, header, defaultHidden: true as const })),
    }),
    [definition, records, reaches],
  );
  const several = useMemo(
    () => ({
      count: count.kind === 'none' ? undefined : { one: count.one, other: count.other },
      coverage: say && {
        text: say.text,
        mark: say.mark,
        action:
          say.act === undefined
            ? undefined
            : say.act.do === 'why'
              ? { label: say.act.label, menu: whyMenu }
              : {
                  label: say.act.label,
                  onSelect: () => {
                    if (say.act !== undefined) {
                      run(say.act);
                    }
                  },
                },
      },
      status:
        wait === undefined
          ? undefined
          : {
              text: wait,
              action: {
                label: 'Show',
                onSelect: () => {
                  list.release();
                  // The button goes with what it said.
                  root.current
                    ?.querySelector<HTMLElement>('[data-ov-scroll-region]')
                    ?.focus({ preventScroll: true });
                },
              },
            },
      state,
      keepTop: arrived.came,
    }),
    // `run` reads what is current when it is pressed.
    // oxlint-disable-next-line react/exhaustive-deps
    [count, say, wait, state, arrived.came, whyMenu, list],
  );

  const copy = useCallback(
    (text: string) => {
      void copyToClipboard(text).then((done) => {
        tell(done ? 'Copied' : 'Couldn’t copy');
      });
    },
    [tell],
  );
  const extendRowMenu = useCallback(
    (row: TogetherRow<unknown>, own: readonly MenuItem[]): readonly MenuItem[] => {
      const { owner } = row;
      const detail = definition.rowDetail?.(row.row);
      const target: Route | undefined = detail && {
        plugin: entry.id,
        contribution: detail.page,
        params: { ...detail.params, connection: owner.connection },
      };
      return [
        {
          kind: 'group',
          id: 'together.whose',
          label: `In ${owner.name}${owner.environment === undefined ? '' : ` · ${owner.environment.toUpperCase()}`}`,
          items: [
            ...own.filter(({ kind }) => kind !== 'separator'),
            {
              kind: 'action',
              id: 'together.copy-name',
              label: 'Copy name',
              onSelect: () => {
                copy(row.name);
              },
            },
          ],
        },
        ...(target === undefined
          ? []
          : [
              { kind: 'separator' as const, id: 'together.line' },
              {
                kind: 'action' as const,
                id: 'together.change',
                label: 'Open it to change it',
                onSelect: () => {
                  tabs.open({ route: target }, { how: 'smart', source: 'link' });
                },
              },
            ]),
      ];
    },
    [definition, entry.id, tabs, copy],
  );

  return (
    <div ref={root} className={styles.page} data-together={set.id}>
      <StandingContext value={standing}>
        <ListPage<TogetherRow<unknown>>
          kind="filter-list"
          definition={drawn}
          source={source}
          memory={memory}
          ownerKey={holderOf(entry.id, pageId, set.id)}
          columnLayout={columnLayout}
          several={several}
          without={without}
          withMenus={(_rows, draw) =>
            draw({
              commands: undefined,
              extendRowMenu,
              opensRowsIn: tabs.windows === undefined ? 'tab' : 'window',
              onRowMenuNotice: tell,
            })
          }
        />
      </StandingContext>
    </div>
  );
}
