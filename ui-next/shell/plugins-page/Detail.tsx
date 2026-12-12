import { Button, EmptyBody, ErrorBody, LoadingBody, TabPanel, Tabs, Text } from '@omniviewdev/kit';
import { useId, useMemo, useState, type ReactNode } from 'react';
import type { EventSource } from '../../plugins/host/lifecycle';
import { channelOf, isPortableTheme, marketplaceInstallation, otherRegistry, recommendedRelease, releaseChangeBlocked, releaseVerb, type CatalogPlugin, type Marketplace, type Release, type Source } from './core/catalog';
import type { PluginsModel, RowView } from './core/model';
import { RUNNING } from './core/words';
import styles from './Detail.module.css';
import { DetailsCard } from './DetailsCard';
import { ExtensionsCard } from './ExtensionsCard';
import { Development, type DevelopmentClient } from './Development';
import { Header, MarketplaceHeader } from './Header';
import { useRow } from './hooks';
import { useRecommendation, useReleaseHistory } from './marketplace';
import { ChannelVersions, Changelog, InstalledReadme, MoreReleases, PackageReadme, Permissions, Reviews, VersionChooser, Versions } from './ReleasePanels';
import { StatusLane } from './StatusLane';
import { ThemeRegistryGallery } from './ThemeRegistryGallery';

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
  readonly onChoose: (release: Release, effectiveChannel: string, keepChannel: boolean) => void;
};

export type ReleaseFailure = { readonly title: string; readonly detail: string; readonly retry?: (() => void) | undefined; readonly settings?: (() => void) | undefined };

export type DetailProps = {
  readonly model: PluginsModel;
  /** The plugin to show, or null for none. */
  readonly id: string | null;
  readonly source: Source;
  /** The person asked to uninstall (or unlink) the plugin: the page confirms, and then calls the model. */
  readonly onUninstall: (id: string) => void;
  readonly published?: Published | undefined;
  readonly themePreview?: ((release: Release) => ReactNode) | undefined;
  readonly working?: string | undefined;
  readonly releaseBusy?: boolean | undefined;
  readonly failure?: ReleaseFailure | undefined;
  readonly onOpenPlugin?: (() => void) | undefined;
  readonly onOpenSettings?: (() => void) | undefined;
  readonly development?: DevelopmentClient | undefined;
  readonly readInstalledReadme?: ((id: string, revision: string) => Promise<string>) | undefined;
  readonly onOpenLink?: ((url: string) => void) | undefined;
  readonly events?: EventSource | undefined;
};

type PaneProps = DetailProps & { readonly id: string; readonly row: RowView | undefined };

