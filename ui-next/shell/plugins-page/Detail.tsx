import { Button, EmptyBody, ErrorBody, LoadingBody, TabPanel, Tabs, Text } from '@omniviewdev/kit';
import { useId, useMemo, useState, type ReactNode } from 'react';
import type { EventSource } from '../../plugins/host/lifecycle';
import { availableRelease, channelOf, isPortableTheme, registryInstallation, otherRegistry, recommendedRelease, releaseChangeBlocked, releaseVerb, type CatalogPlugin, type RegistryClient, type Release, type Source } from './core/catalog';
import type { PluginsModel, RowView } from './core/model';
import { RUNNING, undeclaredCapabilitiesSentence } from './core/words';
import styles from './Detail.module.css';
import { DetailsCard } from './DetailsCard';
import { ExtensionsCard } from './ExtensionsCard';
import { Development, type DevelopmentClient } from './Development';
import { Header, RegistryHeader } from './Header';
import { useRow } from './hooks';
import { useOfferedRelease, useRecommendation, useReleaseHistory, type OfferedRelease } from './registry';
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
  readonly client: RegistryClient;
  /** Asks for a release of the page's plugin, or of `other`: the plugin that this one waits for. */
  readonly onChoose: (release: Release, effectiveChannel: string, keepChannel: boolean, other?: string) => void;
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
  /** An update to offer even when the page's own releases do not lead to it. */
  readonly offered?: OfferedRelease | undefined;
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

