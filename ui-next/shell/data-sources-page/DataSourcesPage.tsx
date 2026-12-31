import type { NamedConnection } from '@omniviewdev/runtime/ui/v2';
import {
  Button,
  EmptyState,
  ErrorBody,
  LayoutSwitch,
  LoadingBody,
  PageHeader,
  Stack,
  StatusMark,
  TabPanel,
  Tabs,
  Text,
  ViewFrame,
} from '@omniviewdev/kit';
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { type HostPageDefinition, type HostPageProps } from '../hostPages';
import { HOST_PLUGIN } from '../hostPages';
import { DATA_SOURCES_LAYOUTS } from '../../page/columnLayout/pageLayouts';
import { usePageLayout } from '../../page/columnLayout/usePageLayout';
import { BindSheet, type BindMode } from '../credentials-page/BindSheet';
import { boundTo, credentialsFor } from '../credentials-page/core/bindings';
import { BOUNDS, plain } from '../credentials-page/core/text';
import type { CredentialsClient } from '../credentials-page/core/types';
import { createCredentialsStore, type ConnectionSource } from '../credentials-page/store';
import { useMaybeNotices } from '../notices/context';
import { Wizard } from './cards/Wizard';
import styles from './cards/Cards.module.css';
import { Overview } from './cards/Overview';
import { Coverage } from './coverage/Coverage';
import { SourceView } from './cards/SourceView';
import {
  addressOf,
  keyOf,
  nameOf,
  productsOf,
  slotOf,
  sourceKey,
  standingOf,
  typeOf,
  type Product,
  type Source,
  fieldsOf,
  wholeOf,
} from './model';
import { oneAtATime } from './oneAtATime';
import type { Page, Way } from './page';
import { createKept, offered, useAnswers, type Found, type Kept } from './found';
import { draftOf } from './parts/adding';
import { Scroller } from './parts/Scroller';
import { SourceWorkbench } from './workbench/SourceWorkbench';
import { bindingOf, readersOf, type UsedByActions } from './parts/UsedBy';
import { createReader } from './reader';
import { onAsk, takeAsk } from './needs/ask';
import { changedElsewhere, drawnBinding, isUnsettled, openNames, titleOf } from './names';
import { DATA_SOURCES_PAGE } from './route';
import {
  bindingKey,
  nameIn,
  savedName,
  createPageStore,
  forgetSecrets,
  holdsTypedSecret,
  NEW_DRAFT,
  startOfDraft,
  typedIn,
  type Draft,
  type PageStore,
  type Tab,
} from './state';
import type { Datasource, DatasourcesClient, Form, Target } from './types';
import { sentenceOf } from './words';
import { Question } from '../Question';

// The Data sources page of the host: the sources of every connection of a plugin that serves signals, what needs a person, and the four steps that add one. It is a host page and knows no plugin: what a source takes, what it is called and what it
// gives are what the plugin's form says. No setting is a secret; a sign-in is a saved credential or one typed here and sent once to the host, which keeps it.
//
// The host asks a person before it saves, deletes or tests. Nothing is shown as saved until the list says so. A connection runs one call at a time. What the page read it keeps only while it is drawn; what a person typed it keeps for the window.

export { DATA_SOURCES_PAGE, DATA_SOURCES_ROUTE } from './route';

export type DataSourcesPageDeps = {
  readonly client: DatasourcesClient;
  readonly credentials: CredentialsClient;
  /** Opens the Credentials page in the window, for a slot that no credential fits. */
  readonly openCredentials?: ((tabs: TabsStore) => void) | undefined;
  /** Opens the Plugins page, for a plugin that does not run. */
  readonly openPlugins?: ((tabs: TabsStore) => void) | undefined;
  /** Calls `late` once the host has had long enough to answer what the page shows; answers what stops it. */
  readonly limit?: ((late: () => void) => () => void) | undefined;
};

