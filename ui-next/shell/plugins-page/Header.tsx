import {
  Button,
  Chip,
  Icon,
  IconButton,
  Line,
  ProgressBar,
  Rating,
  Status,
  Text,
  menuTrigger,
  useMenu,
  type IconName,
  type MenuItem,
} from '@omniviewdev/kit';
import {
  Fragment,
  lazy,
  Suspense,
  useLayoutEffect,
  useRef,
  type MouseEvent,
  type ReactNode,
} from 'react';
import type { Availability } from './core/availability';
import { compactCount, ratingOf, type CatalogPlugin } from './core/catalog';
import { pluginWebAddress } from './core/inventory';
import type { PluginsModel, RowView, Tile as TileSpec } from './core/model';
import type { Operation } from './core/types';
import { RUNNING } from './core/words';
import styles from './Header.module.css';
import { roleOf } from './StateChip';
import { Tile } from './Tile';
import { handFocusOn } from './focusHandOver';
import type { HeldActionsProps } from './HeldActions';
import { NotLoaded } from './NotLoaded';

const HeldActions = lazy(async () =>
  import('./HeldActions').catch(() => ({ default: (_: HeldActionsProps) => <NotLoaded /> })),
);

// The action cluster holds only the controls this state offers, with a shared width for a button and the progress that replaces it.

export type HeaderProps = {
  readonly row: RowView;
  readonly model: PluginsModel;
  /** The person asked to uninstall (or unlink) the plugin: the page confirms before it calls the model. */
  readonly onUninstall: (id: string) => void;
  readonly catalog?: CatalogPlugin | undefined;
  readonly update?: HeaderAction | undefined;
  readonly releaseWorking?: string | undefined;
  readonly onVersions?: (() => void) | undefined;
  readonly onOpenPlugin?: (() => void) | undefined;
  readonly onOpenSettings?: (() => void) | undefined;
  readonly onOpenLink?: ((url: string) => void) | undefined;
};

type HeaderAction = {
  readonly label: string;
  readonly run?: (() => void) | undefined;
  readonly reason?: string | undefined;
};

/** The label of work this page started, in the words of what is going on. */
const WORKING: Readonly<Record<Operation, string>> = {
  reload: 'Reloading…',
  retry: 'Retrying…',
  enable: 'Enabling…',
  disable: 'Disabling…',
  uninstall: 'Uninstalling…',
  restore: 'Putting back…',
  remove: 'Removing…',
};

type Verb = {
  readonly label: 'Retry' | 'Enable' | 'Start';
  readonly icon: IconName;
  readonly availability: Availability;
  readonly run: (model: PluginsModel, id: string) => void;
};

/** The verb of the primary slot for a state: the one thing that gets the plugin going again, or none. Reload is the verb of a stopped plugin too, so the secondary slot does not repeat it. */
function verbOf(row: RowView): Verb | undefined {
  const { kind } = row.state;
  if (kind === 'failed') {
    return {
      label: 'Retry',
      icon: 'rotate-cw',
      availability: row.actions.retry,
      run: (model, id) => {
        model.retry(id);
      },
    };
  }

  if (kind === 'disabled') {
    return {
      label: 'Enable',
      icon: 'power',
      availability: row.actions.enable,
      run: (model, id) => {
        model.enable(id);
      },
    };
  }

  if (kind === 'stopped') {
    return {
      label: 'Start',
      icon: 'play',
      availability: row.actions.reload,
      run: (model, id) => {
        model.reload(id);
      },
    };
  }

  return undefined;
}

/** The items of the More menu for a plugin: Disable while it can be, and Uninstall (Unlink for a development link) unless the product ships the plugin. Uninstall stays, unavailable, while work is under way. */
function itemsOf(row: RowView, model: PluginsModel, onUninstall: (id: string) => void): MenuItem[] {
  const items: MenuItem[] = [];
  if (row.actions.disable.available) {
    items.push({
      kind: 'action',
      id: 'disable',
      icon: 'power-off',
      label: 'Disable',
      onSelect: () => {
        model.disable(row.id);
      },
    });
  }

  // A plugin that is held back is removed by its own button (`HeldActions`).
  if (!row.plugin.builtin && row.state.cause !== 'interrupted') {
    if (items.length > 0) {
      items.push({ kind: 'separator', id: 'uninstall-separator' });
    }

    items.push({
      kind: 'action',
      id: 'uninstall',
      label: row.plugin.devMode ? 'Unlink…' : 'Uninstall…',
      destructive: true,
      disabled: !row.actions.uninstall.available,
      onSelect: () => {
        onUninstall(row.id);
      },
    });
  }

  return items;
}