function DetailPane({ id, source, row, model, onUninstall, published, themePreview, working, releaseBusy, failure, onOpenPlugin, onOpenSettings, development, readInstalledReadme, onOpenLink, events }: PaneProps) {
  const tabId = useId();
  const [tab, setTab] = useState<string>('overview');
  const [choosing, setChoosing] = useState(false);
  const [lookup, setLookup] = useState(false);
  const local = row?.plugin;
  const entry = published?.entry;
  const market = source === 'marketplace';
  const registrySource = published?.client.registry;
  const archive = marketplaceInstallation(row, registrySource);
  const installedPackage = archive?.plugin;
  // Keep the full inventory row for ID ownership checks, not as the public listing's identity.
  const health = market ? archive : row;
  const unmatched = market && archive === undefined ? local : undefined;
  const unconfirmed = unmatched?.revision === '';
  const conflictingRegistry = otherRegistry(row, registrySource);
  const otherSource = unmatched === undefined ? undefined : unconfirmed ? 'Wait for the host to report the installed package.'
    : conflictingRegistry !== undefined ? `This plugin is installed from ${conflictingRegistry}. Manage that installation in Installed.`
      : `${unmatched.builtin ? 'A built-in plugin' : 'A development link'} uses this ID. Manage it in Installed.`;
  const noInstallation = unconfirmed ? 'Installed package not yet confirmed' : otherSource === undefined ? 'Not installed' : 'Marketplace package not installed';
  const reviewListing = market || installedPackage !== undefined ? entry : undefined;
  const reviewCount = reviewListing?.review_count ?? 0;
  const sections = useMemo(() => reviewCount > 0 ? SECTIONS.map((section) => section.id === 'reviews' ? { ...section, count: reviewCount } : section) : SECTIONS, [reviewCount]);
  const installedChannel = installedPackage?.releaseChannel ?? '';
  const canLookUp = published !== undefined && installedPackage !== undefined;
  const canReadRegistry = market ? entry !== undefined : canLookUp && (entry !== undefined || lookup || installedChannel !== '');
  const registry = canReadRegistry ? published?.client : undefined;
  const recommendation = useRecommendation(registry, id, installedChannel);
  const readingHistory = choosing || tab === 'versions' || tab === 'changelog';
  const history = useReleaseHistory(readingHistory ? registry : undefined, id, installedChannel);
  const plugin = market ? entry : local;
  if (plugin === undefined) {
    return null;
  }

  const versionList = history.data?.versions ?? NO_RELEASES;
  const recommended = recommendedRelease(recommendation.data);
  const update = recommended !== undefined && installedPackage !== undefined && releaseVerb(installedPackage, recommended) === 'Update' ? recommended : undefined;
  const currentRelease = market ? (recommended ?? recommendation.data?.versions[0]) : undefined;
  const alternatives = recommendation.data !== undefined && (recommendation.data.more !== false || recommendation.data.versions.length > 1);
  const actionBlocked = releaseBusy === true ? WAIT : releaseChangeBlocked(row, registrySource);
  const active = health?.state.kind === 'running' || health?.state.kind === 'degraded';
  const open = active ? onOpenPlugin : undefined;
  const openSettings = !market && local?.hasSettings === true && active ? onOpenSettings : undefined;
  const name = plugin.name || plugin.id;
  const openVersions = () => {
    setChoosing(true);
  };

  const choose = (release: Release, keepChannel = false) => {
    const channel = history.data?.effectiveChannel ?? recommendation.data?.effectiveChannel;
    if (channel !== undefined && actionBlocked === undefined) {
      published?.onChoose(release, channel, keepChannel);
    }
  };

  const updateAction = update === undefined ? undefined : {
    label: `Update to ${update.version} from Marketplace`,
    reason: actionBlocked,
    run: () => {
      choose(update, true);
    },
  };

  const releaseState = registry === undefined || history.data !== undefined ? undefined : history.isError
    ? <ErrorBody title="Couldn’t load release history" onRetry={() => {
      void history.refetch();
    }} />
    : <LoadingBody label="release history" columns={3} />;
  const more = registry === undefined ? null : <MoreReleases history={history} />;

  let panel: ReactNode;
  switch (tab) {
    case 'versions': {
      const options = { releases: versionList, installed: installedPackage, recommended, actionBlocked, choose, more };
      panel = releaseState ?? (canLookUp && !canReadRegistry
        ? <div className={styles.document}>
          <EmptyBody title="Marketplace history has not been loaded" hint="Check the configured marketplace for releases published under this plugin ID." />
          <Button onClick={() => {
            setLookup(true);
          }}>Check marketplace</Button>
        </div>
        : registry !== undefined && history.data?.showFeatureChannels === true
          ? <ChannelVersions {...options} client={registry} id={id} installedChannel={installedChannel} />
          : <Versions {...options} />);
      break;
    }

    case 'changelog':
      panel = releaseState ?? (registry === undefined ? <EmptyBody title="No published changelog" /> : <Changelog releases={versionList} installed={installedPackage} more={more} onOpenLink={onOpenLink} />);
      break;
    case 'permissions':
      panel = market && recommendation.isPending ? <LoadingBody label="release declarations" columns={1} />
        : market && currentRelease === undefined ? <EmptyBody title="No release declarations available" hint="Check Versions for published packages." />
          : <Permissions installed={market ? undefined : local} release={market ? currentRelease : update} />;
      break;
    case 'reviews':
      panel = published === undefined || reviewListing === undefined ? <EmptyBody title="No marketplace reviews" /> : <Reviews plugin={reviewListing} client={published.client} />;
      break;
    case 'status':
      panel = health === undefined ? <EmptyBody title={noInstallation} hint={otherSource ?? 'Plugin health appears here after installation.'} /> : (
        <div className={styles.document}>
          <Text as="h3" variant="title">Health</Text>
          <dl className={styles.health}>
            <div><dt>State</dt><dd>{health.state.word || RUNNING}</dd></div>
            <div><dt>Service phase</dt><dd>{health.plugin.phase || 'Not reported'}</dd></div>
            <div><dt>Version</dt><dd>{health.plugin.version}</dd></div>
            <div><dt>Enabled</dt><dd>{health.plugin.enabled ? 'Yes' : 'No'}</dd></div>
          </dl>
          <Text>{health.state.sentence}</Text>
          {open === undefined ? null : <Button icon="external-link" onClick={open}>{`Open ${health.plugin.name}`}</Button>}
          {development === undefined || !health.plugin.devMode ? null : <Development client={development} id={health.id} events={events} />}
        </div>
      );
      break;
    default:
      panel = (
        <div className={styles.overview}>
          <div className={styles.about}>
            {currentRelease === undefined ? null : themePreview?.(currentRelease)}
            {entry !== undefined && registry?.themePresentation !== undefined && registry.themeImage !== undefined && currentRelease?.compatible === true &&
              isPortableTheme(currentRelease.capabilities)
              ? <ThemeRegistryGallery plugin={entry} release={currentRelease} read={registry.themePresentation} image={registry.themeImage} />
              : null}
            {market
              ? registry === undefined ? null : <PackageReadme client={registry} id={id} onOpenLink={onOpenLink} />
              : local === undefined ? null : <InstalledReadme read={local.builtin ? undefined : readInstalledReadme} id={id} revision={local.revision} linked={local.devMode} onOpenLink={onOpenLink} />}
          </div>
          <aside className={styles.overviewSide} aria-label={`${name} details`}>
            <DetailsCard plugin={plugin} release={currentRelease} update={market ? undefined : update} onOpenSettings={openSettings} />
            {market || row === undefined ? null : <ExtensionsCard id={row.id} />}
          </aside>
        </div>
      );
  }

  return (
    <section className={styles.pane} aria-label={name} tabIndex={-1} data-pl-part="detail">
      {row !== undefined && !market ? (
        <Header
          row={row}
          model={model}
          onUninstall={onUninstall}
          catalog={reviewListing}
          onVersions={registry !== undefined && recommendation.data !== undefined ? openVersions : undefined}
          onOpenPlugin={open}
          onOpenSettings={openSettings}
          onOpenLink={onOpenLink}
          releaseWorking={working}
          update={updateAction}
        />
      ) : entry === undefined ? null : (
        <MarketplaceHeader
          plugin={entry}
          version={currentRelease?.version ?? entry.latest_version}
          working={working}
          onVersions={alternatives ? openVersions : undefined}
          onOpenLink={onOpenLink}
          action={row !== undefined ? updateAction
            : recommended === undefined ? { label: 'Install', reason: recommendation.isPending ? 'Checking releases…' : 'No verified recommendation. Check Versions.' }
              : { label: `Install ${recommended.version}`, reason: actionBlocked, run: () => {
                choose(recommended, true);
              } }}
        />
      )}
      {failure !== undefined ? (
        <div className={styles.offerLane} data-pl-part="lane" role="status">
          <Text as="p" variant="title">{failure.title}</Text><Text as="p">{failure.detail}</Text>
          {failure.retry === undefined ? null : <Button size="row" onClick={failure.retry}>Retry</Button>}
          {failure.settings === undefined ? null : <Button size="row" onClick={failure.settings}>Developer settings</Button>}
        </div>
      ) : health !== undefined ? (
        <StatusLane state={health.state} working={health.op !== null || working !== undefined} update={update === undefined || actionBlocked !== undefined ? undefined : {
          label: `Marketplace release available: ${update.version} · ${channelOf(update)}`,
          show: () => {
            setTab('changelog');
          },
        }} />
      ) : (
        <div className={styles.offerLane} data-pl-part="lane" role="status">
          <Text as="p" variant="title">{working ?? (otherSource === undefined && recommendation.isPending ? 'Checking releases…' : noInstallation)}</Text>
          <Text as="p" tone="muted">{otherSource ?? (recommendation.isError ? 'Couldn’t check recommended releases.' : recommended === undefined && !recommendation.isPending ? 'No verified recommendation. Check Versions for published packages.' : 'Review published versions and declared capabilities before installing.')}</Text>
        </div>
      )}
      <Tabs id={tabId} label={`${name} sections`} tabs={sections} selected={tab} onSelect={setTab} data-pl-part="detail-tabs" />
      <div className={styles.scroll} key={tab}>
        <TabPanel id={tabId} selected={tab}>{panel}</TabPanel>
      </div>
      {choosing ? (
        <VersionChooser
          name={name} releases={versionList} installed={installedPackage} recommended={recommended} actionBlocked={actionBlocked} loading={releaseState} more={more}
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
  const { model, id, published, source } = props;
  const row = useRow(model, id ?? '');
  if (id !== null && (source === 'marketplace' ? published?.entry !== undefined : row !== undefined)) {
    return <DetailPane key={`${source}:${id}:${published?.client.registry?.id ?? ''}`} {...props} id={id} row={row} />;
  }

  return (
    <section className={styles.pane} aria-label="Plugin details" tabIndex={-1} data-pl-part="detail">
      <div className={styles.empty} data-pl-part="detail-empty">
        <EmptyBody title="Select a plugin" hint="Choose a plugin in the list to see what it does and how it is doing." />
      </div>
    </section>
  );
}
