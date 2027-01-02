import type { Lack, Unfit } from '../../plugins/loader/failure';
import { channelKept } from '../updates/types';
import { UpdatesContext } from '../updates/context';
import {
  Button,
  EmptyBody,
  ErrorBody,
  LoadingBody,
  Select,
  TabPanel,
  Tabs,
  Text,
} from '@omniviewdev/kit';
import {
  lazy,
  Suspense,
  useId,
  useMemo,
  useContext,
  useState,
  type ComponentProps,
  type ReactNode,
} from 'react';
import type { EventSource } from '../../plugins/loader/lifecycle';
import type { PluginSource } from '../../plugins/loader/pluginSource';
import type { ViewFiles } from './viewFiles';
import type { ConnectionsRead } from '../connections/types';
import { waitsSentence, waitsUnavailableSentence } from '../../plugins/loader/failure';
import {
  blockedRelease,
  availableRelease,
  channelBuilds,
  channelOf,
  isPortableTheme,
  registryInstallation,
  otherRegistry,
  unverifiedInstallation,
  recommendedRelease,
  releaseChangeBlocked,
  releaseVerb,
  type CatalogPlugin,
  type RegistryClient,
  type Release,
  type Source,
} from './core/catalog';
import type { PluginsModel, RowView } from './core/model';
import { SHARED_REGISTRY_ID } from '../registryDirectory';
import {
  RUNNING,
  undeclaredCapabilitiesSentence,
  unservedCapabilitiesSentence,
} from './core/words';
import styles from './Detail.module.css';
import { Changelog } from './Changelog';
import { DetailsCard } from './DetailsCard';
import { ExtensionsCard } from './ExtensionsCard';
import { Development, type DevelopmentClient } from './Development';
import { Header, RegistryHeader } from './Header';
import { useRow, useWaitedOn } from './hooks';
import {
  useOfferedRelease,
  useRecommendation,
  useReleaseHistory,
  type Catalog,
  type OfferedRelease,
} from './registry';
import {
  ChannelVersions,
  InstalledReadme,
  MoreReleases,
  PackageReadme,
  Permissions,
  Reviews,
  VersionChooser,
  Versions,
} from './ReleasePanels';
import type OutdatedLaneView from './OutdatedLane';
import { StatusLane } from './StatusLane';
import { ViewFilesCard } from './ViewFilesCard';
import type { ThemeRegistryGallery as GalleryView } from './ThemeRegistryGallery';

const SECTIONS = [
  { id: 'overview', label: 'Overview' },
  { id: 'versions', label: 'Versions' },
  { id: 'changelog', label: 'Changelog' },
  { id: 'permissions', label: 'Permissions' },
  { id: 'reviews', label: 'Reviews' },
  { id: 'status', label: 'Status' },
] as const;
const NO_RELEASES: readonly Release[] = [];
const WAIT = 'Wait for the current plugin activity to finish.';
// Both are chunks of their own. One that cannot be loaded leaves what the pane draws without it, and not the page's failure.
const OutdatedLane = lazy(async () =>
  import('./OutdatedLane').catch(() => ({
    default: ({ plain }: ComponentProps<typeof OutdatedLaneView>) => <>{plain}</>,
  })),
);
const ThemeRegistryGallery = lazy(async () =>
  import('./ThemeRegistryGallery')
    .then((module) => ({ default: module.ThemeRegistryGallery }))
    .catch(() => ({ default: (_: ComponentProps<typeof GalleryView>) => null })),
);

export type Published = {
  readonly entry: CatalogPlugin | undefined;
  readonly catalog: Catalog;
  readonly client: RegistryClient;
  /** Asks for a release of the page's plugin, or of `other`: the plugin that this one waits for. */
  readonly onChoose: (
    release: Release,
    effectiveChannel: string,
    keepChannel: boolean,
    other?: string,
  ) => void;
};

