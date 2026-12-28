import {
  ConfirmDialog,
  ErrorBody,
  LoadingBody,
  NavList,
  Notice,
  PageHeader,
  ViewFrame,
  Workbench,
  type NavListGroup,
} from '@omniviewdev/kit';
import {
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
} from 'react';
import type { ConnectionsStore } from '../connections';
import type { PluginSource } from '../context/contributions';
import { useHeldDraft } from '../../../shell/useHeldDraft';
import { Detail, type Actions } from './Detail';
import { draftOf, drawnBy, questionOf, resetField, saved, type Draft } from './draft';
import { createDrafts, DraftsContext } from './drafts';
import {
  createRows,
  groupBy,
  isOverridden,
  itemsOf,
  packNames,
  wordsOf,
  type Item,
  type OwnItem,
} from './items';
import { createSearch, SearchContext } from './Marked';
import { Matches } from './Matches';
import styles from './ResourceVisualsPage.module.css';
import {
  createVisualDocumentStore,
  EMPTY_VISUAL_DOCUMENT,
  moved,
  skippedRules,
  visualProblem,
  withPack,
  withRules,
  withType,
  type VisualCatalog,
  type VisualDocument,
  type VisualEngineClient,
  type VisualSettingsClient,
} from './rules';
import { usePreview } from './usePreview';
import { VisualList, type Filters } from './VisualList';

// The Resource Visuals page of the host: every rule that gives a resource its icon, its color and its spoken name, the packs of the plugins and the person's own, with what each matches in the live store. A pack's rule is overridden and not
// changed. The backend's engine applies all of it: this edits the one document the host stores and asks the engine what it knows and what a draft would do.

const ALL = 'all';
const YOURS = 'yours';

const newId = (): string =>
  `user/${Array.from(crypto.getRandomValues(new Uint32Array(2)), (part) => part.toString(16).padStart(8, '0')).join('')}`;

const NO_ITEMS: readonly Item[] = [];

/** An entry for a rule that is not saved yet. */
const freshItem = (id: string): OwnItem => ({
  kind: 'own',
  key: id,
  id,
  heading: 'Yours',
  name: 'New rule',
  what: [],
  matches: 0,
  shown: undefined,
  stored: [],
  enabled: true,
  issue: undefined,
  text: 'new rule',
});

const isIn = (item: Item, place: string): boolean =>
  place === ALL ||
  (place === YOURS
    ? item.kind === 'own' || isOverridden(item)
    : item.kind !== 'own' && item.pack.id === place);

type CatalogState = { readonly catalog?: VisualCatalog; readonly problem?: string };

/** What the engine knows, asked again whenever the stored document changes, when the page comes back to the front and when the person asks. */
function useCatalog(engine: VisualEngineClient, document: VisualDocument) {
  const [state, setState] = useState<CatalogState>({});
  const [turn, setTurn] = useState(0);
  useEffect(() => {
    let live = true;
    engine.catalog().then(
      (catalog) => {
        if (live) {
          setState({ catalog });
        }
      },
      (error: unknown) => {
        if (live) {
          setState((before) => ({
            ...before,
            problem: visualProblem(error, 'What the visual engine knows is unavailable.'),
          }));
        }
      },
    );
    return () => {
      live = false;
    };
  }, [engine, document, turn]);
  const again = useCallback(() => {
    setTurn((before) => before + 1);
  }, []);
  useEffect(() => {
    window.addEventListener('focus', again);
    return () => {
      window.removeEventListener('focus', again);
    };
  }, [again]);
  return { ...state, again };
}

export type ResourceVisualsPageProps = {
  readonly engine: VisualEngineClient;
  readonly settings: () => VisualSettingsClient;
  /** The window's connections: what a person calls them. */
  readonly connections?: Pick<ConnectionsStore, 'subscribe' | 'getSnapshot'> | undefined;
  readonly plugins?: Pick<PluginSource, 'getSnapshot'> | undefined;
};