const LONG_ENOUGH_MS = 20_000;
const limited = (late: () => void): (() => void) => {
  const timer = setTimeout(late, LONG_ENOUGH_MS);
  return () => {
    clearTimeout(timer);
  };
};

type TabsStore = HostPageProps['tabs'];

/** The steps that add a source, started for a connection that will read it: whatever is drafted is kept. */
function startFor(store: PageStore, about: Target): void {
  store.set(({ draft }) => {
    const asked: Draft = {
      ...(draft ?? NEW_DRAFT),
      share: new Set([...(draft?.share ?? []), keyOf(about)]),
      ticked: true,
    };
    return {
      tab: 'sources',
      view: { kind: 'wizard' },
      draft: draft === undefined ? startOfDraft(asked) : asked,
    };
  });
}

const LAYOUT_OPTIONS = DATA_SOURCES_LAYOUTS.layouts.map(({ id, label, icon }) => ({
  value: id,
  label,
  icon,
}));
const NO_CONNECTIONS_STATE = {
  loaded: true,
  read: new Set<string>(),
  failed: false,
  connections: [],
} as const;
const NO_CONNECTIONS: ConnectionSource = {
  subscribe: () => () => undefined,
  getSnapshot: () => NO_CONNECTIONS_STATE,
  refresh: async () => undefined,
};

/** Where a source's addresses send, by their origins, with plain HTTP said in words. */
function destinations(form: Form, source: Source): readonly string[] {
  const address = addressOf(form, source.datasource);
  if (!URL.canParse(address)) {
    return [];
  }

  const url = new URL(address);
  return [
    `Sent to ${wholeOf(url.origin)}${url.protocol === 'http:' ? ' over plain HTTP: it is not encrypted on the way.' : '.'}`,
  ];
}

function createWay(): Way {
  let held: (() => void) | undefined;
  return {
    keep: (back) => {
      held = back;
    },
    leave: () => {
      const back = held;
      held = undefined;
      back?.();
    },
    forget: () => {
      held = undefined;
    },
  };
}

