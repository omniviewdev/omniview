import { Button, EmptyBody, ErrorBody, LoadingBody, TabPanel, Tabs, Text } from '@omniviewdev/kit';
import { useId, useState, type ReactNode } from 'react';
import { channelOf, recommendedRelease, releaseChangeBlocked, releaseVerb, type CatalogPlugin, type Marketplace, type Release } from './core/catalog';
import type { PluginsModel, RowView } from './core/model';
import { RUNNING } from './core/words';
import styles from './Detail.module.css';
import { DetailsCard } from './DetailsCard';
import { ExtensionsCard } from './ExtensionsCard';
import { Development, type DevelopmentClient } from './Development';
import { Header, MarketplaceHeader } from './Header';
import { useRow } from './hooks';
import { useReleaseHistory } from './marketplace';
import { ChannelVersions, Changelog, PackageReadme, Permissions, Reviews, VersionChooser, Versions } from './ReleasePanels';
import { StatusLane } from './StatusLane';

const SECTIONS = [
  { id: 'overview', label: 'Overview' },
  { id: 'versions', label: 'Versions' },
  { id: 'changelog', label: 'Changelog' },
  { id: 'permissions', label: 'Permissions' },
  { id: 'reviews', label: 'Reviews' },
  { id: 'status', label: 'Status' },
] as const;
const NO_RELEASES: readonly Release[] = [];
const WAIT = 'Wait for the current plugin operation to finish.';

type Published = {
  readonly entry: CatalogPlugin | undefined;
  readonly client: Marketplace;
  readonly onChoose: (release: Release, effectiveChannel: string) => void;
  readonly onOpenLink: (url: string) => void;
};

export type ReleaseFailure = { readonly title: string; readonly detail: string; readonly retry?: (() => void) | undefined };

export type DetailProps = {
  readonly model: PluginsModel;
  /** The plugin to show, or null for none. */
  readonly id: string | null;
  /** The person asked to uninstall (or unlink) the plugin: the page confirms, and then calls the model. */
  readonly onUninstall: (id: string) => void;
  readonly published?: Published | undefined;
  readonly working?: string | undefined;
  readonly releaseBusy?: boolean | undefined;
  readonly failure?: ReleaseFailure | undefined;
  readonly onOpenPlugin?: (() => void) | undefined;
  readonly onOpenSettings?: (() => void) | undefined;
  readonly development?: DevelopmentClient | undefined;
};

type PaneProps = DetailProps & { readonly id: string; readonly row: RowView | undefined };

