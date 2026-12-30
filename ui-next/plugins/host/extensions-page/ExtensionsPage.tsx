import {
  Button,
  DataView,
  EmptyState,
  Field,
  IdentityCell,
  KindTile,
  Notice,
  PageHeader,
  Status,
  Toggle,
  focusEntry,
  tip,
  type DataTableColumn,
  type FieldMessage,
} from '@omniviewdev/kit';
import {
  createContext,
  lazy,
  Suspense,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentType,
  type ReactNode,
  type RefObject,
} from 'react';
import { HOST_SCOPES, useHostColumns, type HostColumns } from '../../../page/columnLayout';
import { FilterDock } from '../../../page/FilterDock';
import { FilterListToolbar } from '../../../page/FilterListToolbar';
import { compileListFilter } from '../../../page/listFilters';
import type { TabsStore } from '../../../shell';
import { type HostPageDefinition, type HostPageProps } from '../../../shell/hostPages';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import { ExtensionSettingsContext } from '../extensions/extensionSettingsContext';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import type { SlotSwitch } from '../../../shell/slotSwitch';
import { STATE_ROLE, STATE_WORD } from '../../../shell/plugins-page/extensionWords';
import {
  EXTENSION_FILTERS,
  holdsOf,
  loadOf,
  type ExtensionsRow,
  type ExtensionSubject,
} from './model';
import styles from './ExtensionsPage.module.css';
import { createExtensionsStore, type ExtensionsStore } from './store';

// The Extensions page (EX5b; decision A28): where plugins may extend this window, who is extending it, and why an extension is not showing, for every state the system has. It is a host page and knows no plugin: it draws what the extension authority says (`model.ts`), in the host's
// words, and runs nothing of any plugin. The switches are the host's own settings (EX5a): the page writes them and draws what is live.

/** Read only for a plugin in development. Without it the page says nothing of the types. */
const ServedTypes = lazy<
  ComponentType<{
    readonly store: ExtensionsStore;
    readonly connections: ConnectionsStore;
    readonly tabs: TabsStore;
    readonly tabId: string;
  }>
>(async () => import('./ServedTypes').catch(() => ({ default: () => null })));

/** The page's id in a route: `{ plugin: 'host', contribution: 'extensions' }`. */
export const EXTENSIONS_PAGE = 'extensions';
export const EXTENSIONS_ROUTE = { plugin: HOST_PLUGIN, contribution: EXTENSIONS_PAGE } as const;

/** What the cells of the table do, which the stable list of columns cannot be given: a cell is a function of its row alone. */
const StoreContext = createContext<ExtensionsStore | null>(null);

function useStore(): ExtensionsStore {
  const store = useContext(StoreContext);
  if (store === null) {
    throw new Error('A cell of the Extensions page was rendered outside its page.');
  }

  return store;
}

/** The switch of an extension's row: what the focus is kept on when the row goes. */
const SWITCH = '[data-ext-part="row-switch"]';

/** A first line and a muted second, each clipped on its own: the cell of a row that is not an identity. `full`, when there is one, is the whole of what the row says, as the tip of both lines. */
function Lines({
  first,
  second = '',
  full,
}: {
  readonly first: ReactNode;
  readonly second?: string;
  readonly full?: string | undefined;
}) {
  const [top, bottom] = first === '' ? [second, ''] : [first, second];
  const clip = full === undefined ? '' : undefined;
  return (
    <div className={styles.lines} {...(full === undefined ? {} : tip(full))}>
      <span className={styles.line} data-ov-clip={clip}>
        {top}
      </span>
      {bottom === '' ? null : (
        <span className={`${styles.line} ${styles.muted}`} data-ov-clip={clip}>
          {bottom}
        </span>
      )}
    </div>
  );
}

function NameCell({ row }: { readonly row: ExtensionsRow }) {
  switch (row.kind) {
    case 'owner':
      return (
        <IdentityCell
          name={row.version === undefined ? row.name : `${row.name} ${row.version}`}
          detail={row.id}
          lead={<KindTile icon="puzzle" tone="blue" size={16} />}
        />
      );
    case 'point':
      return (
        <div className={styles.depth1}>
          <IdentityCell name={row.label} detail={row.point} />
        </div>
      );
    case 'entry':
      return (
        <div className={styles.depth2}>
          <IdentityCell
            name={`${row.contributorName} › ${row.label}`}
            detail={[row.offer, row.version, row.action === '' ? undefined : row.action]
              .filter((part) => part !== undefined)
              .join(' · ')}
          />
        </div>
      );
    case 'group':
      return (
        <IdentityCell
          name={row.title}
          detail={row.hint}
          lead={
            <KindTile
              icon={
                row.key === 'refused' ? 'shield' : row.key === 'idle' ? 'power-off' : 'hourglass'
              }
              tone={row.key === 'refused' ? 'red' : 'neutral'}
              size={16}
            />
          }
        />
      );
    case 'plugin':
      return (
        <IdentityCell
          name={row.version === undefined ? row.name : `${row.name} ${row.version}`}
          detail={row.id}
        />
      );
  }
}

