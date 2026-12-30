import {
  Button,
  CollectionFooter,
  EmptyBody,
  ErrorBody,
  IconButton,
  Line,
  LoadingBody,
  Rating,
  RovingGroup,
  SearchField,
  SegmentedControl,
  Select,
  Text,
  menuTrigger,
  useMenu,
  type MenuItem,
  tip,
  timeText,
} from '@omniviewdev/kit';
import {
  memo,
  useCallback,
  useDeferredValue,
  useMemo,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import {
  channelBuilds,
  compactCount,
  facetsOf,
  filterCount,
  hasNewerPublication,
  listEntry,
  registryInstallation,
  otherRegistry,
  unverifiedInstallation,
  ratingOf,
  SORTS,
  visibleIds,
  type CatalogPlugin,
  type Facet,
  type Filters,
  type RegistryRef,
  type Sort,
  type Source,
} from './core/catalog';
import type { PluginsModel, Tile as TileSpec } from './core/model';
import type { LocalPluginPick } from './core/types';
import { useList, useRow } from './hooks';
import type { Catalog } from './registry';
import type { SharedCatalog } from './sharedRegistry';
import styles from './List.module.css';
import { Row } from './Row';
import rowStyles from './Row.module.css';
import { StateChip } from './StateChip';
import { Tile } from './Tile';

const CLOSED_FILTERS: Filters = {};
const UNWATCHED = () => () => undefined;
const NO_REVISION = () => 0;
const CATALOG_TILE: TileSpec = {
  icon: 'puzzle',
  accent: undefined,
  image: undefined,
  status: undefined,
};

function moveInstalledFocus(event: KeyboardEvent<HTMLDivElement>): void {
  if (
    event.defaultPrevented ||
    event.nativeEvent.isComposing ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    event.shiftKey
  ) {
    return;
  }

  const target = event.target;
  if (!(target instanceof HTMLElement)) {
    return;
  }

  const row = target.closest('[data-pl-row-frame]');
  if (row === null) {
    return;
  }

  const toggle = target.matches('[role="switch"]');
  const selector = toggle ? '[role="switch"]' : '[data-pl-part="row"]';
  let next: HTMLElement | null | undefined;
  switch (event.key) {
    case 'ArrowLeft':
      next = row.querySelector<HTMLElement>('[data-pl-part="row"]');
      break;
    case 'ArrowRight':
      next = row.querySelector<HTMLElement>('[role="switch"]');
      break;
    case 'ArrowUp':
      next = row.previousElementSibling?.querySelector<HTMLElement>(selector);
      break;
    case 'ArrowDown':
      next = row.nextElementSibling?.querySelector<HTMLElement>(selector);
      break;
    case 'Home':
      next = row.parentElement?.firstElementChild?.querySelector<HTMLElement>(selector);
      break;
    case 'End':
      next = row.parentElement?.lastElementChild?.querySelector<HTMLElement>(selector);
      break;
    default:
      return;
  }

  event.preventDefault();
  next?.focus();
}

const RegistryRow = memo(function RegistryRow({
  model,
  plugin,
  registry,
  selected,
  choose,
  releaseBusy,
}: {
  readonly model: PluginsModel;
  readonly plugin: CatalogPlugin;
  readonly registry?: RegistryRef | undefined;
  readonly selected: boolean;
  readonly choose: (id: string) => void;
  readonly releaseBusy: boolean;
}) {
  const installed = registryInstallation(useRow(model, plugin.id), registry);
  const unverified = unverifiedInstallation(installed);
  // Only a package with the registry's receipt is this listing's installed copy: the row of any other is the listing's own.
  const row = unverified === undefined ? installed : undefined;
  const update = hasNewerPublication(row, plugin);
  const word = row?.state.word;
  // A package that is not this listing's copy is only installed, for the row: how it came is in the tooltip, and on the page.
  const status = releaseBusy
    ? 'Changing release…'
    : unverified !== undefined
      ? 'Installed'
      : word === undefined || word === ''
        ? update
          ? 'Newer release published'
          : row === undefined
            ? ''
            : 'Installed'
        : word;
  const localVersion = installed?.plugin.version;
  const builds = channelBuilds(plugin);
  const version = [localVersion, plugin.latest_version, builds[0]?.version].find(Boolean) ?? '';
  const name = plugin.name || plugin.id;
  const rating = ratingOf(plugin);
  return (
    <button
      type="button"
      className={rowStyles.row}
      data-pl-part="row"
      data-pl-id={plugin.id}
      data-pl-selected={selected ? 'true' : 'false'}
      aria-current={selected ? 'true' : undefined}
      data-ov-chosen={selected ? '' : undefined}
      {...(unverified === undefined || releaseBusy ? {} : tip(unverified))}
      onClick={() => {
        choose(plugin.id);
      }}
    >
      <Tile tile={row?.tile ?? CATALOG_TILE} size={24} data-pl-part="row-tile" />
      <span className={rowStyles.text}>
        <span className={rowStyles.first} data-ov-clip="">
          <span className={rowStyles.name} data-pl-part="row-name">
            {name}
          </span>
          {version === '' ? null : (
            <>
              {' '}
              <span className={rowStyles.version}>{version}</span>
            </>
          )}
        </span>{' '}
        <Line gap={6} data-pl-part="row-line2">
          {row !== undefined && row.state.word !== '' && !releaseBusy ? (
            <StateChip state={row.state} />
          ) : status === '' ? null : (
            <>
              <span data-pl-part={update ? 'row-update' : undefined}>{status}</span>
              {' · '}
            </>
          )}
          <span className={rowStyles.clip} data-ov-clip="">
            {(plugin.shared === true
              ? [`Private, from ${plugin.publisher_name}`]
              : [
                  ...(builds.length === 0
                    ? []
                    : ['Release candidate', builds.map(({ channel }) => channel).join(', ')]),
                  plugin.publisher_name,
                  plugin.description,
                ]
            )
              .filter(Boolean)
              .join(' · ')}
          </span>
        </Line>
      </span>
      {plugin.shared === true ? null : (
        <span className={styles.score}>
          {rating === undefined ? null : (
            <>
              <Rating value={rating} />
              <span aria-hidden="true">·</span>
            </>
          )}
          <span
            role="img"
            aria-label={`${plugin.download_count.toLocaleString('en-US')} downloads`}
          >
            {compactCount(plugin.download_count)}
          </span>
        </span>
      )}
    </button>
  );
});

/** The heading of the plugins shared with the person, and what there is to say where they are not all listed. */
function SharedHead({
  catalog,
  onSignIn,
  searching,
}: {
  readonly catalog: SharedCatalog;
  readonly onSignIn: () => void;
  readonly searching: boolean;
}) {
  const words = catalog.loading
    ? 'Loading…'
    : catalog.failed
      ? (catalog.reason ?? 'Could not reach the marketplace.')
      : catalog.signInRequired
        ? 'Sign in again to see all plugins of your publishers.'
        : catalog.entries.size === 0 && !searching
          ? 'Nothing is shared with you now.'
          : '';
  return (
    <div data-pl-part="shared-head">
      <h3 className={styles.heading}>Shared with you</h3>
      <div className={styles.sharedWords} role="status">
        {words === '' ? null : <Text tone="muted">{words}</Text>}
      </div>
      {!catalog.loading && !catalog.failed && catalog.signInRequired ? (
        <Button size="row" onClick={onSignIn}>
          Sign in again
        </Button>
      ) : null}
    </div>
  );
}

type ListProps = {
  readonly model: PluginsModel;
  readonly catalog: Catalog;
  readonly source: Source;
  readonly registry?: RegistryRef | undefined;
  /** The plugins shared with the person, listed above everyone's. */
  readonly shared?:
    | {
        readonly catalog: SharedCatalog;
        readonly registry: RegistryRef;
        readonly onSignIn: () => void;
      }
    | undefined;
  readonly registryPicker?:
    | {
        readonly registries: readonly RegistryRef[];
        readonly selected: string;
        readonly onSelect: (id: string) => void;
        readonly onManage?: (() => void) | undefined;
      }
    | undefined;
  readonly onSource: (source: Source) => void;
  readonly onClearThemeFilter?: (() => void) | undefined;
  readonly listingChoice: string | null;
  readonly onListingChoice: (id: string) => void;
  readonly releaseChangingId?: string | undefined;
  readonly onLocalPick?: ((kind: LocalPluginPick) => void) | undefined;
  /** A plugin is being added: the button stays, so the focus has where to return, and takes no press. */
  readonly localBusy?: boolean | undefined;
  /** What the host is doing to a plugin that is not in the list yet. */
  readonly working?: string | undefined;
  /** Drawn under the rows. */
  readonly footer?: ReactNode;
};

export function List({
  model,
  catalog,
  source,
  registry,
  shared,
  registryPicker,
  onSource,
  onClearThemeFilter,
  listingChoice,
  onListingChoice,
  releaseChangingId,
  onLocalPick,
  localBusy,
  working,
  footer,
}: ListProps) {
  const { status, ids, selected } = useList(model);
  const localMenu = useMenu(
    onLocalPick === undefined
      ? []
      : [
          {
            id: 'archive',
            kind: 'action',
            label: 'Install from file…',
            onSelect: () => {
              onLocalPick('archive');
            },
          },
          {
            id: 'folder',
            kind: 'action',
            label: 'Link a development folder…',
            onSelect: () => {
              onLocalPick('folder');
            },
          },
        ],
  );
  const own = shared?.catalog.entries;
  const entries = useMemo(
    () =>
      own === undefined || own.size === 0
        ? catalog.entries
        : new Map([...own, ...catalog.entries, ...own]),
    [own, catalog.entries],
  );
  const registryOf = useCallback(
    (id: string) => (own?.has(id) === true ? shared?.registry : registry),
    [own, registry, shared?.registry],
  );
  const [draft, setDraft] = useState('');
  const query = useDeferredValue(draft);
  const [filtersBySource, setFilters] = useState<Partial<Record<Source, Filters>>>({});
  const [sortBySource, setSort] = useState<Partial<Record<Source, Sort>>>({});
  const filters = filtersBySource[source] ?? CLOSED_FILTERS;
  const sort = sortBySource[source] ?? 'name';
  const filtered = filterCount(filters) + (onClearThemeFilter === undefined ? 0 : 1);
  const browse = source === 'registry';
  const total = browse ? entries.size : ids.length;
  const active = query.trim() !== '' || filtered !== 0 || sort !== 'name';
  const watchRows = browse ? (filters.status?.length ?? 0) !== 0 : active;
  const revision = useSyncExternalStore(
    watchRows ? model.subscribeRows : UNWATCHED,
    watchRows ? model.rowRevision : NO_REVISION,
  );
  const listed = useMemo(() => {
    if (!browse && !active) {
      return ids;
    }

    const keys = browse ? [...entries.keys()] : ids;
    return visibleIds(
      keys.map((id) => {
        const installed = revision === 0 ? undefined : model.row(id);
        const matches = otherRegistry(installed, registryOf(id)) === undefined;
        return listEntry(
          id,
          browse && !matches ? undefined : installed,
          !browse && !matches ? undefined : entries.get(id),
          source,
        );
      }),
      source,
      query,
      filters,
      sort,
    );
  }, [active, browse, entries, filters, ids, model, query, registryOf, revision, sort, source]);

  const clearFilters = () => {
    setFilters((previous) => ({ ...previous, [source]: CLOSED_FILTERS }));
    onClearThemeFilter?.();
  };

  const clear = () => {
    setDraft('');
    clearFilters();
  };

  const changeFilter = (facet: Facet, value: string, checked: boolean) => {
    setFilters((current) => {
      const currentFilters = current[source] ?? CLOSED_FILTERS;
      const values = currentFilters[facet] ?? [];
      return {
        ...current,
        [source]: {
          ...currentFilters,
          [facet]: checked ? [...values, value] : values.filter((entry) => entry !== value),
        },
      };
    });
  };

  const filterMenu = useMenu(() => {
    const keys = browse ? [...entries.keys()] : ids;
    const options = facetsOf(
      keys.map((id) => {
        const installed = model.row(id);
        const matches = otherRegistry(installed, registryOf(id)) === undefined;
        return listEntry(
          id,
          browse && !matches ? undefined : installed,
          !browse && !matches ? undefined : entries.get(id),
          source,
        );
      }),
      source,
      filters,
    );
    const items: MenuItem[] = options.map(({ id, label, values }) => ({
      id,
      label,
      kind: 'submenu',
      items: values.map((value) => ({
        id: value,
        label: value,
        kind: 'checkbox',
        checked: filters[id]?.includes(value) ?? false,
        onChange: (checked) => {
          changeFilter(id, value, checked);
        },
      })),
    }));
    if (filtered !== 0) {
      items.push({
        id: 'clear',
        kind: 'action',
        label: 'Clear all filters',
        onSelect: clearFilters,
      });
    }

    return items;
  }, filters);
  const sortMenu = useMenu(
    [
      {
        id: 'sort',
        kind: 'radio',
        value: sort,
        options: SORTS[source],
        onChange: (value) => {
          const option = SORTS[source].find(({ id }) => id === value);
          if (option !== undefined) {
            setSort((previous) => ({ ...previous, [source]: option.id }));
          }
        },
      },
    ],
    `${source}:${sort}`,
  );

  const count = listed.length;
  const loading = browse ? catalog.loading && catalog.fetchedAt === 0 : status === 'loading';
  // A list that was empty when it was last read says nothing of a registry that cannot be read now.
  const failed = browse
    ? catalog.failed && (catalog.fetchedAt === 0 || entries.size === 0)
    : status === 'failed';
  const registryRow = (id: string) => {
    const plugin = entries.get(id);
    return plugin === undefined ? null : (
      <RegistryRow
        key={id}
        model={model}
        plugin={plugin}
        registry={registryOf(id)}
        selected={id === listingChoice}
        choose={onListingChoice}
        releaseBusy={id === releaseChangingId}
      />
    );
  };

  const label = browse ? 'Registry plugins' : 'Installed plugins';
  const hasQuery = query.trim() !== '' || filtered !== 0;
  // The registry was read and has nothing to search in, whatever is typed.
  const nothingListed = browse && entries.size === 0 && onClearThemeFilter === undefined;
  let body: ReactNode;
  if (failed) {
    const unread =
      catalog.reason === undefined ? 'Couldn’t reach the registry' : 'Registry unavailable';
    body = (
      <div data-pl-part="list-failed">
        <ErrorBody
          title={browse ? unread : "Couldn't list the installed plugins"}
          message={browse ? catalog.reason : undefined}
          onRetry={browse ? catalog.refresh : model.refresh}
        />
      </div>
    );
  } else if (loading) {
    body = (
      <div data-pl-part="list-loading">
        <LoadingBody label={label.toLocaleLowerCase()} columns={2} />
      </div>
    );
  } else if (count === 0) {
    body = (
      <div data-pl-part="list-empty">
        <EmptyBody
          title={
            nothingListed
              ? 'No plugins listed'
              : hasQuery
                ? 'No matching plugins'
                : 'No plugins installed'
          }
          hint={
            onClearThemeFilter !== undefined && entries.size === 0
              ? 'No compatible releases in this catalog declare themes.'
              : nothingListed
                ? 'The registry lists no plugins for this version of Omniview.'
                : hasQuery
                  ? 'Change the search or filters.'
                  : undefined
          }
        />
        {hasQuery && !nothingListed ? (
          <Button onClick={clear}>Clear search and filters</Button>
        ) : browse ? null : (
          <Button
            onClick={() => {
              onSource('registry');
            }}
          >
            Browse the registry
          </Button>
        )}
      </div>
    );
  } else {
    body = (
      <RovingGroup label="Plugin list" kind="column">
        {browse ? (
          shared === undefined ? (
            listed.map(registryRow)
          ) : (
            <>
              {listed.some((id) => own?.has(id)) ? (
                <div role="group" aria-label="Shared with you">
                  {listed.filter((id) => own?.has(id)).map(registryRow)}
                </div>
              ) : null}
              {listed.every((id) => own?.has(id)) ? null : (
                <div role="group" aria-label="Everyone">
                  <h3 className={styles.heading} aria-hidden="true">
                    Everyone
                  </h3>
                  {listed.filter((id) => own?.has(id) !== true).map(registryRow)}
                </div>
              )}
            </>
          )
        ) : (
          listed.map((id) => {
            const listing = entries.get(id);
            const catalogEntry =
              listing !== undefined && otherRegistry(model.row(id), registry) === undefined
                ? listing
                : undefined;
            return (
              <Row
                key={id}
                model={model}
                id={id}
                selected={id === selected}
                catalog={catalogEntry}
                releaseBusy={releaseChangingId === id}
              />
            );
          })
        )}
      </RovingGroup>
    );
  }

  const segmented = [
    {
      value: 'installed',
      label: status === 'ready' ? `Installed ${ids.length.toLocaleString('en-US')}` : 'Installed',
    },
    {
      value: 'registry',
      label:
        catalog.fetchedAt === 0 ? 'Registry' : `Registry ${entries.size.toLocaleString('en-US')}`,
    },
  ] as const;

  return (
    <section className={styles.list} data-ov-chooser="" aria-label={label} data-pl-part="list">
      <div className={styles.head} data-pl-part="list-head">
        <SegmentedControl
          label="Plugin source"
          value={source}
          options={segmented}
          onValueChange={onSource}
          data-pl-part="list-source"
        />
        <div>
          <SearchField
            label="Search plugins"
            value={draft}
            onValueChange={setDraft}
            data-page-entry=""
          />
        </div>
        <RovingGroup label="List options" role="toolbar" gap={4}>
          <Button
            icon="list-filter"
            size="compact"
            variant="ghost"
            description={filtered === 0 ? undefined : `${filtered} filters applied`}
            data-pl-filtered={filtered === 0 ? undefined : ''}
            {...menuTrigger(filterMenu)}
          >
            {onClearThemeFilter === undefined ? 'Filter' : 'Filter: Themes'}
          </Button>
          <Button size="compact" variant="ghost" {...menuTrigger(sortMenu)}>
            Sort
          </Button>
          <span className={styles.refresh}>
            <IconButton
              label="Refresh the registry"
              icon="refresh"
              variant="ghost"
              size="row"
              disabledReason={catalog.fetching ? 'Refreshing the registry…' : undefined}
              onClick={catalog.refresh}
            />
            {onLocalPick === undefined ? null : (
              <IconButton
                label="Add a plugin"
                icon="plus"
                variant="ghost"
                size="row"
                disabledReason={localBusy === true ? 'Adding a plugin…' : undefined}
                {...menuTrigger(localMenu)}
              />
            )}
          </span>
        </RovingGroup>
        {!browse || registryPicker === undefined ? null : (
          <div className={styles.registryPicker}>
            <Select
              label="Registry"
              options={registryPicker.registries.map(({ id, name }) => ({
                value: id,
                label: name,
              }))}
              value={registryPicker.selected}
              width="fill"
              onValueChange={registryPicker.onSelect}
            />
            {registryPicker.onManage === undefined ? null : (
              <Button variant="ghost" size="row" onClick={registryPicker.onManage}>
                Manage registries
              </Button>
            )}
          </div>
        )}
      </div>
      {browse ? (
        <div className={styles.lane} role="status">
          {catalog.fetching
            ? 'Refreshing the registry…'
            : failed
              ? 'Registry unavailable'
              : catalog.failed
                ? `${catalog.reason ?? 'Can’t reach the registry.'} Showing catalog from ${timeText(catalog.fetchedAt, 'near')}.`
                : `Registry updated ${timeText(catalog.fetchedAt, 'near')}.`}
        </div>
      ) : null}
      {working === undefined ? null : (
        <div className={styles.lane} role="status">
          {working}
        </div>
      )}
      <div
        className={styles.scroll}
        data-pl-part="list-scroll"
        data-ov-scrolls="rows"
        onKeyDownCapture={browse ? undefined : moveInstalledFocus}
      >
        {!browse || shared === undefined ? null : <SharedHead {...shared} searching={hasQuery} />}
        {body}
      </div>
      {!loading && !failed ? (
        <CollectionFooter
          shown={count}
          total={{ kind: 'exact', value: total }}
          noun="plugin"
          plural="plugins"
          data-pl-part="list-foot"
        />
      ) : null}
      {footer}
    </section>
  );
}