export type ReleaseFailure = {
  readonly title: string;
  readonly detail: string;
  readonly retry?: (() => void) | undefined;
  readonly settings?: (() => void) | undefined;
};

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
  /** The release work under way on the plugin that this one waits for. */
  readonly ownerWorking?: string | undefined;
  readonly releaseBusy?: boolean | undefined;
  readonly failure?: ReleaseFailure | undefined;
  /** The registry that the installed package came from is not configured any more. */
  readonly registryMissing?: boolean | undefined;
  readonly onOpenPlugin?: (() => void) | undefined;
  readonly onOpenSettings?: (() => void) | undefined;
  readonly development?: DevelopmentClient | undefined;
  readonly viewFiles?: (() => ViewFiles) | undefined;
  /** The window's plugins: the pages each draws. */
  readonly plugins?: PluginSource | undefined;
  /** The window's connections, asked for the types that the view files of a plugin in development name. */
  readonly connections?: ConnectionsRead | undefined;
  readonly readInstalledReadme?: ((id: string, revision: string) => Promise<string>) | undefined;
  readonly onOpenLink?: ((url: string) => void) | undefined;
  readonly events?: EventSource | undefined;
  /** What the person has of a plugin that is shared with them. */
  readonly sharedNotice?: ReactNode;
};

type PaneProps = DetailProps & { readonly id: string; readonly row: RowView | undefined };