function StateCell({ row }: { readonly row: ExtensionsRow }) {
  switch (row.kind) {
    case 'entry':
      return (
        <Status
          role={
            row.slow !== undefined && row.state === 'active' ? 'attention' : STATE_ROLE[row.state]
          }
        >
          {STATE_WORD[row.state]}
        </Status>
      );
    case 'plugin':
      return row.state === 'refused' ? (
        <Status role="error">Refused</Status>
      ) : row.state === 'part' ? (
        <Status role="attention">In part</Status>
      ) : (
        <Status role="stopped">Not running</Status>
      );
    case 'point':
      return (
        <span className={`${styles.line} ${styles.muted}`} data-ov-clip="">
          {row.summary}
        </span>
      );
    case 'group':
      return <span className={`${styles.line} ${styles.muted}`}>{row.count}</span>;
    case 'owner':
      return null;
  }
}

function WhyCell({ row }: { readonly row: ExtensionsRow }) {
  switch (row.kind) {
    case 'entry': {
      const { first, second, full } = row.why;
      return (
        <Lines
          first={first}
          second={second}
          full={
            full === [first, second].filter((part) => part !== '').join(' · ') ? undefined : full
          }
        />
      );
    }

    case 'plugin':
      return (
        <span className={styles.sentence} data-ov-clip="">
          {row.sentence}
        </span>
      );
    case 'point':
      return <Lines first={row.what} second={row.facts} />;
    case 'owner':
      return <Lines first={holdsOf(row)} second={loadOf(row)} />;
    case 'group':
      return null;
  }
}

function SwitchCell({ row }: { readonly row: ExtensionsRow }) {
  const store = useStore();
  return row.kind === 'entry' ? (
    <Toggle
      checked={row.on}
      label={`${row.contributorName} › ${row.label}`}
      disabledReason={row.locked}
      data-ext-part="row-switch"
      onCheckedChange={(on) => {
        void store.toggle(row, on);
      }}
    />
  ) : null;
}

/** The columns, made once: a cell is a function of its row alone, and what a cell does is reached through the page's context. */
const COLUMNS: ReadonlyArray<DataTableColumn<ExtensionsRow>> = [
  {
    id: 'name',
    header: 'Extension',
    fit: 'id',
    lead: 24,
    cell: (row) => <NameCell row={row} />,
    text: (row) =>
      row.kind === 'entry'
        ? `${row.contributorName} › ${row.label}`
        : row.kind === 'group'
          ? row.title
          : row.kind === 'point'
            ? row.label
            : row.name,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 196,
    cell: (row) => <StateCell row={row} />,
  },
  {
    id: 'why',
    header: 'Why',
    fit: 'flex',
    cell: (row) => <WhyCell row={row} />,
    text: (row) =>
      row.kind === 'entry'
        ? row.why.full
        : row.kind === 'plugin'
          ? row.sentence
          : row.kind === 'point'
            ? row.what
            : '',
  },
  // The switch is the page's one control on a row, so the table never lacks it, and at its 64 px it has nothing to size.
  {
    id: 'switch',
    header: 'On',
    fit: 'fixed',
    width: 64,
    required: true,
    resizable: false,
    cell: (row) => <SwitchCell row={row} />,
  },
];

const keyOf = (row: ExtensionsRow): string => row.key;

/** The filter bar reads the page's extensions as a resource list's reads its rows. */
const FILTERED = {
  filters: EXTENSION_FILTERS,
  searchText: (subject: ExtensionSubject) => subject.text,
};
// The bar reports what it cannot read of a plugin's rows; these are the host's own.
const NO_FAULT = (): void => undefined;