function DataSourcesView({
  deps,
  store,
  way,
  kept: said,
  watch,
  connections,
  plugins,
  tabs,
}: {
  readonly deps: DataSourcesPageDeps;
  readonly store: PageStore;
  readonly way: Way;
  readonly kept: Kept;
  readonly watch: (tabs: TabsStore) => void;
  readonly connections: HostPageProps['connections'];
  readonly plugins: HostPageProps['plugins'] | undefined;
  readonly tabs: TabsStore;
}) {
  const [client] = useState(() => oneAtATime(deps.client));
  const [reader] = useState(() => createReader(client));
  const source = connections?.store ?? NO_CONNECTIONS;
  const { connections: listed, loaded } = useSyncExternalStore(
    source.subscribe,
    source.getSnapshot,
  );
  const notices = useMaybeNotices();
  const [credentials] = useState(() =>
    createCredentialsStore({
      client: deps.credentials,
      connections: source,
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
  const snapshot = useSyncExternalStore(reader.subscribe, reader.getSnapshot);
  const held = useSyncExternalStore(credentials.subscribe, credentials.getSnapshot);
  const state = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const { layout, choose } = usePageLayout(DATA_SOURCES_LAYOUTS);
  const [turn, setTurn] = useState(0);
  const [busy, setBusy] = useState(false);
  const [refused, setRefused] = useState<string | undefined>(undefined);
  const [binding, setBinding] = useState<(Source & { readonly leaves?: boolean }) | undefined>(
    undefined,
  );
  const running = useRef<AbortController | undefined>(undefined);

  // Read again when a connection starts, stops, appears or goes, and when the person asks for everything again.
  const shape = listed
    .map((each) => `${each.plugin}\n${each.key}\n${each.state}\n${each.name}`)
    .join('\n');
  useEffect(() => {
    void reader.load(source.getSnapshot().connections);
  }, [reader, source, shape, turn]);
  useEffect(() => reader.follow(), [reader]);
  // Also run when a save is over: its page may be hidden or closed by then, and the window must not ask about what is saved.
  const settle = useCallback((): void => {
    const now = reader.getSnapshot();
    if (now.bindings !== undefined && store.getSnapshot().names.size > 0) {
      store.set(({ names }) => ({
        names: openNames(names, store.saving, now, source.getSnapshot().connections),
      }));
    }
  }, [reader, store, source]);
  useEffect(settle, [settle, snapshot, listed]);
  // A page that was closed can still save. The one opened since has read its list before that.
  const { rebound } = state;
  const heard = useRef(rebound);
  useEffect(() => {
    if (rebound !== undefined && heard.current !== rebound) {
      heard.current = rebound;
      void reader.reroute(rebound.about);
    }
  }, [reader, rebound]);
  // A plugin that stops or starts is told to every window. Another window's deleting and sharing is told to none, so the page looks again when the person does.
  useEffect(
    () =>
      client.onPlugins(() => {
        void reader.load(source.getSnapshot().connections, true);
      }),
    [client, reader, source],
  );
  useEffect(() => {
    const look = (): void => {
      // A question of the host takes the focus and gives it back: what is under way reads for itself.
      if (running.current === undefined) {
        void reader.load(source.getSnapshot().connections, true);
      }
    };

    window.addEventListener('focus', look);
    return () => {
      window.removeEventListener('focus', look);
    };
  }, [reader, source]);
  // What a page elsewhere in the window asked of this one (`askDataSources`): a chart with no history, for its connection.
  useEffect(() => {
    const heed = (): void => {
      const ask = takeAsk();
      if (ask?.kind === 'open') {
        store.set(() => ({
          tab: 'sources',
          view: { kind: 'source', key: sourceKey(ask.target, ask.id) },
        }));
      } else if (ask !== undefined) {
        way.keep(ask.back);
        startFor(store, ask.about);
      }
    };

    heed();
    return onAsk(heed);
  }, [store, way]);

  // The host says when a question is up. It is this page's only while the page waits for a call: another window's change asks too.
  const [asking, setAsking] = useState(false);
  useEffect(() => client.onQuestion(setAsking), [client]);
  const waiting = asking && busy;
  // A host or a plugin that does not answer keeps the page loading for good: after a time the page says so, and can ask again.
  const [late, setLate] = useState<number | undefined>(undefined);
  const loading = snapshot.phase === 'loading';
  const limit = deps.limit ?? limited;
  useEffect(
    () =>
      loading
        ? limit(() => {
            setLate(turn);
          })
        : undefined,
    [limit, loading, turn],
  );
  // A tab that is closed takes a typed secret with it. A tab that is only left does not, so this is heard of the strip and outlives the page.
  useEffect(() => {
    watch(tabs);
  }, [tabs, watch]);
  useEffect(() => {
    if (held.loaded) {
      void credentials.declareMissing();
    }
  }, [credentials, held.loaded]);

  const act = useCallback((call: (signal: AbortSignal) => Promise<void>): void => {
    if (running.current !== undefined) {
      return;
    }

    const mine = new AbortController();
    running.current = mine;
    setBusy(true);
    setRefused(undefined);
    call(mine.signal)
      .catch((error: unknown) => {
        if (running.current === mine) {
          setRefused(sentenceOf(error));
        }
      })
      .finally(() => {
        if (running.current === mine) {
          running.current = undefined;
          setBusy(false);
        }
      });
  }, []);
  const stop = useCallback((): void => {
    running.current?.abort();
    running.current = undefined;
    setBusy(false);
  }, []);

  const kept = [...snapshot.kept.values()];
  const sources = kept.flatMap((each) => each.sources);
  const products = kept.flatMap((each) =>
    each.form === undefined || each.kind === 'none' ? [] : productsOf(each.keeper, each.form),
  );
  const iconOf = (of: Product | Source): string => {
    const type = 'datasource' in of ? typeOf(of.form, of.datasource) : of.type;
    // A plugin built before products has its own mark: its brand's, else its category's glyph.
    const entry = plugins?.getSnapshot().find((each) => each.id === of.keeper.target.plugin);
    const own =
      entry?.brand === undefined
        ? entry?.categoryGlyph
        : `Si${entry.brand.charAt(0).toUpperCase()}${entry.brand.slice(1)}`;
    return type === undefined || type.icon === '' ? (own ?? 'cable') : type.icon;
  };

  const serving = listed.filter((each) =>
    snapshot.providers.some((provider) => provider.pluginId === each.plugin),
  );
  const answered = useAnswers(client, said, listed, loaded, serving, turn);
  const offers = offered(answered.said, serving, products, sources);
  // A draft that is there is not thrown away for one that was found: the person is asked.
  const [replacing, setReplacing] = useState<Found>();
  const fill = (each: Found): void => {
    const draft = draftOf(page, each.product);
    const url = fieldsOf(each.product.form, each.product.type).find(
      (field) => field.type === 'url',
    );
    // A new draft, so that nothing typed or chosen for another goes with this one: no address of another, no sign-in, and the one connection that it was found in.
    const made = {
      ...draft,
      found: { keys: each.keys, address: each.address },
      from: `From ${wholeOf(each.where)} in ${each.called}`,
      values:
        url === undefined || each.address === '' ? new Map() : new Map([[url.name, each.address]]),
      share: new Set([keyOf({ plugin: each.about.plugin, connection: each.about.key })]),
      ticked: true,
    };
    store.set(() => ({ view: { kind: 'wizard' }, draft: startOfDraft(made) }));
  };

  const boundAt = (of: Source): string =>
    of.keeper.fixed ? of.datasource.id : of.keeper.target.connection;
  const heldBy = (of: Source) =>
    of.datasource.credentialSlot === ''
      ? undefined
      : boundTo(held.rows, of.keeper.target.plugin, boundAt(of), of.datasource.credentialSlot)?.row;
  const known = (plugin: string): boolean =>
    held.declared(plugin) !== undefined &&
    !held.statusFailed &&
    !held.problems.some((problem) => problem.plugin === plugin);
  const signInMissing = (of: Source): boolean =>
    typeOf(of.form, of.datasource)?.signInRequired === true &&
    known(of.keeper.target.plugin) &&
    heldBy(of) === undefined;
  const usersOf = (of: Source): readonly NamedConnection[] =>
    readersOf(snapshot, listed, of.keeper.target)
      .filter(
        (about) =>
          bindingOf(
            snapshot.routes.get(keyOf({ plugin: about.plugin, connection: about.key })),
            of.keeper.target,
            of.datasource.id,
          ) !== undefined,
      )
      .map(({ plugin, key, name }) => ({ plugin, key, name: nameOf(name) }));

  const reread = async (target: Target): Promise<readonly Source[] | undefined> => {
    // A plugin may have forgotten a sign-in with the change, and says so to nobody.
    credentials.retry(target.plugin);
    // The catalogues of every connection are read behind: a change is shown as soon as its own list and what is saved say it.
    const [after] = await Promise.all([reader.relist(target), reader.reroute()]);
    return after;
  };

  const standing: Page['standing'] = (of) =>
    standingOf({
      health: snapshot.health.find(
        (each) =>
          each.pluginId === of.keeper.target.plugin &&
          each.connection === of.keeper.target.connection &&
          each.datasource === of.datasource.id,
      ),
      signsIn: of.datasource.credentialSlot !== '',
      tested: state.tests.get(of.key)?.result,
      savedUntested: state.untested.has(of.datasource.id),
      signInMissing: signInMissing(of),
    });
  const rank = (of: Source): number => {
    const { role } = standing(of);
    return role === 'error' ? 0 : role === 'attention' ? 1 : 2;
  };

  const ordered = sources
    .map((of) => ({ of, rank: rank(of) }))
    .sort((a, b) => a.rank - b.rank)
    .map(({ of }) => of);
  const { view } = state;
  // What was opened; beside a list there is always one, the first that needs a person where none was.
  const named =
    view.kind === 'source' ? view.key : view.kind === 'overview' ? view.from : undefined;
  const selected =
    view.kind === 'source'
      ? view.key
      : layout === 'workbench'
        ? (ordered.find((of) => of.key === named) ?? ordered[0])?.key
        : undefined;

  const page: Page = {
    client,
    snapshot,
    state,
    store,
    credentials: held,
    connections: listed,
    sources,
    ordered,
    selected,
    products,
    iconOf,
    standing,
    signInOf: (of) => {
      const row = heldBy(of);
      return row === undefined ? undefined : nameOf(row.label);
    },
    boundCredential: (of) => heldBy(of)?.id,
    signInMissing,
    usersOf,
    way,
    found: offers.found,
    foundMore: offers.more,
    foundHidden: offers.hidden,
    notLookedAt: offers.notLookedAt,
    takeFound: (each: Found) => {
      const { draft } = store.getSnapshot();
      if (draft === undefined || draft.filled === typedIn(draft)) {
        fill(each);
      } else {
        setReplacing(each);
      }
    },
    hideFound: (each) => {
      act(async () => answered.hide(each));
    },
    usedFound: answered.take,
    sourceGone: answered.release,
    showFound: () => {
      act(async () => answered.show());
    },
    busy,
    asking: waiting,
    act,
    stop,
    refused,
    bindSignIn: (of) => {
      const slot = slotOf(of.form, typeOf(of.form, of.datasource));
      if (of.datasource.credentialSlot !== '' || slot === '') {
        setBinding(of);
        return;
      }

      // A source that names no slot sends no sign-in: it is saved with the slot, which the host asks about, and the sign-in is then bound.
      act(async () => {
        const named = { ...of.datasource, credentialSlot: slot };
        try {
          await client.save(of.keeper.target, named);
        } finally {
          await reread(of.keeper.target);
        }

        setBinding({ ...of, datasource: named });
      });
    },
    reread,
    reload: () => {
      setTurn((before) => before + 1);
      void credentials.refresh();
    },
    openPlugins:
      deps.openPlugins === undefined
        ? undefined
        : () => {
            deps.openPlugins?.(tabs);
          },
  };

  const route = (call: () => Promise<void>, about: Target, key?: string) => {
    act(async () => {
      try {
        await call();
      } finally {
        const before = reader.getSnapshot().bindings;
        await reader.reroute(about);
        if (key !== undefined) {
          const { bindings } = reader.getSnapshot();
          if (bindings === before) {
            store.saving.set(key, before);
          } else {
            store.saving.delete(key);
          }
        }

        settle();
        const rebinding = { about };
        heard.current = rebinding;
        store.set(() => ({ rebound: rebinding }));
      }
    });
  };

  const actionsFor = (provider: Target, datasource: string): UsedByActions => ({
    bind: (about, values) => {
      const key = bindingKey(provider, datasource, about);
      const drawn = () =>
        drawnBinding(
          reader.getSnapshot().bindings ?? [],
          keyOf(provider),
          datasource,
          keyOf(about),
        );
      const seen = drawn();
      route(
        async () => {
          store.saving.set(key, 'running');
          // What another window changed since is shown before it is replaced.
          if (values !== undefined) {
            await reader.resave();
            const now = drawn();
            const lost = changedElsewhere(
              seen,
              now,
              values,
              store.getSnapshot().names.get(key),
              nameOf(
                listed.find((each) => each.plugin === about.plugin && each.key === about.connection)
                  ?.name ?? about.connection,
              ),
            );
            if (lost !== undefined) {
              setRefused(lost === '' ? undefined : lost);
              return;
            }

            // Another window saved the same.
            if (
              [...values, ...(now?.values ?? [])].every(
                ({ name }) => nameIn(values, name) === savedName(now, name),
              )
            ) {
              return;
            }
          }

          await client.addBinding(about, provider, datasource, values, true);
        },
        about,
        key,
      );
    },
    name: (about, input, value, saved) => {
      const key = bindingKey(provider, datasource, about);
      const settled = !isUnsettled(store.saving, key, snapshot.bindings);
      store.name(key, (typed) => {
        const next = new Map(typed);
        if (value === saved && settled) {
          next.delete(input);
        } else {
          const reader = listed.find(
            (each) => each.plugin === about.plugin && each.key === about.connection,
          );
          next.set(input, {
            value,
            over: typed.get(input)?.over ?? saved,
            title: titleOf(
              snapshot,
              provider,
              datasource,
              nameOf(reader?.name ?? about.connection),
              input,
            ),
          });
        }

        return next;
      });
    },
    unbind: (about, bound) => {
      route(
        async () =>
          client.removeBinding(
            about,
            { plugin: bound.provider.pluginId, connection: bound.provider.connection },
            bound.datasource,
          ),
        about,
      );
    },
    prefer: (about, chosen) => {
      route(async () => {
        for (const each of chosen) {
          await client.setPreference(about, each.signal, each.source, each.datasource);
        }
      }, about);
    },
  });

  const add = (product?: string): void => {
    const chosen = products.find((each) => each.key === product);
    store.set(({ draft }) => ({
      tab: 'sources',
      view: { kind: 'wizard' },
      draft:
        chosen !== undefined
          ? draftOf(page, chosen)
          : (draft ?? { ...draftOf(page, products[0]), step: 'type' }),
    }));
  };

  const loadConnections = async (plugin: string): Promise<boolean> => {
    await connections?.store.reload(plugin);
    // It never rejects: the list says that the load failed.
    return connections?.store.getSnapshot().failed !== true;
  };

  const waited = loading && late === turn;
  const opened = view.kind === 'source' ? sources.find((each) => each.key === view.key) : undefined;
  const onSaved = (made: Datasource, product: Product): void => {
    // A plugin that tries no sign-in before a save gets it bound now.
    if (product.type?.triesSignIn !== true && slotOf(product.form, product.type) !== '') {
      setBinding({
        key: '',
        keeper: product.keeper,
        form: product.form,
        datasource: made,
        leaves: true,
      });
    } else {
      way.leave();
    }
  };

  /** From Coverage: the source is for one connection, and saving or leaving the steps comes back. */
  const addFor = (about: Target): void => {
    way.keep(() => {
      store.set(() => ({ tab: 'coverage' }));
    });
    startFor(store, about);
  };

  const covering = state.tab === 'coverage';
  const adding = !covering && view.kind === 'wizard' && state.draft !== undefined;
  // With nothing to list, both layouts show the same start.
  const beside = layout === 'workbench' && (sources.length > 0 || adding);
  /** A view that is a document: it scrolls, and is found where it was left. */
  const document_ = (at: string, children: ReactNode) => (
    <Scroller store={store} at={at} className={styles.page} scrolls="body">
      {children}
    </Scroller>
  );
  let body;
  if (snapshot.phase === 'failed') {
    body = document_(
      'failed',
      <ErrorBody title="Couldn't read data sources" onRetry={page.reload} />,
    );
  } else if (waited && snapshot.providers.length === 0) {
    body = document_(
      'failed',
      <ErrorBody title="Omniview has not answered" onRetry={page.reload} />,
    );
    // Neither layout is drawn until the choice is known, so that the other one never flashes.
  } else if (layout === undefined || (loading && !waited && !adding)) {
    body = document_('loading', <LoadingBody label="Loading data sources" columns={1} />);
  } else if (covering) {
    body = (
      <Coverage
        page={page}
        actionsFor={actionsFor}
        onAdd={addFor}
        late={waited}
        loadConnections={loadConnections}
      />
    );
  } else if (beside) {
    body = (
      <SourceWorkbench
        page={page}
        actionsFor={actionsFor}
        onAdd={add}
        onSaved={onSaved}
        late={waited}
      />
    );
  } else if (adding) {
    body = <Wizard page={page} onSaved={onSaved} />;
  } else if (opened !== undefined) {
    body = document_(
      `source:${opened.key}`,
      <SourceView
        page={page}
        source={opened}
        actions={actionsFor(opened.keeper.target, opened.datasource.id)}
      />,
    );
  } else if (snapshot.providers.length === 0 && snapshot.idle.length === 0) {
    body = document_(
      'overview',
      <EmptyState
        icon="cable"
        title="No data sources to set up"
        hint="No connection of a plugin takes one."
      />,
    );
  } else {
    body = document_(
      'overview',
      <Overview page={page} actionsFor={actionsFor} onAdd={add} late={waited} />,
    );
  }

  let sheet;
  if (binding !== undefined) {
    const { keeper, form, datasource } = binding;
    const plugin = keeper.target.plugin;
    const slot =
      datasource.credentialSlot === ''
        ? slotOf(form, typeOf(form, datasource))
        : datasource.credentialSlot;
    const declared = held.declared(plugin);
    const takes = declared?.slots.find((each) => each.name === slot);
    const title = takes?.title === undefined || takes.title === '' ? slot : takes.title;
    const pins = form.credentialSlots.find((each) => each.name === slot)?.origins ?? [];
    const none = takes !== undefined && credentialsFor(held.rows, plugin, takes).length === 0;
    const sent = destinations(form, binding);
    const named = nameOf(datasource.name);
    const of = keeper.fixed ? datasource.id : keeper.target.connection;
    const mode: BindMode = {
      kind: 'change',
      plugin,
      meta: named,
      use: {
        connection: of,
        slot,
        slotTitle: title,
        name: keeper.fixed ? named : keeper.name,
        connected: !keeper.fixed && keeper.connected,
      },
      current: boundTo(held.rows, plugin, of, slot)?.row,
    };
    const note = (
      <Stack gap={8}>
        {sent.map((line) => (
          <Text key={line}>{line}</Text>
        ))}
        {sent.length === 0 && pins.length === 0 ? (
          <Text>Where it is sent cannot be read from these settings.</Text>
        ) : null}
        {pins.length === 0 ? null : (
          <Text>{`It goes only to ${pins.map((pin) => plain(pin, BOUNDS.label)).join(', ')}.`}</Text>
        )}
        {keeper.fixed ? null : (
          <Text>{`Every data source on ${keeper.name} that uses this slot gets the credential.`}</Text>
        )}
        {none && deps.openCredentials !== undefined ? (
          <Button
            onClick={() => {
              deps.openCredentials?.(tabs);
            }}
          >
            Open Credentials
          </Button>
        ) : null}
      </Stack>
    );
    sheet = (
      <BindSheet
        mode={mode}
        rows={held.rows}
        connectionsOf={held.connectionsOf}
        store={credentials}
        onClose={() => {
          setBinding(undefined);
          if (binding.leaves === true) {
            way.leave();
          }
        }}
        note={note}
        builtIn={keeper.fixed}
      />
    );
  }

  // No command while it is not known what could be added: a reason printed under the title, and gone a moment later, moves the title.
  const addable = products.length > 0 || snapshot.phase === 'ready';
  // One primary a view: the steps that add a source and an edit have their own, and the page's commands stand aside.
  const editing = (beside ? selected : opened?.key) ?? '';
  const busyWith = !covering && (adding || (view.kind !== 'native' && state.edits.has(editing)));
  const showTab = (tab: string): void => {
    store.set(() => ({ tab: tab as Tab }));
  };

  return (
    <ViewFrame
      label="Data sources"
      fill
      header={
        <div className={styles.headerArea} data-page-top="">
          <PageHeader
            title="Data sources"
            tile={{ icon: 'cable' }}
            commands={
              busyWith
                ? undefined
                : {
                    primary: addable
                      ? {
                          id: 'add',
                          label: 'Add source',
                          icon: 'plus',
                          disabledReason:
                            products.length === 0 ? 'No installed plugin takes one.' : undefined,
                          tipReason: true,
                          onSelect: () => {
                            add();
                          },
                        }
                      : undefined,
                    utility: { id: 'refresh', label: 'Refresh', onSelect: page.reload },
                  }
            }
          />
          {/* It lies over the header, so that nothing moves when it comes and goes; its region stays, so that it is read out. */}
          <div role="status" className={styles.waiting}>
            {waiting ? (
              <>
                <StatusMark role="progress" />
                <Text variant="caption">Waiting for approval…</Text>
              </>
            ) : null}
          </div>
        </div>
        // The switch is of the Sources tab's layouts, and there is one once there is a source to arrange. It stands at the end of the tabs' row, which keeps its height without it. The count's box is there before the count, so that the next tab does not move when it arrives.
      }
      tabs={
        <div
          className={styles.tabRow}
          data-uncounted={snapshot.phase === 'ready' || waited ? undefined : ''}
        >
          <Tabs
            id="data-sources"
            label="Data sources"
            selected={state.tab}
            onSelect={showTab}
            tabs={[
              { id: 'sources', label: 'Sources', count: sources.length },
              { id: 'coverage', label: 'Coverage' },
            ]}
          />
          {covering || sources.length === 0 ? null : (
            <LayoutSwitch
              page="Data sources"
              layouts={LAYOUT_OPTIONS}
              value={layout ?? ''}
              onValueChange={choose}
            />
          )}
        </div>
      }
    >
      <div className={styles.tabBody}>
        <TabPanel id="data-sources" selected={state.tab}>
          {body}
        </TabPanel>
      </div>
      {sheet}
      {replacing === undefined ? null : (
        <Question
          of="draft"
          title="Discard your changes?"
          icon="pencil"
          tier="plain"
          tone="danger"
          message={`${nameOf(store.getSnapshot().draft?.name ?? '')} is not saved.`}
          confirmLabel="Discard"
          onCancel={() => {
            setReplacing(undefined);
          }}
          onConfirm={() => {
            setReplacing(undefined);
            forgetSecrets(store);
            fill(replacing);
          }}
        />
      )}
    </ViewFrame>
  );
}

/** The Data sources page over `deps`: the host page the window registers (`registerHostPage`). Its palette command, "Data sources", comes from the registry. */
export function createDataSourcesPage(deps: DataSourcesPageDeps): HostPageDefinition {
  // One for the window: what a person typed is still there when the tab is shown again.
  const store = createPageStore();
  const way = createWay();
  const kept = createKept();
  const watched = new WeakSet<TabsStore>();
  const watch = (tabs: TabsStore): void => {
    if (watched.has(tabs)) {
      return;
    }

    watched.add(tabs);
    const own = () => {
      const { order, tabs: open } = tabs.getSnapshot();
      return order.filter((id) => {
        const route = open[id]?.location.route;
        return (
          route?.kind === undefined &&
          route?.plugin === HOST_PLUGIN &&
          route.contribution === DATA_SOURCES_PAGE
        );
      });
    };

    // A close of the page's last tab forgets a typed secret, so the tab is marked while there is one: whatever would close it asks first.
    const mark = (): void => {
      const secret = holdsTypedSecret(store.getSnapshot().draft);
      for (const id of own()) {
        tabs.setUnsaved(id, secret);
      }
    };

    store.subscribe(mark);
    tabs.subscribe(() => {
      if (own().length === 0) {
        forgetSecrets(store);
      } else {
        mark();
      }
    });
  };

  return {
    id: DATA_SOURCES_PAGE,
    title: 'Data sources',
    icon: 'cable',
    layout: 'frame',
    Page: ({ connections, plugins, tabs }) => (
      <DataSourcesView
        deps={deps}
        store={store}
        way={way}
        kept={kept}
        watch={watch}
        connections={connections}
        plugins={plugins}
        tabs={tabs}
      />
    ),
  };
}