type ProgressProps = {
  readonly word: string;
  readonly name: string;
  /** Whether a press handed its focus to the progress; asked once, when the progress appears. */
  readonly claim?: (() => boolean) | undefined;
  /** The registry primary action can disappear once the host reports the new installation. */
  readonly restoreToDetail?: boolean | undefined;
};

/**
 * A press can pass its focus to the progress; when it ends, focus goes to a remaining action or the detail itself.
 */
function Progress({ word, name, claim, restoreToDetail = false }: ProgressProps) {
  const group = useRef<HTMLDivElement>(null);
  const latest = useRef(claim);
  useLayoutEffect(() => {
    latest.current = claim;
  });
  useLayoutEffect(() => {
    const element = group.current;
    if (element === null) {
      return undefined;
    }

    const doc = element.ownerDocument;
    if (latest.current?.()) {
      element.focus();
      // A release confirmation may still be closing its modal in this commit.
      if (doc.activeElement !== element) {
        queueMicrotask(() => {
          if (element.isConnected && doc.activeElement === doc.body) {
            element.focus();
          }
        });
      }
    }

    return () => {
      if (element.contains(doc.activeElement)) {
        handFocusOn(element, restoreToDetail);
      }
    };
  }, [restoreToDetail]);

  const label = `${word.replace(/…$/, '')} ${name}`;
  return (
    <div
      ref={group}
      className={styles.progress}
      role="group"
      aria-label={label}
      aria-busy="true"
      tabIndex={-1}
      data-pl-part="head-progress"
    >
      <span className={styles.progressLabel}>{word}</span>
      <ProgressBar
        label={label}
        value="indeterminate"
        valueText={word}
        indeterminateMotion="sweep"
      />
    </div>
  );
}

function HeaderFrame({
  name,
  tile,
  version,
  summary,
  facts,
  meta,
  primary,
  secondary,
  more,
}: {
  readonly name: string;
  readonly tile: TileSpec;
  readonly version: string;
  readonly summary: string;
  readonly facts: readonly ReactNode[];
  readonly meta: ReactNode;
  readonly primary: ReactNode;
  readonly secondary?: ReactNode;
  readonly more: ReactNode;
}) {
  return (
    <header className={styles.head} data-pl-part="head">
      <span className={styles.tile} data-pl-part="head-tile">
        <Tile tile={tile} size={28} />
      </span>
      <div className={styles.line}>
        <div className={styles.name}>
          <Text as="h2" variant="heading" data-pl-part="head-title">
            {name}
          </Text>
        </div>
        {primary == null && secondary == null && more == null ? null : (
          <div className={styles.actions} data-pl-part="head-actions">
            {primary == null ? null : (
              <div className={styles.slot} data-pl-part="slot-primary">
                {primary}
              </div>
            )}
            {secondary == null ? null : (
              <div className={styles.slot} data-pl-part="slot-secondary">
                {secondary}
              </div>
            )}
            {more == null ? null : (
              <div className={styles.more} data-pl-part="slot-more">
                {more}
              </div>
            )}
          </div>
        )}
      </div>
      <div className={styles.meta} data-pl-part="head-meta">
        <Line gap={8}>
          {version === '' ? null : (
            <span className={styles.version} data-pl-part="head-version">
              {version}
            </span>
          )}
          {meta}
        </Line>
      </div>
      <p className={styles.facts} data-pl-part="facts">
        {facts.map((fact, index) => (
          <Fragment key={index}>
            {index === 0 ? null : (
              <span className={styles.sep} aria-hidden="true">
                {' · '}
              </span>
            )}
            {typeof fact === 'string' ? <span>{fact}</span> : fact}
          </Fragment>
        ))}
      </p>
      <p className={styles.summary} data-pl-part="summary">
        {summary}
      </p>
    </header>
  );
}