/** What the switch for every extension says under it when it is not simply on: said in its own lane, which the field holds in every state, so that nothing of the page moves when it comes or goes. */
const STARTUP_OFF: FieldMessage = {
  kind: 'warning',
  text: 'Started with every extension off for this run.',
  detail:
    'Omniview was started with OMNIVIEW_DISABLE_UI_EXTENSIONS set, so every extension is turned off for this run. The switches change nothing until it is started without it.',
};
const SETTING_OFF: FieldMessage = {
  kind: 'info',
  text: 'Every extension is off, so none is placed anywhere.',
};

/** One line for what the page does not list: what a plugin that is not running adds is not read. */
const RUNNING_ONLY = 'Only a running plugin\u2019s extensions are listed.';

/**
 * A row that held the focus and is gone (its extension was uninstalled, or the person's search or filter took it out of the list): the focus goes to the switch of the row that took its place, else the one before, else the search (nothing of the list is left), and never to the document, where a keyboard would have to begin again.
 * Only the switch of a row is remembered, because that is the one control of a row that takes the focus.
 */
function useKeepFocus(root: RefObject<HTMLElement | null>, rows: readonly ExtensionsRow[]): void {
  const held = useRef<{ readonly element: Element; readonly index: number } | undefined>(undefined);
  useEffect(() => {
    const node = root.current;
    const remember = (event: FocusEvent): void => {
      const index =
        event.target instanceof Element
          ? [...(node?.querySelectorAll(SWITCH) ?? [])].indexOf(event.target)
          : -1;
      held.current =
        event.target instanceof Element && index >= 0
          ? { element: event.target, index }
          : undefined;
    };

    node?.addEventListener('focusin', remember);
    return () => {
      node?.removeEventListener('focusin', remember);
    };
  }, [root]);
  useLayoutEffect(() => {
    const was = held.current;
    if (
      was === undefined ||
      was.element.isConnected ||
      (document.activeElement !== null && document.activeElement !== document.body)
    ) {
      return;
    }

    const switches = [...(root.current?.querySelectorAll<HTMLElement>(SWITCH) ?? [])];
    const next = switches[Math.min(was.index, switches.length - 1)];
    if (next) {
      next.focus();
    } else if (root.current) {
      focusEntry(root.current);
    }
  }, [rows, root]);
}

const NEVER = (): (() => void) => () => undefined;
const NOT_SHOWING = (): boolean => false;