function DetailPane({ id, source, row, model, onUninstall, published, offered, themePreview, working, releaseBusy, failure, onOpenPlugin, onOpenSettings, development, readInstalledReadme, onOpenLink, events }: PaneProps) {
  const tabId = useId();
  const [tab, setTab] = useState<string>('overview');
  const [choosing, setChoosing] = useState(false);
  const [lookup, setLookup] = useState(false);
  const local = row?.plugin;
  const entry = published?.entry;
  const browse = source === 'registry';
  const registrySource = published?.client.registry;
  const archive = registryInstallation(row, registrySource);
  const installedPackage = archive?.plugin;
  // Keep the full inventory row for ID ownership checks, not as the public listing's identity.
  const health = browse ? archive : row;
  const unmatched = browse && archive === undefined ? local : undefined;
  const unconfirmed = unmatched?.revision === '';
  const conflictingRegistry = otherRegistry(row, registrySource);
  const otherSource = unmatched === undefined ? undefined : unconfirmed ? 'Wait for the host to report the installed package.'
    : conflictingRegistry !== undefined ? `This plugin is installed from ${conflictingRegistry}. Manage that installation in Installed.`
      : `${unmatched.builtin ? 'A built-in plugin' : 'A development link'} uses this ID. Manage it in Installed.`;
  const noInstallation = unconfirmed ? 'Installed package not yet confirmed' : otherSource === undefined ? 'Not installed' : 'Registry package not installed';
  const reviewListing = browse || installedPackage !== undefined ? entry : undefined;
  const reviewCount = reviewListing?.review_count ?? 0;
  const sections = useMemo(() => reviewCount > 0 ? SECTIONS.map((section) => section.id === 'reviews' ? { ...section, count: reviewCount } : section) : SECTIONS, [reviewCount]);
  const installedChannel = installedPackage?.releaseChannel ?? '';
  const canLookUp = published !== undefined && installedPackage !== undefined;
  const canReadRegistry = browse ? entry !== undefined : canLookUp && (entry !== undefined || lookup || installedChannel !== '' || offered !== undefined);
  const registry = canReadRegistry ? published?.client : undefined;
  const recommendation = useRecommendation(registry, id, installedChannel);
  const readingHistory = choosing || tab === 'versions' || tab === 'changelog';
  const history = useReleaseHistory(readingHistory ? registry : undefined, id, installedChannel);
  const offeredRead = useOfferedRelease(registry, id, offered);
  const waitsFor = health?.state.waitsFor;
  const owner = waitsFor === undefined ? undefined : model.row(waitsFor);
  const ownerRecommendation = useRecommendation(owner === undefined ? undefined : published?.client, waitsFor ?? '', owner?.plugin.releaseChannel ?? '');
  const plugin = browse ? entry : local;
  if (plugin === undefined) {
    return null;
  }

  const versionList = history.data?.versions ?? NO_RELEASES;
  const recommended = recommendedRelease(recommendation.data);
  const updates = (release: Release | null | undefined): release is Release =>
    release !== null && release !== undefined && installedPackage !== undefined && releaseVerb(installedPackage, release) === 'Update';
  const reviewed = offeredRead.data;
  const update = updates(recommended) ? recommended : updates(reviewed) && availableRelease(reviewed) ? reviewed : undefined;
  const currentRelease = browse ? (recommended ?? recommendation.data?.versions[0]) : undefined;
  const alternatives = recommendation.data !== undefined && (recommendation.data.more !== false || recommendation.data.versions.length > 1);
  const actionBlocked = releaseBusy === true ? WAIT : releaseChangeBlocked(row, registrySource);
  const active = health?.state.kind === 'running' || health?.state.kind === 'degraded';
  const open = active ? onOpenPlugin : undefined;
  const openSettings = !browse && local?.hasSettings === true && active ? onOpenSettings : undefined;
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
    label: `Update to ${update.version} from Registry`,
    reason: actionBlocked,
    run: () => {
      choose(update, true);
    },
  };

  // A plugin that needs an update says where the registry has none, so that no button is looked for. One that waits says whom for, and offers that plugin's update.
  const ownerName = owner?.plugin.name ?? waitsFor;
  const ownerPackage = registryInstallation(owner, published?.client.registry)?.plugin;
  const ownerRelease = recommendedRelease(ownerRecommendation.data);
  const ownerUpdate = ownerRelease !== undefined && ownerPackage !== undefined && releaseVerb(ownerPackage, ownerRelease) === 'Update' ? ownerRelease : undefined;
  let laneState = health?.state;
  if (laneState?.kind === 'incompatible') {
    const answered = waitsFor === undefined ? recommendation.data !== undefined && update === undefined : ownerRecommendation.data !== undefined && ownerUpdate === undefined;
    const sentence = waitsFor === undefined ? laneState.sentence : `Waits for ${ownerName ?? ''}, which needs an update.`;
    laneState = { ...laneState, sentence: answered ? `${sentence} The registry has no newer release of ${ownerName ?? 'it'} yet.` : sentence };
  }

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
          <EmptyBody title="Registry history has not been loaded" hint="Check the configured registry for releases published under this plugin ID." />
          <Button onClick={() => {
            setLookup(true);
          }}>Check registry</Button>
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
      panel = browse && recommendation.isPending ? <LoadingBody label="release declarations" columns={1} />
        : browse && currentRelease === undefined ? <EmptyBody title="No release declarations available" hint="Check Versions for published packages." />
          : <Permissions installed={browse ? undefined : local} release={browse ? currentRelease : update} />;
      break;
    case 'reviews':
      panel = published === undefined || reviewListing === undefined ? <EmptyBody title="No registry reviews" /> : <Reviews plugin={reviewListing} client={published.client} />;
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
          {health.plugin.undeclaredCapabilities.length === 0 ? null : <Text data-pl-part="undeclared-capabilities">{undeclaredCapabilitiesSentence(health.plugin.undeclaredCapabilities)}</Text>}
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
            {browse
              ? registry === undefined ? null : <PackageReadme client={registry} id={id} onOpenLink={onOpenLink} />
              : local === undefined ? null : <InstalledReadme read={local.builtin ? undefined : readInstalledReadme} id={id} revision={local.revision} linked={local.devMode} onOpenLink={onOpenLink} />}
          </div>
          <aside className={styles.overviewSide} aria-label={`${name} details`}>
            <DetailsCard plugin={plugin} release={currentRelease} update={browse ? undefined : update} onOpenSettings={openSettings} />
            {browse || row === undefined ? null : <ExtensionsCard id={row.id} />}
          </aside>
        </div>
      );
  }

  return (
    <section className={styles.pane} aria-label={name} tabIndex={-1} data-pl-part="detail">
      {row !== undefined && !browse ? (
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
        <RegistryHeader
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
      {ownerUpdate === undefined ? null : (
        <div className={styles.offerLane} data-pl-part="owner-update">
          <Button size="row" icon="download" disabledReason={releaseBusy === true ? WAIT : releaseChangeBlocked(owner, published?.client.registry)} onClick={() => {
            published?.onChoose(ownerUpdate, ownerRecommendation.data?.effectiveChannel ?? '', true, waitsFor);
          }}>{`Update ${ownerName ?? ''}`}</Button>
        </div>
      )}
      {failure !== undefined ? (
        <div className={styles.offerLane} data-pl-part="lane" role="status">
          <Text as="p" variant="title">{failure.title}</Text><Text as="p">{failure.detail}</Text>
          {failure.retry === undefined ? null : <Button size="row" onClick={failure.retry}>Retry</Button>}
          {failure.settings === undefined ? null : <Button size="row" onClick={failure.settings}>Developer settings</Button>}
        </div>
      ) : health !== undefined && laneState !== undefined ? (
        <StatusLane state={laneState} working={health.op !== null || working !== undefined} update={update === undefined || actionBlocked !== undefined ? undefined : {
          label: `Registry release available: ${update.version} · ${channelOf(update)}`,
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
  if (id !== null && (source === 'registry' ? published?.entry !== undefined : row !== undefined)) {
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