export function ResourceVisualsPage({
  engine,
  settings,
  connections,
  plugins,
}: ResourceVisualsPageProps) {
  const [store] = useState(() => createVisualDocumentStore(settings()));
  const { phase, document } = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const { catalog, problem: unread, again } = useCatalog(engine, document);
  const [place, setPlace] = useState(ALL);
  const [query, setQuery] = useState('');
  const [filters, setFilters] = useState<Filters>({ used: false, overridden: false });
  const [selected, setSelected] = useState<string>();
  const [opened, setOpened] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [resetting, setResetting] = useState<{ busy: boolean; problem?: string }>();
  const [search] = useState(createSearch);
  const [drafts] = useState(createDrafts);
  const [rowsOf] = useState(createRows);
  const drafting = useSyncExternalStore(drafts.subscribe, drafts.getSnapshot);
  // The field keeps up with the typing: the list follows when there is time for it.
  const needle = useDeferredValue(query.trim().toLowerCase());
  useLayoutEffect(() => {
    search.set(needle);
  }, [search, needle]);

  const [first] = drafting.values();
  useHeldDraft(
    first === undefined
      ? undefined
      : drafting.size === 1
        ? first.item.kind === 'own' && first.draft.name.trim() !== ''
          ? first.draft.name
          : first.item.name
        : `${String(drafting.size)} visuals`,
  );

  const known = useMemo(
    () => (catalog === undefined ? NO_ITEMS : itemsOf(catalog, document)),
    [catalog, document],
  );
  // The keys of new rules alone: a key typed in a form changes the drafts and not the list.
  const fresh = [...drafting.values()]
    .filter(({ item }) => item.kind === 'own' && item.stored.length === 0)
    .map(({ item }) => item.key)
    .join('\n');
  const items = useMemo((): readonly Item[] => {
    const held = new Set(known.map((item) => item.key));
    const made = fresh === '' ? [] : fresh.split('\n').filter((id) => !held.has(id));
    return made.length === 0 ? known : [...made.map(freshItem), ...known];
  }, [known, fresh]);
  const found = useMemo(
    () => (needle === '' ? items : items.filter((item) => item.text.includes(needle))),
    [items, needle],
  );
  const here = useMemo(() => found.filter((item) => isIn(item, place)), [found, place]);
  const listed = useMemo(
    () =>
      here.filter(
        (item) =>
          (!filters.used || item.matches > 0) && (!filters.overridden || isOverridden(item)),
      ),
    [here, filters],
  );
  const rows = useMemo(() => rowsOf(listed), [rowsOf, listed]);
  const item = items.find(({ key }) => key === selected) ?? listed[0];
  const current = item === undefined ? undefined : drafting.get(item.key);
  const question = useMemo(
    () => (item === undefined ? undefined : questionOf(item, current?.draft)),
    [item, current?.draft],
  );
  const answer = usePreview(engine, item?.key ?? '', question, catalog);

  const change = async (update: (held: VisualDocument) => VisualDocument): Promise<void> =>
    store.change(update);
  const put = (of: Item, draft: Draft): void => {
    if (catalog !== undefined) {
      drafts.set(of.key, { item: of, draft, tile: drawnBy(of, draft, catalog) });
    }
  };
  const skipped = skippedRules(catalog?.userIssues ?? []);
  const own = known.filter((each): each is OwnItem => each.kind === 'own');
  const at = own.findIndex(({ key }) => key === item?.key);
  const actions: Actions = {
    begin: (of, field) => {
      const draft = draftOf(of);
      put(of, field === undefined ? draft : resetField(of, draft, field));
    },
    change: put,
    cancel: (of) => {
      drafts.set(of.key, undefined);
    },
    save: async (of, draft) => {
      await change((held) => saved(held, of, draft));
      drafts.set(of.key, undefined);
    },
    reset: async (of) => {
      await change((held) =>
        of.kind === 'rule'
          ? withRules(held, [], of.mine, false)
          : of.kind === 'type'
            ? withType(held, of.type.target, undefined, of.mine)
            : held,
      );
    },
    enable: async (of, enabled) => {
      if (of.kind === 'own') {
        await change((held) =>
          withRules(
            held,
            of.stored.flatMap(({ rule }) =>
              rule === undefined ? [] : [{ ...rule, enabled: enabled ? undefined : false }],
            ),
            of.stored,
            false,
          ),
        );
      }
    },
    move: async (of, step) => {
      const other = own[own.findIndex(({ key }) => key === of.key) + step];
      if (of.kind === 'own' && other !== undefined) {
        await change((held) => moved(held, of.stored, other.stored, step, skipped));
      }
    },
    remove: async (of) => {
      if (of.kind === 'own') {
        await change((held) => withRules(held, [], of.stored, false));
        drafts.set(of.key, undefined);
      }
    },
  };

  const listing = connections?.getSnapshot().connections;
  const connectionName = (plugin: string, key: string): string =>
    listing?.find((each) => each.plugin === plugin && each.key === key)?.name ??
    catalog?.connections.find((each) => each.plugin === plugin && each.id === key)?.name ??
    key;
  const names = catalog === undefined ? [] : packNames(catalog, document);
  const blocked = phase === 'ready' ? undefined : 'Unavailable';
  const countIn = (of: string): number => found.filter((each) => isIn(each, of)).length;
  const groups: readonly NavListGroup[] = [
    {
      id: 'lead',
      items: [
        { id: ALL, label: 'All', visual: { fallback: 'layers' }, count: countIn(ALL) },
        { id: YOURS, label: 'Yours', visual: { fallback: 'user' }, count: countIn(YOURS) },
      ],
    },
    ...[...groupBy(names, (pack) => pack.plugin)].map(([plugin, packs]) => ({
      id: plugin,
      label: plugins?.getSnapshot().find((entry) => entry.id === plugin)?.name ?? wordsOf(plugin),
      items: packs.map((pack) => ({
        id: pack.id,
        label: pack.name,
        visual: { fallback: 'package' as const },
        count: countIn(pack.id),
        toggle: {
          checked: pack.enabled,
          label: `Use ${pack.name}`,
          disabledReason: blocked,
          onCheckedChange: (enabled: boolean) => {
            setProblem(undefined);
            change((held) => withPack(held, pack.id, enabled)).catch((error: unknown) => {
              setProblem(visualProblem(error, 'The pack could not be changed.'));
            });
          },
        },
      })),
    })),
  ];
  const issues = catalog?.packs.find((pack) => pack.id === place)?.issues ?? [];
  const start = (): void => {
    const of = freshItem(newId());
    put(of, {
      name: '',
      target: undefined,
      style: {},
      conditions: [],
      parts: [''],
      propagate: false,
      seen: [],
      seenType: undefined,
    });
    setPlace(YOURS);
    setQuery('');
    setFilters({ used: false, overridden: false });
    setSelected(of.key);
    setOpened(true);
  };

  const header = (
    <PageHeader
      title="Resource Visuals"
      tile={{ icon: 'paintbrush' }}
      commands={{
        secondary: [
          {
            id: 'new',
            label: 'New rule',
            icon: 'plus',
            disabledReason: blocked ?? (catalog === undefined ? 'Loading' : undefined),
            tipReason: true,
            onSelect: start,
          },
        ],
        menu: [
          {
            id: 'reset',
            label: 'Reset visual rules…',
            destructive: true,
            onSelect: () => {
              setResetting({ busy: false });
            },
          },
        ],
      }}
    />
  );
  const failed = phase === 'failed' ? 'The visual rules are unavailable.' : unread;
  let body;
  if (catalog === undefined || phase === 'loading') {
    body = (
      <ViewFrame label="Resource Visuals" fill header={header}>
        {failed === undefined ? (
          <LoadingBody label="Loading Resource Visuals" columns={1} />
        ) : (
          <ErrorBody
            title={failed}
            onRetry={() => {
              void store.refresh();
              again();
            }}
          />
        )}
      </ViewFrame>
    );
  } else {
    body = (
      <Workbench
        header={header}
        grows="list"
        chosen={opened}
        back={{
          label: 'Visuals',
          onBack: () => {
            setOpened(false);
          },
        }}
        navigation={
          <NavList
            id="visuals"
            label="Rules"
            groups={groups}
            selected={place}
            onSelect={setPlace}
          />
        }
        list={
          <div
            className={styles.list}
            role="tabpanel"
            id="visuals-panel"
            aria-labelledby={`visuals-tab-${place}`}
          >
            {[failed, problem, ...issues.map((issue) => issue.message)].map((message) =>
              message === undefined ? null : (
                <div key={message} className={styles.notice}>
                  <Notice tone={message === failed || message === problem ? 'error' : 'warning'}>
                    {message}
                  </Notice>
                </div>
              ),
            )}
            <VisualList
              rows={rows}
              selected={item?.key}
              query={query}
              shown={listed.length}
              counts={{
                used: here.filter((each) => each.matches > 0).length,
                overridden: here.filter(isOverridden).length,
              }}
              filters={filters}
              onQuery={setQuery}
              onFilters={setFilters}
              onSelect={setSelected}
              onOpen={(key) => {
                setSelected(key);
                setOpened(true);
              }}
            />
          </div>
        }
        detail={
          item === undefined ? null : (
            <Detail
              key={item.key}
              item={item}
              drafting={current}
              catalog={catalog}
              engine={engine}
              packs={new Map(names.map((pack) => [pack.id, pack.name]))}
              neighbours={{ above: at > 0, below: at >= 0 && at < own.length - 1 }}
              blocked={blocked}
              actions={actions}
              answer={answer}
            />
          )
        }
        panel={
          item === undefined ? undefined : (
            <Matches
              key={item.key}
              answer={answer}
              drafted={current !== undefined}
              nameOf={connectionName}
            />
          )
        }
      />
    );
  }

  return (
    <>
      <SearchContext value={search}>
        <DraftsContext value={drafts}>{body}</DraftsContext>
      </SearchContext>
      {resetting === undefined ? null : (
        <ConfirmDialog
          title="Reset visual rules?"
          message="This deletes your rules and turns every rule pack back on."
          confirmLabel="Reset"
          tone="danger"
          busy={resetting.busy}
          phase={resetting.busy ? 'pending' : undefined}
          error={resetting.problem}
          onCancel={() => {
            setResetting(undefined);
          }}
          onConfirm={() => {
            setResetting({ busy: true });
            change((held) =>
              held.rules.length + held.types.length + held.disabledPacks.length === 0
                ? held
                : EMPTY_VISUAL_DOCUMENT,
            ).then(
              () => {
                for (const key of drafts.getSnapshot().keys()) {
                  drafts.set(key, undefined);
                }

                setResetting(undefined);
              },
              (error: unknown) => {
                setResetting({
                  busy: false,
                  problem: visualProblem(error, 'The visual rules could not be reset.'),
                });
              },
            );
          }}
        />
      )}
    </>
  );
}