function ExtensionsView({
  store,
  overlay,
  columns,
  connections,
  tabs,
  tabId,
}: {
  readonly tabs: TabsStore;
  readonly tabId: string;
  readonly connections: ConnectionsStore | undefined;
  readonly store: ExtensionsStore;
  readonly overlay: SlotSwitch | null;
  readonly columns: HostColumns;
}) {
  const { view, filter, enabled, startupOff, switchable, feedback, asks, labelAsks } =
    useSyncExternalStore(store.subscribe, store.getSnapshot);
  const showing = useSyncExternalStore(
    overlay?.subscribe ?? NEVER,
    overlay?.getSnapshot ?? NOT_SHOWING,
  );
  const root = useRef<HTMLDivElement>(null);
  useKeepFocus(root, view.rows);
  const [pinned, setPinned] = useState<readonly string[]>(EXTENSION_FILTERS.pinned);
  const publication = useMemo(
    () =>
      ({
        rows: view.subjects,
        filtering: {
          access: 'readable',
          received: 'snapshot',
          enumeration: 'exhausted',
          contextKey: HOST_SCOPES.extensions,
        },
      }) as const,
    [view.subjects],
  );
  const plan = useMemo(() => compileListFilter(FILTERED, filter), [filter]);

  return (
    <StoreContext value={store}>
      {connections === undefined || asks.length + labelAsks.length === 0 ? null : (
        <Suspense>
          <ServedTypes store={store} connections={connections} tabs={tabs} tabId={tabId} />
        </Suspense>
      )}
      <FilterDock memory={undefined} opened={undefined}>
        <div className={styles.page} data-ext-page="" ref={root}>
          <DataView<ExtensionsRow>
            label="Extensions"
            data-ext-part="view"
            header={
              <>
                <PageHeader title="Extensions" tile={{ icon: 'puzzle' }} />
                <div className={styles.switches}>
                  <Field
                    layout="row"
                    lane
                    label="Extensions on"
                    help="Let plugins add tabs, menu items and sections to each other's pages. Turn off to recover from one that misbehaves."
                    message={startupOff ? STARTUP_OFF : enabled ? undefined : SETTING_OFF}
                    disabledReason={
                      startupOff
                        ? 'Omniview was started with extensions turned off.'
                        : switchable
                          ? undefined
                          : 'This window does not keep the switches.'
                    }
                  >
                    <Toggle
                      checked={enabled && !startupOff}
                      data-ext-part="enabled"
                      onCheckedChange={(on) => {
                        void store.setEnabled(on);
                      }}
                    />
                  </Field>
                  <Field
                    layout="row"
                    lane
                    label="Show extension slots"
                    help="Number every place on this window where plugins may add something, and say who fills it."
                    disabledReason={
                      overlay === null ? 'This window has no slots to show.' : undefined
                    }
                  >
                    <Toggle
                      checked={showing}
                      data-ext-part="overlay"
                      onCheckedChange={() => {
                        overlay?.toggle();
                      }}
                    />
                  </Field>
                </div>
                {feedback === undefined ? null : (
                  <div className={styles.feedback}>
                    <Notice
                      tone={feedback.tone}
                      title={feedback.title}
                      live={feedback.tone === 'error' ? 'alert' : 'status'}
                      data-ext-part="feedback"
                      actions={
                        <Button size="compact" variant="ghost" onClick={store.dismiss}>
                          Dismiss
                        </Button>
                      }
                    >
                      {feedback.text}
                    </Notice>
                  </div>
                )}
              </>
            }
            toolbar={
              <FilterListToolbar<ExtensionSubject>
                title="Extensions"
                summary={`${String(view.shown)} of ${String(view.total)}`}
                catalog={EXTENSION_FILTERS}
                publication={publication}
                contextKey={HOST_SCOPES.extensions}
                applied={filter}
                plan={plan}
                faultReason={undefined}
                onActiveHintFault={NO_FAULT}
                commit={(next) => {
                  store.setFilter(next);
                  return undefined;
                }}
                pinned={pinned}
                pin={(ids) => {
                  setPinned(ids);
                  return undefined;
                }}
                end={columns.chooser}
              />
            }
            toolbarLayout="compact"
            table={{
              rows: view.rows,
              getRowKey: keyOf,
              columns: COLUMNS,
              layout: columns.layout,
              onLayoutChange: columns.onLayoutChange,
              lines: 2,
              rowsAreImmutable: true,
            }}
            footer={{
              shown: view.shown,
              total: { kind: 'exact', value: view.total },
              noun: 'extension',
              plural: 'extensions',
              status: { text: RUNNING_ONLY },
            }}
            state={
              view.rows.length > 0
                ? undefined
                : view.active
                  ? { kind: 'no-match' }
                  : {
                      kind: 'empty',
                      hint: 'Plugins that declare extension points, and plugins that add to them, are listed here.',
                    }
            }
          />
        </div>
      </FilterDock>
    </StoreContext>
  );
}

type LoadedProps = Pick<HostPageProps, 'plugins' | 'connections' | 'tabs' | 'tabId'> & {
  readonly authority: ExtensionAuthority;
  readonly overlay: SlotSwitch | null;
};

function Loaded({ authority, overlay, plugins, connections, tabs, tabId }: LoadedProps) {
  const settings = useContext(ExtensionSettingsContext);
  const [store] = useState(() => createExtensionsStore({ authority, settings, plugins }));
  const columns = useHostColumns(HOST_SCOPES.extensions, COLUMNS);
  // While the host's first read of the person's choices is out (at most `FIRST_READ_MS`) the page is not drawn: it is never drawn with the columns it declares and then moved.
  return columns.waiting ? null : (
    <ExtensionsView
      store={store}
      overlay={overlay}
      columns={columns}
      connections={connections?.store}
      tabs={tabs}
      tabId={tabId}
    />
  );
}

function ExtensionsPageBody({ plugins, slots, connections, tabs, tabId }: HostPageProps) {
  const authority = useContext(ExtensionAuthorityContext);
  return authority === null ? (
    <EmptyState
      icon="puzzle"
      title="Extensions aren't available here"
      hint="This window has no extension system to show."
    />
  ) : (
    <Loaded
      authority={authority}
      overlay={slots ?? null}
      plugins={plugins}
      connections={connections}
      tabs={tabs}
      tabId={tabId}
    />
  );
}

/** The Extensions page, registered with the window's host pages (`PluginHost.tsx`). The palette's command "Extensions" comes from the registry. */
export const extensionsPage: HostPageDefinition = {
  id: EXTENSIONS_PAGE,
  title: 'Extensions',
  icon: 'puzzle',
  Page: (props) => <ExtensionsPageBody {...props} />,
};