function DetailPane({ id, row, model, onUninstall, published, working, releaseBusy, failure, onOpenPlugin, onOpenSettings, development }: PaneProps) {
  const tabId = useId();
  const [tab, setTab] = useState<string>('overview');
  const [choosing, setChoosing] = useState(false);
  const [lookup, setLookup] = useState(false);
  const local = row?.plugin;
  const entry = published?.entry;
  const canLookUp = published !== undefined && local !== undefined && !local.builtin && !local.devMode;
  const canReadRegistry = entry !== undefined || (canLookUp && (lookup || local.releaseChannel !== ''));
  const history = useReleaseHistory(canReadRegistry ? published?.client : undefined, id, local?.releaseChannel ?? '');
  const plugin = local ?? entry;
  if (plugin === undefined) {
    return null;
  }

  const versionList = history.data?.versions ?? NO_RELEASES;
  const recommended = recommendedRelease(history.data);
  const update = recommended !== undefined && local !== undefined && !local.builtin && !local.devMode && releaseVerb(local, recommended) === 'Update' ? recommended : undefined;
  const currentRelease = local === undefined ? (recommended ?? versionList[0]) : undefined;
  const actionBlocked = releaseBusy === true ? WAIT : releaseChangeBlocked(row);
  const open = row?.state.kind === 'running' ? onOpenPlugin : undefined;
  const openSettings = local?.hasSettings === true && row?.state.kind === 'running' ? onOpenSettings : undefined;
  const name = plugin.name || plugin.id;
  const openVersions = () => {
    setChoosing(true);
  };

  const choose = (release: Release) => {
    if (history.data !== undefined && actionBlocked === undefined) {
      published?.onChoose(release, history.data.effectiveChannel);
    }
  };

  const releaseState = !canReadRegistry || history.data !== undefined ? undefined : history.isError
    ? <ErrorBody title="Couldn’t load release history" onRetry={() => {
      void history.refetch();
    }} />
    : <LoadingBody label="release history" columns={3} />;

  let panel: ReactNode;
  switch (tab) {
    case 'versions': {
      const options = { releases: versionList, installed: local, recommended, actionBlocked, choose };
      panel = releaseState ?? (canLookUp && !canReadRegistry
        ? <div className={styles.document}>
          <EmptyBody title="Marketplace history has not been loaded" hint="Check the configured marketplace for releases published under this plugin ID." />
          <Button onClick={() => {
            setLookup(true);
          }}>Check marketplace</Button>
        </div>
        : published !== undefined && history.data?.showFeatureChannels === true
          ? <ChannelVersions {...options} client={published.client} id={id} installedChannel={local?.releaseChannel ?? ''} />
          : <Versions {...options} />);
      break;
    }

    case 'changelog':
      panel = releaseState ?? (published === undefined ? <EmptyBody title="No published changelog" /> : <Changelog releases={versionList} installed={local} onOpenLink={published.onOpenLink} />);
      break;
    case 'permissions':
      panel = local === undefined && releaseState !== undefined ? releaseState : <Permissions installed={local} release={update ?? (local === undefined ? currentRelease : undefined)} />;
      break;
    case 'reviews':
      panel = published === undefined || entry === undefined ? <EmptyBody title="No marketplace reviews" /> : <Reviews plugin={entry} client={published.client} />;
      break;
    case 'status':
      panel = row === undefined ? <EmptyBody title="Not installed" hint="Plugin health appears here after installation." /> : (
        <div className={styles.document}>
          <Text as="h3" variant="title">Health</Text>
          <dl className={styles.health}>
            <div><dt>State</dt><dd>{row.state.word || RUNNING}</dd></div>
            <div><dt>Service phase</dt><dd>{row.plugin.phase || 'Not reported'}</dd></div>
            <div><dt>Version</dt><dd>{row.plugin.version}</dd></div>
            <div><dt>Enabled</dt><dd>{row.plugin.enabled ? 'Yes' : 'No'}</dd></div>
          </dl>
          <Text>{row.state.sentence}</Text>
          {open === undefined ? null : <Button icon="external-link" onClick={open}>{`Open ${name}`}</Button>}
          {development === undefined || !row.plugin.devMode ? null : <Development client={development} id={row.id} />}
        </div>
      );
      break;
    default:
      panel = (
        <div className={styles.overview}>
          <div className={styles.about}>
            {published === undefined || !canReadRegistry ? <><Text as="h3" variant="title">About</Text><Text tone="muted">No marketplace README is available for this plugin.</Text></>
              : <PackageReadme client={published.client} id={id} onOpenLink={published.onOpenLink} />}
            {row === undefined ? null : <ExtensionsCard id={row.id} />}
          </div>
          <DetailsCard plugin={plugin} release={currentRelease} onOpenSettings={openSettings} />
        </div>
      );
  }

  return (
    <section className={styles.pane} aria-label={name} tabIndex={-1} data-pl-part="detail">
      {row !== undefined ? (
        <Header
          row={row}
          model={model}
          onUninstall={onUninstall}
          catalog={entry}
          onVersions={versionList.length !== 0 && !row.plugin.builtin && !row.plugin.devMode ? openVersions : undefined}
          onOpenPlugin={open}
          onOpenSettings={openSettings}
          releaseWorking={working}
          update={update === undefined ? undefined : { label: `Update to ${update.version}`, reason: actionBlocked, run: () => {
            choose(update);
          } }}
        />
      ) : entry === undefined ? null : (
        <MarketplaceHeader
          plugin={entry}
          version={currentRelease?.version ?? entry.latest_version}
          working={working}
          onVersions={versionList.length === 0 ? undefined : openVersions}
          install={recommended === undefined ? { label: 'Install', reason: history.isPending ? 'Checking releases…' : 'No compatible package is available.' }
            : { label: `Install ${recommended.version}`, reason: actionBlocked, run: () => {
              choose(recommended);
            } }}
        />
      )}
      {failure !== undefined ? (
        <div className={styles.offerLane} data-pl-part="lane" role="status">
          <Text as="p" variant="title">{failure.title}</Text><Text as="p">{failure.detail}</Text>
          {failure.retry === undefined ? null : <Button size="row" onClick={failure.retry}>Retry</Button>}
        </div>
      ) : row !== undefined ? (
        <StatusLane state={row.state} working={row.op !== null || working !== undefined} update={update === undefined || actionBlocked !== undefined ? undefined : {
          label: `Marketplace release available: ${update.version} · ${channelOf(update)}`,
          show: () => {
            setTab('changelog');
          },
        }} />
      ) : (
        <div className={styles.offerLane} data-pl-part="lane" role="status">
          <Text as="p" variant="title">{working ?? (history.isPending ? 'Checking releases…' : 'Not installed')}</Text>
          <Text as="p" tone="muted">{history.isError ? 'Couldn’t load release history.' : recommended === undefined && !history.isPending ? 'No compatible package is available.' : 'Review published versions and declared capabilities before installing.'}</Text>
        </div>
      )}
      <Tabs id={tabId} label={`${name} sections`} tabs={SECTIONS} selected={tab} onSelect={setTab} data-pl-part="detail-tabs" />
      <div className={styles.scroll} key={tab}>
        <TabPanel id={tabId} selected={tab}>{panel}</TabPanel>
      </div>
      {choosing && versionList.length !== 0 ? (
        <VersionChooser
          name={name} releases={versionList} installed={local} recommended={recommended} actionBlocked={actionBlocked}
          close={() => {
            setChoosing(false);
          }}
          choose={(release) => {
            setChoosing(false);
            choose(release);
          }}
        />
      ) : null}
    </section>
  );
}

export function Detail(props: DetailProps) {
  const { model, id, published } = props;
  const row = useRow(model, id ?? '');
  if (id !== null && (row !== undefined || published?.entry !== undefined)) {
    return <DetailPane key={id} {...props} id={id} row={row} />;
  }

  return (
    <section className={styles.pane} aria-label="Plugin details" tabIndex={-1} data-pl-part="detail">
      <div className={styles.empty} data-pl-part="detail-empty">
        <EmptyBody title="Select a plugin" hint="Choose a plugin in the list to see what it does and how it is doing." />
      </div>
    </section>
  );
}
