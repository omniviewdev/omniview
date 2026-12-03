import { Button, Chip, IconButton, ProgressBar, Status, Text, menuTrigger, useMenu, type IconName, type MenuItem } from '@omniviewdev/kit';
import { Fragment, useLayoutEffect, useRef, type ReactNode, type Ref } from 'react';
import type { Availability } from './core/availability';
import { compactCount, type CatalogPlugin } from './core/catalog';
import type { PluginsModel, RowView, Tile as TileSpec } from './core/model';
import type { Operation } from './core/types';
import { RUNNING } from './core/words';
import styles from './Header.module.css';
import { roleOf } from './StateChip';
import { Tile } from './Tile';

// The header of a plugin's detail (ch16 S133, S134; the mock's `.plug-head`): the tile, the name, the chips (version, origin, and the state LAST so that a state change moves no other chip), the action cluster, the facts and the summary.
// The cluster is three slots that never change size: the primary one (Retry, Enable or Start, or the progress while work is under way), the secondary one (Reload) and the More menu. What a state shows is chosen INSIDE a slot, so no
// button, bar or chip moves when the state changes. Every action is the model's; this file invents none.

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
};

type HeaderAction = { readonly label: string; readonly run?: (() => void) | undefined; readonly reason?: string | undefined };

/** The label of work this page started, in the words of what is going on. */
const WORKING: Readonly<Record<Operation, string>> = {
  reload: 'Reloading…',
  retry: 'Retrying…',
  enable: 'Enabling…',
  disable: 'Disabling…',
  uninstall: 'Uninstalling…',
};

type Verb = { readonly label: 'Retry' | 'Enable' | 'Start'; readonly icon: IconName; readonly availability: Availability; readonly run: (model: PluginsModel, id: string) => void };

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

  if (!row.plugin.builtin) {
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
  /** The progress had the focus when the work ended: the focus goes to a control that is left. */
  readonly leave?: (() => void) | undefined;
};

/**
 * The progress that takes the primary slot while work is under way (S134): one step label over a 4 px track. It is a focusable group (tabindex -1): when the control a person pressed is replaced by it, the focus lands here instead of
 * on the body, and when the work ends and the progress goes, the focus goes back to a control of the cluster. Under reduced motion the bar is still.
 */
function Progress({ word, name, claim, leave }: ProgressProps) {
  const group = useRef<HTMLDivElement>(null);
  const latest = useRef({ claim, leave });
  useLayoutEffect(() => {
    latest.current = { claim, leave };
  });
  useLayoutEffect(() => {
    const element = group.current;
    if (element === null) {
      return undefined;
    }

    if (latest.current.claim?.()) {
      element.focus();
    }

    return () => {
      // This runs before the group leaves the document, so the focus is still readable here.
      if (element.contains(element.ownerDocument.activeElement)) {
        latest.current.leave?.();
      }
    };
  }, []);

  const label = `${word.replace(/…$/, '')} ${name}`;
  return (
    <div ref={group} className={styles.progress} role="group" aria-label={label} aria-busy="true" tabIndex={-1} data-pl-part="head-progress">
      <span className={styles.progressLabel}>{word}</span>
      <ProgressBar label={label} value="indeterminate" valueText={word} indeterminateMotion="sweep" />
    </div>
  );
}

function HeaderFrame({ name, tile, version, summary, facts, meta, primary, secondary, more, cluster }: {
  readonly name: string;
  readonly tile: TileSpec;
  readonly version: string;
  readonly summary: string;
  readonly facts: readonly string[];
  readonly meta: ReactNode;
  readonly primary: ReactNode;
  readonly secondary?: ReactNode;
  readonly more: ReactNode;
  readonly cluster?: Ref<HTMLDivElement> | undefined;
}) {
  return (
    <header className={styles.head} data-pl-part="head">
      <span className={styles.tile} data-pl-part="head-tile"><Tile tile={tile} size={28} /></span>
      <div className={styles.line}>
        <div className={styles.name}><Text as="h2" variant="heading" data-pl-part="head-title">{name}</Text></div>
        <div className={styles.actions} ref={cluster} data-pl-part="head-actions">
          <div className={styles.slot} data-pl-part="slot-primary">{primary}</div>
          <div className={styles.slot} data-pl-part="slot-secondary">{secondary}</div>
          <div className={styles.more} data-pl-part="slot-more">{more}</div>
        </div>
      </div>
      <div className={styles.meta} data-pl-part="head-meta">
        {version === '' ? null : <span className={styles.version} data-pl-part="head-version">{version}</span>}
        {meta}
      </div>
      <p className={styles.facts} data-pl-part="facts">
        {facts.map((text, index) => (
          <Fragment key={`${String(index)}:${text}`}>
            {index === 0 ? null : <span className={styles.sep} aria-hidden="true">{' · '}</span>}
            {text}
          </Fragment>
        ))}
      </p>
      <p className={styles.summary} data-pl-part="summary">{summary}</p>
    </header>
  );
}

function headerFacts(publisher: string, license: string, category: string, catalog: CatalogPlugin | undefined): string[] {
  const facts = [publisher === '' ? '' : `by ${publisher}`, license, category].filter(Boolean);
  if (catalog !== undefined) {
    facts.push(`${compactCount(catalog.download_count)} downloads`);
    if (catalog.review_count > 0) {
      facts.push(`${catalog.average_rating.toFixed(1)} out of 5`);
    }
  }

  return facts;
}

