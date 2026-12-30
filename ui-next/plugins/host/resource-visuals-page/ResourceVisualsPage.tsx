import { within } from '../../../shell/within';
import {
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
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import { labelIn } from '../../../shell/connections/labels';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import type { PluginSource } from '../../loader/pluginSource';
import { REFRESH_LIMIT_MS } from '../../../page/useRefreshFeedback';
import { useHeldDraft } from '../../../shell/useHeldDraft';
import { Detail, type Actions } from './Detail';
import {
  draftOf,
  drawnBy,
  madeOf,
  questionOf,
  removed,
  resetField,
  saved,
  turned,
  type Draft,
} from './draft';
import { createDrafts, DraftsContext, kept, standingOf, textOf, type Drafting } from './drafts';
import { createFocusNext, FocusNextContext } from './focus';
import {
  createRows,
  groupBy,
  isBare,
  isOverridden,
  itemsOf,
  packNames,
  wordsOf,
  type Item,
  type OwnItem,
} from './items';
import { base64Of, IMAGE_LIMIT } from './image';
import { createSearch, SearchContext } from './Marked';
import { Matches } from './Matches';
import styles from './ResourceVisualsPage.module.css';
import {
  createVisualDocumentStore,
  EMPTY_VISUAL_DOCUMENT,
  moved,
  skippedRules,
  tellProblem,
  UNSEEN,
  visualProblem,
  withPack,
  type VisualCatalog,
  type VisualDocument,
  type VisualEngineClient,
  type VisualSettingsClient,
} from './rules';
import { usePreview } from './usePreview';
import { VisualList, type Filters } from './VisualList';
import { Question } from '../../../shell/Question';

// The Resource Visuals page of the host: every rule that gives a resource its icon, its color and its spoken name, the packs of the plugins and the person's own, with what each matches in the live store. A pack's rule is overridden and not
// changed. The backend's engine applies all of it: this edits the one document the host stores and asks the engine what it knows and what a draft would do.

const ALL = 'all';
const YOURS = 'yours';

const newId = (): string =>
  `user/${Array.from(crypto.getRandomValues(new Uint32Array(2)), (part) => part.toString(16).padStart(8, '0')).join('')}`;

/** Whether no control has the focus, or one that a finished step takes away. */
const focusIsFree = (): boolean => {
  const { activeElement } = document;
  return (
    activeElement === document.body || activeElement?.closest('[data-visual-commands]') != null
  );
};

const NO_ITEMS: readonly Item[] = [];
const NONE = { subscribe: () => () => undefined, getSnapshot: () => undefined } as const;

let uploads = 0;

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
  changes: [],
  type: undefined,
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
  const connected = useSyncExternalStore(
    connections?.subscribe ?? NONE.subscribe,
    connections?.getSnapshot ?? NONE.getSnapshot,
  );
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
  const [focusNext] = useState(createFocusNext);
  const offset = useRef(0);
  const drafting = useSyncExternalStore(drafts.subscribe, drafts.getSnapshot);
  // The field keeps up with the typing: the list follows when there is time for it.
  const needle = useDeferredValue(query.trim().toLowerCase());
  useLayoutEffect(() => {
    search.set(needle);
  }, [search, needle]);

  // What there is to lose marks the tab: a close, a quit and the cap of the pages ask or wait for it.
  const unsaved = [...drafting.values()].filter(({ touched }) => touched);
  const [first] = unsaved;
  useHeldDraft(
    first === undefined
      ? undefined
      : unsaved.length === 1
        ? first.item.kind === 'own' && first.draft.name.trim() !== ''
          ? first.draft.name
          : first.item.name
        : `${String(unsaved.length)} visuals`,
    HOST_PLUGIN,
  );

  const known = useMemo(
    () => (catalog === undefined ? NO_ITEMS : itemsOf(catalog, document)),
    [catalog, document],
  );
  const byKey = useMemo(() => new Map(known.map((item) => [item.key, item])), [known]);
  // The entries that are there for their draft alone: new rules, and those that are gone since. By their keys, so that a key typed in a form changes the drafts and not the list.
  const alone = useMemo(
    () => [...drafting.keys()].filter((key) => !byKey.has(key)).join('\n\n'),
    [byKey, drafting],
  );
  const items = useMemo((): readonly Item[] => {
    const held = drafts.getSnapshot();
    const left =
      alone === '' ? [] : alone.split('\n\n').flatMap((key) => held.get(key)?.item ?? []);
    return left.length === 0 ? known : [...left, ...known];
  }, [known, alone, drafts]);
  const found = useMemo(
    () => (needle === '' ? items : items.filter((item) => item.text.includes(needle))),
    [items, needle],
  );
  const here = useMemo(() => found.filter((item) => isIn(item, place)), [found, place]);
  const listed = useMemo(
    () =>
      here.filter(
        (item) =>
          (!filters.used || (item.matches ?? 0) > 0) && (!filters.overridden || isOverridden(item)),
      ),
    [here, filters],
  );
  const rows = useMemo(() => rowsOf(listed), [rowsOf, listed]);
  // The chosen entry may be part of another by now, with its draft.
  const chosen = items.some(({ key }) => key === selected)
    ? selected
    : [...drafting.values()].find(({ from }) => selected !== undefined && from?.includes(selected))
        ?.item.key;
  const item = items.find(({ key }) => key === chosen) ?? listed[0];
  const current = item === undefined ? undefined : drafting.get(item.key);
  const question = useMemo(
    () => (item === undefined ? undefined : questionOf(item, current?.draft)),
    [item, current?.draft],
  );
  const answer = usePreview(engine, item?.key ?? '', question, catalog);

  const standing = current === undefined ? 'same' : standingOf(current, byKey.get(item?.key ?? ''));

  const change = async (update: (held: VisualDocument) => VisualDocument): Promise<void> => {
    let answered: ((inTime: boolean) => void) | undefined;
    try {
      // The drafts of this window stand on what it writes itself.
      await store.change((held) => {
        const next = update(held);
        answered =
          catalog === undefined || next === held ? undefined : drafts.wrote(catalog, held, next);
        return next;
      }, drafts.follow);
      answered?.(true);
    } catch (error) {
      answered?.(false);
      // What is there now says why, where another window wrote.
      void store.refresh();
      throw error;
    }
  };
  const drawn = (of: Item, draft: Draft) => drawnBy(of, draft, catalog!);
  const skipped = skippedRules(catalog?.userIssues ?? []);
  const own = known.filter((each): each is OwnItem => each.kind === 'own');
  const at = own.findIndex(({ key }) => key === item?.key);
  const selectedNow = useRef<string>(undefined);
  useLayoutEffect(() => {
    selectedNow.current = item?.key;
  });
  const settle = useCallback((): void => {
    // The person may be elsewhere by now.
    if (
      catalog !== undefined &&
      drafts.settle(byKey).some((key) => key === selectedNow.current) &&
      focusIsFree()
    ) {
      focusNext.ask('commands');
    }
  }, [catalog, byKey, drafts, focusNext]);
  useLayoutEffect(settle, [settle, drafting]);
  const actions: Actions = {
    begin: (of, field) => {
      const draft = field === undefined ? draftOf(of) : resetField(of, draftOf(of), field);
      focusNext.ask('form');
      drafts.begin(of.key, {
        item: of,
        draft,
        tile: drawn(of, draft),
        touched: field !== undefined,
      });
    },
    change: (of, draft) => {
      drafts.update(of.key, (held) =>
        held.busy === 'saving'
          ? held
          : {
              ...held,
              draft,
              tile: drawn(of, draft),
              touched: true,
              sent: held.sent && { ...held.sent, edited: true },
            },
      );
    },
    image: (of, file) => {
      if (file.size > IMAGE_LIMIT) {
        drafts.update(of.key, (held) => ({ ...held, problem: 'The image is larger than 256 KB.' }));
        return;
      }

      const upload = ++uploads;
      drafts.update(of.key, (held) => ({
        ...held,
        busy: 'uploading',
        upload,
        problem: undefined,
        sent: held.sent && { ...held.sent, edited: true },
      }));
      const answered = (more: Partial<Drafting>, style?: Draft['style']): void => {
        // A draft that was cancelled meanwhile, and one begun since, is not the one that asked. One that went to another entry is.
        const key = [...drafts.getSnapshot()].find(([, held]) => held.upload === upload)?.[0];
        drafts.update(key ?? of.key, (held) => {
          if (held.upload !== upload) {
            return held;
          }

          const draft =
            style === undefined
              ? held.draft
              : { ...held.draft, style: { ...held.draft.style, ...style } };
          return {
            ...held,
            ...more,
            busy: undefined,
            upload: undefined,
            draft,
            tile: drawn(held.item, draft),
            touched: true,
            sent: held.sent && { ...held.sent, edited: true },
          };
        });
      };
      base64Of(file)
        .then(async (data) =>
          within(
            of.kind === 'type'
              ? engine.putPicture(file.name, data)
              : engine.putAsset(file.name, data),
            'The host did not answer. The image was not added.',
            REFRESH_LIMIT_MS,
          ),
        )
        .then(
          ({ id }) => {
            answered({}, { asset: id, icon: undefined });
          },
          (error: unknown) => {
            answered({ problem: visualProblem(error, 'The image could not be added.') });
          },
        );
    },
    cancel: (of) => {
      drafts.end(of.key);
      if (byKey.has(of.key)) {
        focusNext.ask('commands');
      } else {
        focusNext.ask('list');
        setSelected(undefined);
        setOpened(false);
      }
    },
    save: (of) => {
      const draft = drafts.getSnapshot().get(of.key)?.draft;
      if (draft === undefined) {
        return;
      }

      drafts.update(of.key, (held) => ({ ...held, busy: 'saving', problem: undefined }));
      change((held) => {
        const after = saved(held, of, draft);
        const sent = { text: textOf(madeOf(after, of, draft)), edited: false };
        drafts.update(of.key, (drafting) => ({ ...drafting, sent }));
        return after;
      }).then(
        () => {
          // The person may be elsewhere by now.
          if (selectedNow.current === of.key && focusIsFree()) {
            focusNext.ask('commands');
          }

          drafts.end(of.key);
        },
        (error: unknown) => {
          drafts.update(of.key, (held) => ({ ...held, busy: undefined }));
          tellProblem(error, 'The visual rules could not be saved.', (next) => {
            drafts.update(of.key, (held) => {
              const problem = next(held.problem);
              return problem === held.problem ? held : { ...held, problem };
            });
          });
        },
      );
    },
    keep: (of) => {
      const now = byKey.get(of.key);
      focusNext.ask('form');
      drafts.update(of.key, (held) => kept(held, now));
    },
    reset: async (of) => {
      await change((held) => removed(held, of));
      focusNext.ask('commands');
    },
    enable: async (of, enabled) => change((held) => turned(held, of, enabled)),
    move: async (of, step) => {
      const from = own.findIndex(({ key }) => key === of.key);
      await change((held) =>
        moved(
          held,
          own.map(({ stored }) => stored),
          from,
          step,
          skipped,
        ),
      );
    },
    remove: async (of) => {
      await change((held) => removed(held, of));
      focusNext.ask('list');
      drafts.end(of.key);
      setSelected(undefined);
      setOpened(false);
    },
  };

  const connectionName = (plugin: string, key: string): string =>
    labelIn(connected?.connections ?? [], plugin, key) ??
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
        ...(pack.broken
          ? { status: { role: 'attention' as const, label: 'Could not be read' } }
          : {
              toggle: {
                checked: pack.enabled,
                label: `Use ${pack.name}`,
                disabledReason: blocked,
                onCheckedChange: (enabled: boolean) => {
                  setProblem(undefined);
                  change((held) => withPack(held, pack.id, enabled)).catch((error: unknown) => {
                    tellProblem(error, 'The pack could not be changed.', setProblem);
                  });
                },
              },
            }),
      })),
    })),
  ];
  const issues = [
    ...(document.damaged === true
      ? (catalog?.overrideIssues.filter(({ index }) => index < 0) ?? []).map(
          ({ message }) => `${message} Your next change of a type or pack replaces them.`,
        )
      : []),
    ...(catalog?.packs.find((pack) => pack.id === place)?.issues.map(({ message }) => message) ??
      []),
  ];
  const start = (): void => {
    const of = freshItem(newId());
    const draft: Draft = {
      name: '',
      target: undefined,
      style: {},
      conditions: [],
      parts: [''],
      propagate: false,
      seen: UNSEEN,
    };
    focusNext.ask('form');
    drafts.begin(of.key, { item: of, draft, tile: drawn(of, draft), touched: false });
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
            focusNext.ask('list');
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
            {[failed, problem, ...issues].map((message) =>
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
                used: here.filter((each) => (each.matches ?? 0) > 0).length,
                overridden: here.filter(isOverridden).length,
              }}
              filters={filters}
              offset={offset}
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
        detail={(alone) =>
          item === undefined ? null : (
            <Detail
              key={item.key}
              item={item}
              drafting={current}
              standing={standing}
              there={byKey.has(item.key)}
              alone={alone}
              catalog={catalog}
              packs={new Map(names.map((pack) => [pack.id, pack.name]))}
              neighbours={{ above: at > 0, below: at >= 0 && at < own.length - 1 }}
              blocked={blocked}
              actions={actions}
              answer={answer}
            />
          )
        }
        panel={
          item === undefined || isBare(item) ? undefined : (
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
        <DraftsContext value={drafts}>
          <FocusNextContext value={focusNext}>{body}</FocusNextContext>
        </DraftsContext>
      </SearchContext>
      {resetting === undefined ? null : (
        <Question
          of="visuals"
          title="Reset visual rules?"
          details={
            <ul className={styles.losses}>
              <li>Deletes your rules</li>
              <li>Turns every rule pack back on</li>
              {unsaved.length === 0 ? null : (
                <li>
                  {`Also discards your unsaved changes in ${String(unsaved.length)} ${unsaved.length === 1 ? 'rule' : 'rules'}`}
                </li>
              )}
            </ul>
          }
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
            // Also where the page shows none: the host stands in with an empty document for a saved one that it cannot read, and that one is still saved.
            change(() => EMPTY_VISUAL_DOCUMENT).then(
              () => {
                drafts.clear();
                setResetting(undefined);
              },
              (error: unknown) => {
                setResetting({ busy: false });
                tellProblem(error, 'The visual rules could not be reset.', (next) => {
                  setResetting((held) => held && { ...held, problem: next(held.problem) });
                });
              },
            );
          }}
        />
      )}
    </>
  );
}