function DetailPane({
  id,
  source,
  row,
  model,
  onUninstall,
  published,
  registryMissing,
  offered,
  themePreview,
  working,
  ownerWorking,
  releaseBusy,
  failure,
  onOpenPlugin,
  onOpenSettings,
  development,
  viewFiles,
  plugins,
  connections,
  readInstalledReadme,
  onOpenLink,
  events,
  sharedNotice,
}: PaneProps) {
  const tabId = useId();
  const [tab, setTab] = useState<string>('overview');
  const appUpdates = useContext(UpdatesContext)?.updates;
  const [choosing, setChoosing] = useState(false);
  const [lookup, setLookup] = useState(false);
  const [pickedChannel, setPickedChannel] = useState('');
  const local = row?.plugin;
  const entry = published?.entry;
  const browse = source === 'registry';
  const registrySource = published?.client.registry;
  const archive = registryInstallation(row, registrySource);
  const installedPackage = archive?.plugin;
  const unverified = unverifiedInstallation(archive);
  // Keep the full inventory row for ID ownership checks, not as the public listing's identity: a package that no receipt ties to the listing lends it no state.
  const health = !browse ? row : unverified === undefined ? archive : undefined;
  const unmatched = browse && archive === undefined ? local : undefined;
  const unconfirmed = unmatched?.revision === '';
  const conflictingRegistry = otherRegistry(row, registrySource);
  const otherSource =
    unmatched === undefined
      ? undefined
      : unconfirmed
        ? 'Wait for the host to report the installed package.'
        : conflictingRegistry !== undefined
          ? `This plugin is installed from ${conflictingRegistry}. Manage that installation in Installed.`
          : `${unmatched.builtin ? 'A built-in plugin' : 'A development link'} uses this ID. Manage it in Installed.`;
  const noInstallation = unconfirmed
    ? 'Installed package not yet confirmed'
    : otherSource !== undefined
      ? 'Registry package not installed'
      : (unverified ?? 'Not installed');
  // A listing speaks of what its registry publishes. An installed package is that only where the host verified the registry's signature on it: a file from disk may name any ID.
  const reviewListing =
    browse || installedPackage?.archiveProvenance?.kind === 'registry' ? entry : undefined;
  const reviewCount = reviewListing?.review_count ?? 0;
  const shared = registrySource?.id === SHARED_REGISTRY_ID;
  const sections = useMemo(
    () =>
      shared
        ? SECTIONS.filter(({ id }) => id !== 'reviews')
        : reviewCount > 0
          ? SECTIONS.map((section) =>
              section.id === 'reviews' ? { ...section, count: reviewCount } : section,
            )
          : SECTIONS,
    [reviewCount, shared],
  );
  const installedChannel = installedPackage?.releaseChannel ?? '';
  const canLookUp = published !== undefined && installedPackage !== undefined;
  const canReadRegistry = browse
    ? entry !== undefined
    : canLookUp &&
      (entry !== undefined || lookup || installedChannel !== '' || offered !== undefined);
  const registry = canReadRegistry ? published?.client : undefined;
  // A plugin with no stable release is asked for by channel, always: the one chosen here, else the one it is pinned to.
  const builds = channelBuilds(browse ? entry : undefined);
  const build =
    builds.find((item) => item.channel === pickedChannel) ??
    builds.find((item) => item.channel === installedChannel) ??
    builds[0];
  const channel = build?.channel;
  const recommendation = useRecommendation(registry, id, installedChannel, channel);
  const readingHistory = choosing || tab === 'versions' || tab === 'changelog';
  const history = useReleaseHistory(
    readingHistory ? registry : undefined,
    id,
    installedChannel,
    channel,
  );
  const offeredRead = useOfferedRelease(registry, id, offered);
  const waitsFor = health?.state.waitsFor;
  const owner = useWaitedOn(model, waitsFor);
  const plugin = browse ? entry : local;
  if (plugin === undefined) {
    return null;
  }

  const versionList = history.data?.versions ?? NO_RELEASES;
  const recommended = recommendedRelease(recommendation.data, channel);
  const updates = (release: Release | null | undefined): release is Release =>
    release !== null &&
    release !== undefined &&
    installedPackage !== undefined &&
    releaseVerb(installedPackage, release) === 'Update';
  const reviewed = offeredRead.data;
  const update = updates(recommended)
    ? recommended
    : updates(reviewed) && availableRelease(reviewed)
      ? reviewed
      : undefined;
  const currentRelease = browse ? (recommended ?? recommendation.data?.versions[0]) : undefined;
  const testNotes = (browse ? currentRelease : update)?.test_notes;
  // Why the newest release cannot be installed here, where no release is offered: which version it needs.
  const blocked =
    recommended !== undefined || currentRelease === undefined
      ? undefined
      : (currentRelease.no_version_yet ?? blockedRelease(currentRelease));
  const alternatives =
    recommendation.data !== undefined &&
    (recommendation.data.more !== false || recommendation.data.versions.length > 1);
  // A list to choose from is offered where a release on it can be installed, or there are releases still to load.
  const choosable =
    recommendation.data !== undefined &&
    (recommendation.data.more === true || recommendation.data.versions.some(availableRelease));
  const actionBlocked = releaseBusy === true ? WAIT : releaseChangeBlocked(row, registrySource);
  const active = health?.state.kind === 'running' || health?.state.kind === 'degraded';
  const open = active ? onOpenPlugin : undefined;
  const openSettings =
    !browse && local?.hasSettings === true && active ? onOpenSettings : undefined;
  const name = plugin.name || plugin.id;
  const openVersions = () => {
    setChoosing(true);
  };

  // Taking the build of a channel is a choice of that channel, unless the plugin is pinned to it already.
  const keepsChannel = channel === undefined || channel === installedChannel;
  const choose = (release: Release, keepChannel = false) => {
    const effective = history.data?.effectiveChannel ?? recommendation.data?.effectiveChannel;
    if (effective !== undefined && actionBlocked === undefined) {
      published?.onChoose(release, effective, keepChannel);
    }
  };

  const following = installedChannel || (recommendation.data?.effectiveChannel ?? '');
  // From the list of versions: an update to stable keeps the channel, as the button in the header does. Any other release is a choice of its channel.
  const pick = (release: Release) => {
    choose(
      release,
      releaseVerb(installedPackage, release) === 'Update' &&
        channelKept(following, channelOf(release)) !== '',
    );
  };

  const updateAction =
    update === undefined
      ? undefined
      : {
          label: shared
            ? `Update to ${update.version}`
            : !keepsChannel && installedChannel !== ''
              ? `Switch to ${update.version}`
              : `Update to ${update.version} from Registry`,
          reason: actionBlocked,
          run: () => {
            choose(update, keepsChannel);
          },
        };

  // Said whatever the plugin is doing, so switching it off or on moves nothing under the lane.
  const notes =
    update === undefined
      ? undefined
      : {
          label: shared
            ? `New build shared with you: ${update.version}`
            : `Registry release available: ${update.version} · ${channelOf(update)}`,
          show: () => {
            setTab('changelog');
          },
        };
  const failed =
    failure === undefined ? undefined : (
      <div className={styles.offerLane} data-pl-part="lane" role="status">
        <Text as="p" variant="title">
          {failure.title}
        </Text>
        <Text as="p">{failure.detail}</Text>
        {failure.retry === undefined ? null : (
          <Button size="row" onClick={failure.retry}>
            Retry
          </Button>
        )}
        {failure.settings === undefined ? null : (
          <Button size="row" onClick={failure.settings}>
            Developer settings
          </Button>
        )}
      </div>
    );
  // A plugin that waits names the other, also before the lane's own chunk is there and without it.
  const waitsOn = waitsFor === undefined ? undefined : (owner?.plugin.name ?? waitsFor);
  const state =
    health === undefined || waitsOn === undefined
      ? health?.state
      : {
          ...health.state,
          title: `${health.plugin.name} waits for ${waitsOn}`,
          sentence:
            owner === undefined
              ? waitsUnavailableSentence(waitsOn)
              : waitsSentence(waitsOn, health.state.needsOmniview, health.state.ownerLacks),
        };
  // A refused plugin's ways on stand in its lane. Without a release to choose, neither the advice nor the button names one.
  const fit = state?.fit;
  const refusedByFit = state?.kind === 'incompatible' && waitsFor === undefined;
  const noVersions =
    refusedByFit &&
    fit !== undefined &&
    versionList.length === 0 &&
    (published === undefined ||
      (published.catalog.fetchedAt > 0 && !published.catalog.entries.has(id)));
  const toApp = appUpdates !== undefined && (state?.needsOmniview === true || fit === 'missing');
  const fitActions =
    !refusedByFit || (!toApp && noVersions) ? undefined : (
      <div className={styles.fitActions} data-pl-part="fit-actions">
        {toApp ? (
          <Button
            size="row"
            variant="primary"
            onClick={() => {
              appUpdates.request({ check: true });
            }}
          >
            Update Omniview
          </Button>
        ) : null}
        {noVersions || tab === 'versions' ? null : (
          <Button size="row" onClick={openVersions}>
            Choose version
          </Button>
        )}
      </div>
    );
  const lane =
    health !== undefined && state !== undefined ? (
      <StatusLane
        state={state}
        working={health.op !== null || working !== undefined}
        update={notes}
        actions={fitActions}
      />
    ) : (
      <div className={styles.offerLane} data-pl-part="lane" role="status">
        <Text as="p" variant="title">
          {working ??
            (otherSource === undefined && unverified === undefined && recommendation.isPending
              ? 'Checking releases…'
              : ((unconfirmed ? undefined : blocked) ?? noInstallation))}
        </Text>
        <Text as="p" tone="muted">
          {otherSource ?? (recommendation.isError ? 'Couldn’t check recommended releases.' : null)}
        </Text>
      </div>
    );
  // A shared listing says what the person has of it, in place of "Not installed".
  const idle =
    health === undefined &&
    failed === undefined &&
    working === undefined &&
    otherSource === undefined &&
    unverified === undefined &&
    blocked === undefined &&
    !recommendation.isError;
  const releaseState =
    registry === undefined || history.data !== undefined ? undefined : history.isError ? (
      <ErrorBody
        title="Couldn’t load release history"
        onRetry={() => {
          void history.refetch();
        }}
      />
    ) : (
      <LoadingBody label="release history" columns={3} />
    );
  const more = registry === undefined ? null : <MoreReleases history={history} />;

  let panel: ReactNode;
  switch (tab) {
    case 'versions': {
      const options = {
        releases: versionList,
        installed: installedPackage,
        recommended,
        actionBlocked,
        choose: pick,
        following,
        leave: choose,
        more,
      };
      panel =
        releaseState ??
        (canLookUp && !canReadRegistry ? (
          <div className={styles.document}>
            <EmptyBody
              title="Registry history has not been loaded"
              hint="Check the configured registry for releases published under this plugin ID."
            />
            <Button
              onClick={() => {
                setLookup(true);
              }}
            >
              Check registry
            </Button>
          </div>
        ) : registry !== undefined &&
          history.data?.showFeatureChannels === true &&
          channel === undefined ? (
          <ChannelVersions
            {...options}
            client={registry}
            id={id}
            installedChannel={installedChannel}
          />
        ) : (
          <Versions {...options} />
        ));
      break;
    }

    case 'changelog':
      panel =
        releaseState ??
        (registry === undefined ? (
          <EmptyBody title="No published changelog" />
        ) : (
          <Changelog
            releases={versionList}
            installed={installedPackage}
            more={more}
            onOpenLink={onOpenLink}
          />
        ));
      break;
    case 'permissions':
      panel =
        browse && recommendation.isPending ? (
          <LoadingBody label="release declarations" columns={1} />
        ) : browse && currentRelease === undefined ? (
          <EmptyBody
            title="No release declarations available"
            hint="Check Versions for published packages."
          />
        ) : (
          <Permissions
            installed={browse ? undefined : local}
            release={browse ? currentRelease : update}
          />
        );
      break;
    case 'reviews':
      panel =
        published === undefined || reviewListing === undefined ? (
          <EmptyBody
            title={
              entry !== undefined && unverified !== undefined
                ? 'Reviews of the published plugin are in Registry.'
                : 'No registry reviews'
            }
          />
        ) : (
          <Reviews plugin={reviewListing} client={published.client} />
        );
      break;
    case 'status':
      panel =
        health === undefined ? (
          <EmptyBody
            title={noInstallation}
            hint={
              otherSource ??
              (unverified === undefined
                ? 'Plugin health appears here after installation.'
                : 'Its health is in Installed.')
            }
          />
        ) : (
          <div className={styles.document}>
            <Text as="h3" variant="title">
              Health
            </Text>
            <dl className={styles.health}>
              <div>
                <dt>State</dt>
                <dd>{health.state.word || RUNNING}</dd>
              </div>
              <div>
                <dt>Service phase</dt>
                <dd>{health.plugin.phase || 'Not reported'}</dd>
              </div>
              <div>
                <dt>Version</dt>
                <dd>{health.plugin.version}</dd>
              </div>
              <div>
                <dt>Enabled</dt>
                <dd>{health.plugin.enabled ? 'Yes' : 'No'}</dd>
              </div>
            </dl>
            {state?.sentence === '' ? null : <Text>{state?.sentence}</Text>}
            {health.plugin.incompatible?.unfit === undefined ||
            health.plugin.incompatible.unfit.lacks.length === 0 ? null : (
              <Lacks unfit={health.plugin.incompatible.unfit} />
            )}
            {health.plugin.undeclaredCapabilities.length === 0 ? null : (
              <Text data-pl-part="undeclared-capabilities">
                {undeclaredCapabilitiesSentence(health.plugin.undeclaredCapabilities)}
              </Text>
            )}
            {health.plugin.unservedCapabilities.length === 0 ? null : (
              <Text data-pl-part="unserved-capabilities">
                {unservedCapabilitiesSentence(health.plugin.unservedCapabilities)}
              </Text>
            )}
            {development === undefined || !health.plugin.devMode ? null : (
              <Development client={development} id={health.id} events={events} />
            )}
          </div>
        );
      break;
    default:
      panel = (
        <div className={styles.overview}>
          <div className={styles.about}>
            {testNotes === undefined || testNotes === '' ? null : (
              <section
                className={styles.testNotes}
                aria-label="What to test"
                data-pl-part="test-notes"
              >
                <Text
                  as="h3"
                  variant="title"
                >{`What to test in ${(browse ? currentRelease : update)?.version}`}</Text>
                <p>{testNotes}</p>
              </section>
            )}
            {currentRelease === undefined ? null : themePreview?.(currentRelease)}
            {entry !== undefined &&
            registry?.themePresentation !== undefined &&
            registry.themeImage !== undefined &&
            currentRelease?.compatible === true &&
            isPortableTheme(currentRelease.capabilities) ? (
              <Suspense fallback={null}>
                <ThemeRegistryGallery
                  plugin={entry}
                  release={currentRelease}
                  read={registry.themePresentation}
                  image={registry.themeImage}
                />
              </Suspense>
            ) : null}
            {browse ? (
              registry === undefined ? null : (
                <PackageReadme client={registry} id={id} onOpenLink={onOpenLink} />
              )
            ) : local === undefined ? null : (
              <InstalledReadme
                read={local.builtin ? undefined : readInstalledReadme}
                id={id}
                revision={local.revision}
                linked={local.devMode}
                onOpenLink={onOpenLink}
              />
            )}
          </div>
          <aside className={styles.overviewSide} aria-label={`${name} details`}>
            <DetailsCard
              plugin={plugin}
              release={currentRelease}
              update={browse ? undefined : update}
              onOpenSettings={openSettings}
            />
            {browse ||
            row === undefined ||
            viewFiles === undefined ||
            plugins === undefined ? null : (
              <ViewFilesCard
                files={viewFiles}
                plugins={plugins}
                connections={connections}
                id={row.id}
              />
            )}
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
          onVersions={
            registry !== undefined && recommendation.data !== undefined ? openVersions : undefined
          }
          onOpenPlugin={open}
          onOpenSettings={openSettings}
          onOpenLink={onOpenLink}
          releaseWorking={working}
          update={updateAction}
        />
      ) : entry === undefined ? null : (
        <RegistryHeader
          plugin={entry}
          version={currentRelease?.version ?? build?.version ?? entry.latest_version}
          channel={channel}
          working={working}
          onVersions={alternatives ? openVersions : undefined}
          onOpenLink={onOpenLink}
          // A release of an older plugin format leaves nothing to press: every release before it is older still.
          action={
            row !== undefined
              ? updateAction
              : recommended === undefined && currentRelease?.no_version_yet !== undefined
                ? undefined
                : recommended !== undefined
                  ? {
                      label: `Install ${recommended.version}`,
                      reason: actionBlocked,
                      run: () => {
                        choose(recommended, keepsChannel);
                      },
                    }
                  : choosable
                    ? { label: 'Choose version', run: openVersions }
                    : {
                        label: 'Install',
                        reason: recommendation.isPending
                          ? 'Checking releases…'
                          : (blocked ??
                            (recommendation.isError
                              ? 'Couldn’t check recommended releases.'
                              : 'No package is published.')),
                      }
          }
        />
      )}
      {sharedNotice !== undefined && idle ? null : health === undefined ||
        state?.kind !== 'incompatible' ||
        state.needsOmniview === true ||
        noVersions ? (
        (failed ?? lane)
      ) : (
        <Suspense fallback={failed ?? lane}>
          <OutdatedLane
            health={health}
            state={state}
            model={model}
            published={published}
            registryMissing={registryMissing === true}
            update={update}
            recommendation={recommendation}
            working={working}
            ownerWorking={ownerWorking}
            releaseBusy={releaseBusy === true ? WAIT : undefined}
            failure={failed}
            notes={notes}
            plain={failed ?? lane}
            actions={fitActions}
          />
        </Suspense>
      )}
      {sharedNotice}
      {channel === undefined || builds.length < 2 ? null : (
        <div className={styles.channelChoice}>
          <Text>Channel</Text>
          <Select
            label="Channel"
            options={builds.map((item) => ({ value: item.channel, label: item.channel }))}
            value={channel}
            onValueChange={setPickedChannel}
          />
        </div>
      )}
      <Tabs
        id={tabId}
        label={`${name} sections`}
        tabs={sections}
        selected={tab}
        onSelect={setTab}
        data-pl-part="detail-tabs"
      />
      <div className={styles.scroll} key={tab}>
        <TabPanel id={tabId} selected={tab}>
          {panel}
        </TabPanel>
      </div>
      {choosing ? (
        <VersionChooser
          name={name}
          releases={versionList}
          installed={installedPackage}
          recommended={recommended}
          actionBlocked={actionBlocked}
          loading={releaseState}
          more={more}
          close={() => {
            setChoosing(false);
          }}
          choose={(release) => {
            setChoosing(false);
            pick(release);
          }}
        />
      ) : null}
    </section>
  );
}