export function Header({ row, model, onUninstall, catalog, update, releaseWorking, onVersions, onOpenPlugin, onOpenSettings }: HeaderProps) {
  const { plugin, state } = row;
  const busy = row.op !== null || state.busy || releaseWorking !== undefined;
  const verb = verbOf(row);
  const hasMore = row.actions.disable.available || !plugin.builtin || onVersions !== undefined || onOpenPlugin !== undefined || onOpenSettings !== undefined;
  const revision = JSON.stringify([plugin.name, row.actions.disable.available, plugin.builtin ? null : [plugin.devMode, row.actions.uninstall.available], releaseWorking, onVersions !== undefined, onOpenPlugin !== undefined, onOpenSettings !== undefined]);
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
          items[i] = { ...item, disabled: 'Wait for the current plugin operation to finish.' };
        }
      }
    }

    if (items.length > 0 && (onOpenPlugin !== undefined || onOpenSettings !== undefined || onVersions !== undefined)) {
      items.push({ kind: 'separator', id: 'plugin-links' });
    }

    if (onOpenPlugin !== undefined) {
      items.push({ id: 'open', kind: 'action', label: `Open ${plugin.name}`, icon: 'external-link', onSelect: onOpenPlugin });
    }

    if (onOpenSettings !== undefined) {
      items.push({ id: 'settings', kind: 'action', label: `Open ${plugin.name} settings`, icon: 'settings', onSelect: onOpenSettings });
    }

    if (onVersions !== undefined) {
      items.push({ id: 'versions', kind: 'action', label: 'Other versions…', icon: 'history', onSelect: onVersions });
    }

    return items;
  }, revision);
  const cluster = useRef<HTMLDivElement>(null);
  const pressed = useRef(false);
  const change = update === undefined ? null : <Button variant={verb === undefined ? 'primary' : 'secondary'} icon="download" disabledReason={update.reason} onClick={update.run}>{update.label}</Button>;
  return (
    <HeaderFrame
      name={plugin.name}
      tile={row.tile}
      version={plugin.version}
      cluster={cluster}
      facts={headerFacts(plugin.publisher, plugin.license, plugin.category, catalog)}
      summary={plugin.description}
      primary={busy ? (
        <Progress
          word={releaseWorking ?? (row.op === null ? `${state.word}…` : WORKING[row.op])}
          name={plugin.name}
          claim={() => {
            const had = pressed.current;
            pressed.current = false;
            return had;
          }}
          leave={() => {
            queueMicrotask(() => {
              const root = cluster.current;
              (root?.querySelector<HTMLElement>('button') ?? root?.closest<HTMLElement>('[data-pl-part="detail"]'))?.focus();
            });
          }}
        />
      ) : verb === undefined ? change : (
        <Button variant="primary" icon={verb.icon} disabledReason={verb.availability.available ? undefined : verb.availability.reason} onClick={() => {
          pressed.current = true;
          verb.run(model, row.id);
        }}>
          {verb.label}
        </Button>
      )}
      secondary={releaseWorking !== undefined ? null : verb !== undefined && change !== null ? change : row.actions.reload.available && state.kind !== 'stopped' ? (
        <Button icon="refresh" onClick={() => {
          pressed.current = true;
          model.reload(row.id);
        }}>Reload</Button>
      ) : null}
      more={hasMore ? (
        <IconButton icon="ellipsis" label={`More actions for ${plugin.name}`} variant="ghost" size="row" data-pl-part="head-more" data-ov-menu-label={`Actions for ${plugin.name}`} {...menuTrigger(menu, row.id)} />
      ) : null}
      meta={(
        <>
          {catalog?.official && !plugin.devMode ? <Chip>Official listing</Chip> : null}
          {plugin.builtin ? <Chip data-pl-part="head-origin">Built-in</Chip> : plugin.devMode ? <Chip data-pl-part="head-origin">Dev-linked</Chip> : null}
          <Status role={roleOf(state)} data-pl-part="head-chip">{state.word || RUNNING}</Status>
        </>
      )}
    />
  );
}

const MARKET_TILE: TileSpec = { icon: 'puzzle', accent: undefined };

export function MarketplaceHeader({ plugin, version, install, working, onVersions }: {
  readonly plugin: CatalogPlugin;
  readonly version: string;
  readonly install: HeaderAction;
  readonly working: string | undefined;
  readonly onVersions: (() => void) | undefined;
}) {
  const name = plugin.name || plugin.id;
  const menu = useMenu(onVersions === undefined ? [] : [{ id: 'versions', kind: 'action', label: 'Other versions…', icon: 'history', onSelect: onVersions }]);
  return (
    <HeaderFrame
      name={name}
      tile={MARKET_TILE}
      version={version}
      summary={plugin.description}
      facts={headerFacts(plugin.publisher_name, plugin.license, plugin.category, plugin)}
      primary={working === undefined ? <Button variant="primary" icon="download" disabledReason={install.reason} onClick={install.run}>{install.label}</Button> : <Progress word={working} name={name} />}
      more={onVersions === undefined ? null : <IconButton icon="ellipsis" label={`More actions for ${name}`} variant="ghost" size="row" {...menuTrigger(menu)} />}
      meta={<>{plugin.official ? <Chip>Official</Chip> : null}<Chip>Marketplace</Chip></>}
    />
  );
}