function headerFacts(
  publisher: string,
  license: string,
  category: string,
  catalog: CatalogPlugin | undefined,
  repository: string,
  onOpenLink: HeaderProps['onOpenLink'],
): ReactNode[] {
  const facts: ReactNode[] = [publisher === '' ? '' : `by ${publisher}`, license, category].filter(
    Boolean,
  );
  if (catalog !== undefined && catalog.shared !== true) {
    facts.push(`${compactCount(catalog.download_count)} downloads`);
    const rating = ratingOf(catalog);
    if (rating !== undefined) {
      facts.push(<Rating variant="header" value={rating} count={catalog.review_count} />);
    }
  }

  if (repository !== '') {
    const label = (
      <>
        Repository <Icon name="external-link" size={12} />
      </>
    );
    const open = (event: MouseEvent<HTMLButtonElement>) => {
      if (!event.defaultPrevented && event.button === (event.type === 'auxclick' ? 1 : 0)) {
        event.preventDefault();
        onOpenLink?.(repository);
      }
    };

    facts.push(
      onOpenLink === undefined ? (
        <a
          href={repository}
          tabIndex={0}
          className={styles.externalLink}
          target="_blank"
          rel="noopener noreferrer"
        >
          {label}
        </a>
      ) : (
        <button
          type="button"
          role="link"
          tabIndex={0}
          className={styles.externalLink}
          onClick={open}
          onAuxClick={open}
        >
          {label}
        </button>
      ),
    );
  }

  return facts;
}

/** A submitted release confirmation gives focus to progress, not a plugin selected during someone else's work. */
function releaseClaim(): boolean {
  const focused = document.activeElement;
  return (
    focused === document.body || focused?.closest('[data-pl-part="release-confirmation"]') != null
  );
}

export function Header({
  row,
  model,
  onUninstall,
  catalog,
  update,
  releaseWorking,
  onVersions,
  onOpenPlugin,
  onOpenSettings,
  onOpenLink,
}: HeaderProps) {
  const { plugin, state } = row;
  const busy = row.op !== null || state.busy || releaseWorking !== undefined;
  const verb = verbOf(row);
  const hasMore =
    row.actions.disable.available ||
    !plugin.builtin ||
    onVersions !== undefined ||
    onOpenPlugin !== undefined ||
    onOpenSettings !== undefined;
  const openFirst = verb === undefined && onOpenPlugin !== undefined;
  const revision = JSON.stringify([
    plugin.name,
    row.actions.disable.available,
    plugin.builtin ? null : [plugin.devMode, row.actions.uninstall.available],
    releaseWorking,
    onVersions !== undefined,
    onOpenPlugin !== undefined,
    onOpenSettings !== undefined,
    openFirst && update !== undefined,
  ]);
  const menu = useMenu((key) => {
    const opened = key === undefined ? undefined : model.row(key);
    if (opened === undefined) {
      return undefined;
    }

    const items = itemsOf(opened, model, onUninstall);
    if (releaseWorking !== undefined) {
      for (let i = 0; i < items.length; i++) {
        const item = items[i];
        if (item?.kind === 'action') {
          items[i] = { ...item, disabled: 'Wait for the current plugin activity to finish.' };
        }
      }
    }

    if (
      items.length > 0 &&
      (onOpenPlugin !== undefined || onOpenSettings !== undefined || onVersions !== undefined)
    ) {
      items.push({ kind: 'separator', id: 'plugin-links' });
    }

    // "Open" and an update take both slots, so that Reload is here.
    if (openFirst && update !== undefined && key === row.id && opened.actions.reload.available) {
      items.push({
        id: 'reload',
        kind: 'action',
        label: 'Reload',
        icon: 'refresh',
        onSelect: () => {
          model.reload(opened.id);
        },
      });
    }

    if (onOpenPlugin !== undefined) {
      items.push({
        id: 'open',
        kind: 'action',
        label: `Open ${plugin.name}`,
        icon: 'external-link',
        onSelect: onOpenPlugin,
      });
    }

    if (onOpenSettings !== undefined) {
      items.push({
        id: 'settings',
        kind: 'action',
        label: `Open ${plugin.name} settings`,
        icon: 'settings',
        onSelect: onOpenSettings,
      });
    }

    if (onVersions !== undefined) {
      items.push({
        id: 'versions',
        kind: 'action',
        label: 'Other versions…',
        icon: 'history',
        onSelect: onVersions,
      });
    }

    return items;
  }, revision);
  const pressed = useRef(false);
  const change =
    update === undefined ? null : (
      <Button
        variant={verb === undefined && !openFirst ? 'primary' : 'secondary'}
        icon="download"
        disabledReason={update.reason}
        onClick={update.run}
      >
        {update.label}
      </Button>
    );
  return (
    <HeaderFrame
      name={plugin.name}
      tile={row.tile}
      version={plugin.version}
      facts={headerFacts(
        plugin.publisher,
        plugin.license,
        plugin.category,
        plugin.devMode || plugin.builtin ? undefined : catalog,
        plugin.repository,
        onOpenLink,
      )}
      summary={plugin.description}
      primary={
        busy ? (
          <Progress
            word={releaseWorking ?? (row.op === null ? `${state.word}…` : WORKING[row.op])}
            name={plugin.name}
            claim={() => {
              const had = pressed.current;
              pressed.current = false;
              return had || (releaseWorking !== undefined && releaseClaim());
            }}
          />
        ) : state.cause === 'interrupted' ? (
          <Suspense fallback={null}>
            <HeldActions
              row={row}
              model={model}
              onPress={() => {
                pressed.current = true;
              }}
            />
          </Suspense>
        ) : openFirst ? (
          <Button variant="primary" icon="external-link" onClick={onOpenPlugin}>
            Open
          </Button>
        ) : verb === undefined ? (
          change
        ) : (
          <Button
            variant="primary"
            icon={verb.icon}
            disabledReason={verb.availability.available ? undefined : verb.availability.reason}
            onClick={() => {
              pressed.current = true;
              verb.run(model, row.id);
            }}
          >
            {verb.label}
          </Button>
        )
      }
      secondary={
        releaseWorking !== undefined || state.cause === 'interrupted' ? null : (verb !==
            undefined ||
            openFirst) &&
          change !== null ? (
          change
        ) : row.actions.reload.available && state.kind !== 'stopped' ? (
          <Button
            icon="refresh"
            onClick={() => {
              pressed.current = true;
              model.reload(row.id);
            }}
          >
            Reload
          </Button>
        ) : null
      }
      more={
        hasMore ? (
          <IconButton
            icon="ellipsis"
            label={`More actions for ${plugin.name}`}
            variant="ghost"
            size="row"
            data-pl-part="head-more"
            data-ov-menu-label={`Actions for ${plugin.name}`}
            {...menuTrigger(menu, row.id)}
          />
        ) : null
      }
      meta={
        <>
          {catalog?.official && !plugin.devMode ? <Chip>Official listing</Chip> : null}
          {plugin.builtin ? (
            <Chip data-pl-part="head-origin">Built-in</Chip>
          ) : plugin.devMode ? (
            <Chip data-pl-part="head-origin">Dev-linked</Chip>
          ) : null}
          <Status role={roleOf(state)} data-pl-part="head-chip">
            {state.word || RUNNING}
          </Status>
        </>
      }
    />
  );
}