const lackLine = ({ surface, item, needs, has }: Lack): string =>
  // A manifest's key is in the file: it is this Omniview that does not know it.
  surface === 'plugin.yaml' && item !== undefined
    ? `"${item.replace(/^key:/, '')}" in plugin.yaml: not known here`
    : `${item === undefined ? surface : `${item} in ${surface}`}: ${needs === undefined ? 'not here' : `needs ${String(needs)}, has ${String(has ?? 0)}`}`;

/** What this Omniview lacks of what the plugin uses, in the technical names: the Status tab only. */
function Lacks({ unfit }: { readonly unfit: Unfit }) {
  const [copied, setCopied] = useState('Copy');
  const lines = unfit.lacks.map(lackLine);
  if (unfit.more > 0) {
    lines.push(`${String(unfit.more)} more`);
  }

  return (
    <div data-pl-part="lacks">
      <Text as="h3" variant="title">
        Does not fit
      </Text>
      <ul>
        {lines.map((line) => (
          <li key={line}>{line}</li>
        ))}
      </ul>
      <Button
        size="row"
        onClick={() => {
          navigator.clipboard.writeText(lines.join('\n')).then(
            () => {
              setCopied('Copied');
            },
            () => {
              setCopied('Could not copy');
            },
          );
        }}
      >
        {copied}
      </Button>
    </div>
  );
}

export function Detail(props: DetailProps) {
  const { model, id, published, source } = props;
  const row = useRow(model, id ?? '');
  if (id !== null && (source === 'registry' ? published?.entry !== undefined : row !== undefined)) {
    return (
      <DetailPane
        key={`${source}:${id}:${published?.client.registry?.id ?? ''}`}
        {...props}
        id={id}
        row={row}
      />
    );
  }

  return (
    <section
      className={styles.pane}
      aria-label="Plugin details"
      tabIndex={-1}
      data-pl-part="detail"
    >
      <div className={styles.empty} data-pl-part="detail-empty">
        <EmptyBody
          title="Select a plugin"
          hint="Choose a plugin in the list to see what it does and how it is doing."
        />
      </div>
    </section>
  );
}