const REGISTRY_TILE: TileSpec = {
  icon: 'puzzle',
  accent: undefined,
  image: undefined,
  status: undefined,
};

export function RegistryHeader({
  plugin,
  version,
  channel,
  action,
  working,
  onVersions,
  onOpenLink,
}: {
  readonly plugin: CatalogPlugin;
  readonly version: string;
  /** The feature channel of the build on offer, for a plugin with no stable release. */
  readonly channel?: string | undefined;
  readonly action: HeaderAction | undefined;
  readonly working: string | undefined;
  readonly onVersions: (() => void) | undefined;
  readonly onOpenLink: HeaderProps['onOpenLink'];
}) {
  const name = plugin.name || plugin.id;
  const menu = useMenu(
    onVersions === undefined
      ? []
      : [
          {
            id: 'versions',
            kind: 'action',
            label: 'Other versions…',
            icon: 'history',
            onSelect: onVersions,
          },
        ],
  );
  return (
    <HeaderFrame
      name={name}
      tile={REGISTRY_TILE}
      version={version}
      summary={plugin.description}
      facts={headerFacts(
        plugin.publisher_name,
        plugin.license,
        plugin.category,
        plugin,
        pluginWebAddress(plugin.repository),
        onOpenLink,
      )}
      primary={
        working !== undefined ? (
          <Progress word={working} name={name} claim={releaseClaim} restoreToDetail />
        ) : action === undefined ? null : (
          <Button
            variant="primary"
            icon="download"
            disabledReason={action.reason}
            onClick={action.run}
          >
            {action.label}
          </Button>
        )
      }
      more={
        onVersions === undefined ? null : (
          <IconButton
            icon="ellipsis"
            label={`More actions for ${name}`}
            variant="ghost"
            size="row"
            data-pl-part="head-more"
            {...menuTrigger(menu)}
          />
        )
      }
      meta={
        plugin.shared === true ? (
          <Chip>Private</Chip>
        ) : (
          <>
            {plugin.official ? <Chip>Official</Chip> : null}
            <Chip>Registry</Chip>
            {channel === undefined ? null : (
              <>
                <Chip>Release candidate</Chip>
                <Chip>{channel}</Chip>
              </>
            )}
          </>
        )
      }
    />
  );
}
