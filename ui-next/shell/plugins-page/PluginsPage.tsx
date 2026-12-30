import { Text } from '@omniviewdev/kit';
import { parseAppError, type AppError } from '@omniviewdev/runtime/ui/v2';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { TabRoute, TabsStore } from '../core/tabs';
import { usePageLocation } from '../tabs/drawn';
import { usePageMemory } from '../pageMemory';
import type { EventSource } from '../../plugins/loader/lifecycle';
import type { ViewFiles } from './viewFiles';
import { type HostPageDefinition, type HostPageProps } from '../hostPages';
import { HOST_PLUGIN } from '../hostPages';
import { openExternal } from '../openExternal';
import { useNotices } from '../notices/context';
import {
  DEFAULT_REGISTRY_ID,
  REGISTRIES_CHANGED,
  REGISTRY_SETTINGS_CATEGORY,
  REGISTRY_SETTINGS_TARGET,
  SHARED_REGISTRY_ID,
  useRegistryDirectory,
  type ConfiguredRegistry,
  type RegistryDirectory,
} from '../registryDirectory';
import { onHostCategories } from '../settings/changes';
import { channelKept } from '../updates/types';
import { StaysOnChannel } from './ReleasePanels';
import { pluginTarget } from '../settings/model/target';
import { capabilityList } from './capabilityWords';
import {
  availableRelease,
  channelOf,
  isPortableTheme,
  releaseChangeBlocked,
  releaseVerb,
  type RegistryClient,
  type RegistryRef,
  type Release,
  type ReleaseVerb,
  type Source,
} from './core/catalog';
import { createPluginsModel, type PluginActions } from './core/model';
import type { InventoryEntry, LocalPluginPreview } from './core/types';
import { Detail, type ReleaseFailure } from './Detail';
import { releaseRefusal } from './releaseRefusals';
import type { OfferedRelease } from './registry';
import type { DevelopmentClient } from './Development';
import { reportFailure } from './failureReport';
import { useList, useRow } from './hooks';
import type { KeptFilesProps, KeptSource } from './KeptFiles';
import type { UninstallConfirmProps } from './UninstallConfirm';
import { List } from './List';
import { NotLoaded } from './NotLoaded';
import { useRegistryCatalog } from './registry';
import { SharedAccount, useSharedSignIn } from './SharedAccount';
import { SharedNotice } from './SharedNotice';
import { useSharedCatalog, type SharedSource } from './sharedRegistry';
import styles from './PluginsPage.module.css';
import { ThemeRegistryPreview } from './ThemeRegistryPreview';
import { addListener } from '../../listen';
import { Question } from '../Question';

// Read when a person first asks to uninstall.
const UninstallConfirm = lazy(async () =>
  import('./UninstallConfirm').catch(() => ({
    default: ({ onCancel }: UninstallConfirmProps) => <NotLoaded then={onCancel} />,
  })),
);

// What recoveries of interrupted installations kept, read with the page and drawn where there is any.
const KeptFiles = lazy(async () =>
  import('./KeptFiles').catch(() => ({ default: (_: KeptFilesProps) => <NotLoaded /> })),
);

// The installed inventory and its lifecycle actions remain the host's. The catalog augments it without taking ownership of installed state.

/** The id of the page in a route: `{ plugin: 'host', contribution: 'plugins' }`. */
export const PLUGINS_PAGE = 'plugins';

const THEMES_CAPABILITY = 'themes';

export function openThemeRegistry(tabs: TabsStore) {
  return tabs.open(
    { route: { ...PLUGINS_ROUTE, params: { capability: THEMES_CAPABILITY } } },
    { how: 'smart', source: 'settings' },
  );
}

/** What the page reads of the host and asks of it. The real ones are `host.ts`; a test or a probe gives others. */
export type PluginsPageDeps = {
  /** The host's inventory (`PluginManager.ListPlugins`). */
  readonly read: () => Promise<readonly InventoryEntry[]>;
  readonly actions: PluginActions;
  readonly registry: RegistryClient;
  readonly registries?:
    | {
        readonly list: () => Promise<RegistryDirectory>;
        readonly client: (registry: ConfiguredRegistry) => RegistryClient;
      }
    | undefined;
  /** The plugins shared with the person, and their sign-in. */
  readonly shared?: SharedSource | undefined;
  readonly readInstalledReadme?: ((id: string, revision: string) => Promise<string>) | undefined;
  /** The routes of the tabs that are open in the other windows. Absent: the app's windows are asked, where this is one of them. */
  readonly elsewhere?: (() => Promise<readonly TabRoute[]>) | undefined;
  /** What the end of a plugin ends beside its actions, in the host's words: its terminals and port forwards. */
  readonly ends?: ((id: string) => Promise<string>) | undefined;
  readonly local?:
    | {
        /** The host shows its own file dialog, asks in its own consent window and installs: the page names no file. */
        readonly installFile: () => Promise<{
          readonly id: string;
          readonly name: string;
          readonly version: string;
        } | null>;
        readonly pickFolder: () => Promise<LocalPluginPreview | null>;
        readonly linkFolder: (token: string) => Promise<void>;
      }
    | undefined;
  readonly development?: DevelopmentClient | undefined;
  /** The window's holder of the plugins' view files, asked when a plugin is shown: what of them was refused. */
  readonly viewFiles?: (() => ViewFiles) | undefined;
  /** What recoveries of interrupted installations kept (`PluginManager.ListKeptPluginFiles`), and the deletion of one plugin's. */
  readonly kept?: KeptSource | undefined;
  /** The runtime's `Events`. */
  readonly events: EventSource;
  /** The inventory the window already holds, so the first frame has the list. */
  readonly seed?:
    | ((queryClient: ReturnType<typeof useQueryClient>) => readonly InventoryEntry[] | undefined)
    | undefined;
};

type ReleaseChange = {
  readonly id: string;
  readonly name: string;
  readonly release: Release;
  readonly verb: ReleaseVerb;
  readonly from: string | undefined;
  readonly listing: string;
  readonly registry: RegistryRef | undefined;
  readonly fromChannel: string | undefined;
  readonly fromRevision: string | undefined;
  readonly explicitChannel: boolean;
  readonly followChannel: string | undefined;
  /** A first install of a plugin with no stable release. */
  readonly candidate: boolean;
  /** The feature channel that an installed plugin followed and leaves with this release, or "". */
  readonly leaves: string;
  /** The feature channel that the plugin keeps with this stable release, or "". */
  readonly kept: string;
};

/** What a release that is chosen with its channel does to the channel of the plugin. */
function pinWords({ name, release, fromChannel, leaves }: ReleaseChange): string {
  const channel = channelOf(release);
  if (leaves !== '') {
    return `${name} leaves ${leaves} for ${channel} ${release.version}. Later builds of ${leaves} will not be offered.`;
  }

  return fromChannel === channel
    ? `This plugin stays pinned to ${channel}.`
    : `This plugin will be pinned to ${channel}${fromChannel ? '' : ' instead of following the host channel'}.`;
}

/** The title and the button of the question. Nobody leaves a channel by the words of an ordinary update. */
function askWords({ name, release, verb, leaves }: ReleaseChange) {
  if (leaves === '') {
    return { title: `${verb} ${name} ${release.version}?`, confirmLabel: verb };
  }

  return {
    title: `Leave ${leaves}?`,
    confirmLabel:
      verb === 'Update' || verb === 'Downgrade'
        ? `Leave and ${verb.toLowerCase()}`
        : `Leave ${leaves}`,
  };
}

const RELEASE_WORK: Readonly<Record<ReleaseVerb, string>> = {
  Install: 'Installing…',
  Update: 'Updating…',
  Downgrade: 'Downgrading…',
  Reinstall: 'Reinstalling…',
  'Switch channel': 'Switching channel…',
};

// An automatic update that would add plugin code to a data-only plugin waits for a person.
const HELD_BACK_UPDATE: ReleaseFailure = {
  title: 'Automatic update held back',
  detail: 'Update held back: the new release adds plugin code. Choose it to review.',
};

// Show the SDK's line and key path, never arbitrary host or plugin diagnostics.
function manifestRefusal(problem: AppError, installed: boolean): ReleaseFailure | undefined {
  const kept = installed ? 'The installed version was kept.' : 'Nothing was installed.';
  // A package of an older plugin format says so in the host's words; the line that refused it stays in the host's log.
  const older = problem.code === 'PLUGIN_BUILT_FOR_OLDER_OMNIVIEW';
  if (
    problem.type !== 'omniview:validation' ||
    (!older && problem.code !== 'INVALID_PLUGIN_MANIFEST')
  ) {
    return undefined;
  }

  if (older) {
    return { title: problem.title, detail: kept };
  }

  const location = /plugin\.yaml: (line \d+): .* \(at ([\w.$[\]…\\-]+)\)$/u.exec(problem.detail);
  const where = location === null ? '' : `plugin.yaml: ${location[1]} (at ${location[2]}). `;
  return {
    title: 'The plugin’s manifest is not valid for this version of Omniview',
    detail: where + kept,
  };
}

type ReleaseResult = {
  readonly change: ReleaseChange;
  readonly failure: ReleaseFailure;
  readonly retryable: boolean;
  readonly settings: boolean;
};
type ReleaseSnapshot = {
  readonly running: ReleaseChange | null;
  readonly failed: ReleaseResult | null;
};

function releaseOperations(client: RegistryClient) {
  let state: ReleaseSnapshot = { running: null, failed: null };
  const subscribers = new Set<() => void>();
  const publish = (next: ReleaseSnapshot) => {
    state = next;
    for (const notify of subscribers) {
      notify();
    }
  };

  return {
    getSnapshot: () => state,
    subscribe: (listener: () => void) => addListener(subscribers, listener),
    clearFailure: () => {
      if (state.failed !== null) {
        publish({ running: state.running, failed: null });
      }
    },
    start: (change: ReleaseChange) => {
      if (state.running !== null) {
        return;
      }

      publish({ running: change, failed: null });
      const previous =
        change.from === undefined
          ? undefined
          : {
              version: change.from,
              channel: change.fromChannel ?? '',
              revision: change.fromRevision ?? '',
            };
      void client.install(change.id, change.release, change.explicitChannel, previous).then(
        () => {
          publish({ running: null, failed: null });
        },
        (error: unknown) => {
          const problem = parseAppError(error);
          if (problem.code === 'DECLINED') {
            publish({ running: null, failed: null });
            return;
          }

          const { type } = problem;
          const refusal =
            manifestRefusal(problem, change.from !== undefined) ?? releaseRefusal(problem);
          const failure = refusal ?? {
            title: `${change.verb} failed`,
            detail:
              'The host couldn’t complete the release change. Check the current version before trying again.',
          };
          publish({
            running: null,
            failed: {
              change,
              failure,
              settings: type === 'omniview:settings/invalid-config',
              retryable: refusal === undefined || problem.status === 502,
            },
          });
        },
      );
    },
  };
}

function PluginsPageView({
  tabs,
  tabId,
  plugins,
  onRetry,
  openPlugin,
  canOpenPlugin,
  openSettings,
  connections,
  deps,
  operations,
}: HostPageProps & {
  readonly deps: PluginsPageDeps;
  readonly operations: ReturnType<typeof releaseOperations>;
}) {
  const queryClient = useQueryClient();
  const { store } = useNotices();
  const memory = usePageMemory(tabs, tabId);
  const [model] = useState(() =>
    createPluginsModel({
      read: deps.read,
      seed: deps.seed === undefined ? undefined : () => deps.seed?.(queryClient),
      entries: plugins,
      events: deps.events,
      actions: deps.actions,
      retry: onRetry,
      fail: (failure) => {
        reportFailure(store, failure);
      },
      memory,
    }),
  );
  useEffect(() => model.attach(), [model]);
  // The window's Retry is a new function whenever the window's list of plugins changes: the model is made once, and is handed the one that is current.
  useEffect(() => {
    model.setRetry(onRetry);
  }, [model, onRetry]);

  const { selected, status } = useList(model);
  const route = usePageLocation(tabs, tabId)?.route;
  const themesOnly = route?.kind === undefined && route?.params.capability === THEMES_CAPABILITY;
  const params = route?.kind === undefined ? route?.params : undefined;
  // A route may ask for what there is to get (the empty window's "Browse plugins"): the page shows Registry, and the route is used up.
  const browse = params?.source === 'registry';
  const [unfilteredSource, setSource] = useState<Source>('installed');
  // Taken as the route says it, by a page that is new and by one that is open already.
  const [browsing, setBrowsing] = useState(false);
  if (browse !== browsing) {
    setBrowsing(browse);
    if (browse) {
      setSource('registry');
    }
  }

  const source = themesOnly ? 'registry' : unfilteredSource;
  useEffect(() => {
    if (browse) {
      tabs.replace(tabId, PLUGINS_ROUTE);
    }
  }, [browse, tabs, tabId]);
  // A route may name an installed plugin (a review of its update): it is chosen in Installed, on its Overview, once the list is read. An id the list does not hold leaves the choice as it was.
  const named = params?.plugin;
  const wanted = typeof named === 'string' ? named : undefined;
  const found =
    wanted !== undefined && status !== 'loading' && model.row(wanted) !== undefined
      ? wanted
      : undefined;
  // Each time a route names a plugin, its pane is made again (the count is its key), which puts it on its Overview.
  const [revealed, setRevealed] = useState<{
    readonly id: string | undefined;
    readonly count: number;
  }>({ id: undefined, count: 0 });
  // The release a review asked for. It outlives the route, which is used up.
  const [offered, setOffered] = useState<(OfferedRelease & { readonly id: string }) | undefined>(
    undefined,
  );
  if (found !== revealed.id) {
    setRevealed({ id: found, count: revealed.count + (found === undefined ? 0 : 1) });
    if (found !== undefined) {
      const version = params?.version;
      const channel = params?.channel;
      setOffered(
        typeof version === 'string' && typeof channel === 'string'
          ? { id: found, version, channel: channel || 'stable' }
          : undefined,
      );
      setSource('installed');
    }
  }

  // The choice is the model's and the route is the tab's: both are told once the page is drawn. The route is used up, so that naming the same plugin again is heard.
  useEffect(() => {
    if (wanted !== undefined && status !== 'loading') {
      model.select(wanted);
      tabs.replace(tabId, PLUGINS_ROUTE);
    }
  }, [wanted, status, model, tabs, tabId]);
  const directory = useRegistryDirectory(deps.registries?.list);
  const registries = directory.data?.registries;
  const [registryChoice, setRegistryChoice] = useState(DEFAULT_REGISTRY_ID);
  const browseRegistry = registries?.find((item) => item.id === registryChoice) ?? registries?.[0];
  const receipt = useRow(model, source === 'installed' ? (selected ?? '') : '')?.plugin
    .archiveProvenance;
  const installedRegistry =
    receipt?.kind !== 'registry'
      ? registries?.[0]
      : registries?.find(
          (item) => item.id === receipt.registryID && item.url === receipt.registryURL,
        );
  const sharedState = directory.data?.shared;
  const sharedRegistry = sharedState?.registry ?? undefined;
  const sharedClient = useMemo(
    () => (sharedRegistry === undefined ? undefined : deps.shared?.client(sharedRegistry)),
    [deps.shared, sharedRegistry],
  );
  const fromShared =
    source === 'installed' &&
    receipt?.kind === 'registry' &&
    receipt.registryID === SHARED_REGISTRY_ID;
  // They are listed with the plugins of the marketplace they belong to.
  const listsShared =
    source === 'registry' &&
    !themesOnly &&
    sharedRegistry !== undefined &&
    browseRegistry?.builtin === true;
  const sharedCatalog = useSharedCatalog(listsShared || fromShared ? sharedClient : undefined);
  const signIn = useSharedSignIn(deps.shared, sharedRegistry?.source ?? '');
  const listRegistry =
    source === 'registry' ? browseRegistry : fromShared ? undefined : installedRegistry;
  const missingRegistry =
    !fromShared &&
    source === 'installed' &&
    receipt?.kind === 'registry' &&
    receipt.registryID !== '' &&
    listRegistry === undefined &&
    (registries !== undefined || receipt.registryID !== DEFAULT_REGISTRY_ID);
  const listClient = useMemo(
    () =>
      listRegistry !== undefined && deps.registries !== undefined
        ? deps.registries.client(listRegistry)
        : missingRegistry || fromShared
          ? undefined
          : deps.registry,
    [listRegistry, deps.registries, deps.registry, fromShared, missingRegistry],
  );
  const listCatalog = useRegistryCatalog(listClient, themesOnly ? THEMES_CAPABILITY : undefined);
  const clearThemeFilter = (next: Source) => {
    setSource(next);
    tabs.replace(tabId, PLUGINS_ROUTE);
  };

  const [listingChoice, setListingChoice] = useState<string | null>(null);
  const listingId =
    listingChoice !== null &&
    (listCatalog.entries.has(listingChoice) || sharedCatalog.entries.has(listingChoice))
      ? listingChoice
      : (sharedCatalog.entries.keys().next().value ??
        listCatalog.entries.keys().next().value ??
        null);
  // The first plugin is held once it is shown: the other list may arrive after it. A choice is never replaced: its list may only be loading.
  if (source === 'registry' && !themesOnly && listingChoice === null && listingId !== null) {
    setListingChoice(listingId);
  }

  const showsShared =
    fromShared ||
    (source === 'registry' && listingId !== null && sharedCatalog.entries.has(listingId));
  const chosenRegistry = showsShared ? sharedRegistry : listRegistry;
  const registryClient = showsShared ? sharedClient : listClient;
  const catalog = showsShared ? sharedCatalog : listCatalog;
  const id = source === 'installed' ? selected : listingId;
  const entry = id === null ? undefined : catalog.entries.get(id);
  const [requested, setRequested] = useState<ReleaseChange | null>(null);
  const { running, failed } = useSyncExternalStore(operations.subscribe, operations.getSnapshot);
  useEffect(
    () =>
      deps.events.On('plugin/update_error', ({ data }) => {
        // An automatic update has no release dialog to report its refusal.
        if (
          typeof data !== 'object' ||
          data === null ||
          !('pluginID' in data) ||
          !('error' in data)
        ) {
          return;
        }

        const { pluginID, error } = data;
        const snapshot = operations.getSnapshot();
        if (
          typeof pluginID !== 'string' ||
          snapshot.running?.id === pluginID ||
          snapshot.failed?.change.id === pluginID
        ) {
          return;
        }

        const plugin = model.row(pluginID)?.plugin;
        const problem = parseAppError(error);
        const refusal =
          problem.type === 'omniview:plugin/theme-consent-mismatch'
            ? HELD_BACK_UPDATE
            : manifestRefusal(problem, true);
        if (plugin !== undefined && refusal !== undefined) {
          store.notify({
            severity: 'error',
            title: refusal.title,
            detail: `${plugin.name}: ${refusal.detail}`,
          });
        }
      }),
    [deps.events, model, operations, store],
  );
  const previousRunning = useRef(running);
  const [staleSelection, setStaleSelection] = useState<string | null>(null);
  useEffect(() => {
    if (previousRunning.current !== null && running === null) {
      model.refresh();
    }

    previousRunning.current = running;
  }, [model, running]);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [localPreview, setLocalPreview] = useState<LocalPluginPreview | null>(null);
  const localError = (error: unknown) => {
    const problem = parseAppError(error);
    if (problem.type === 'omniview:cancelled') {
      store.notify({ severity: 'info', title: 'Nothing was added', initiator: 'user' });
      return;
    }

    // The person kept what runs, or what is unsaved, in the plugin: their own answer, and nothing to report.
    if (problem.type === 'omniview:action/declined') {
      return;
    }

    // Any other refusal is said in the host's words: they name what is wrong with the file.
    const { title, detail } =
      manifestRefusal(problem, false) ??
      (problem.type === 'omniview:plugin/selection-changed'
        ? {
            title: 'Nothing was added',
            detail:
              'What you chose, or the installed plugin, changed while you were asked. Choose it again.',
          }
        : problem);
    store.notify({ severity: 'error', title, detail, initiator: 'user' });
  };

  const [installing, setInstalling] = useState<string>();
  const installFile = useMutation({
    // A dynamic import on purpose: the page is in the window's first code, and this is read only when a file is installed.
    mutationFn: async () =>
      deps.local === undefined
        ? undefined
        : (await import('./installFromFile')).installFromFile({
            install: deps.local.installFile,
            events: deps.events,
            model,
            working: setInstalling,
          }),
    onSuccess: (installed) => {
      if (installed) {
        setSource('installed');
        store.notify({
          severity: 'success',
          title: `${installed.name} ${installed.version} is installed`,
          initiator: 'user',
        });
      }
    },
    onSettled: () => {
      model.refresh();
    },
    onError: localError,
  });
  const pickFolder = useMutation({
    mutationFn: async () => deps.local?.pickFolder(),
    onSuccess: (preview) => {
      setLocalPreview(preview ?? null);
    },
    onError: localError,
  });
  const linkFolder = useMutation({
    mutationFn: async (token: string) => deps.local?.linkFolder(token),
    onSettled: () => {
      model.refresh();
    },
    onError: localError,
  });
  const target = confirming === null ? undefined : model.row(confirming);
  useEffect(() => {
    const clearRelease = () => {
      setRequested(null);
      operations.clearFailure();
      setStaleSelection(null);
    };

    const stopRegistries = deps.events.On(REGISTRIES_CHANGED, clearRelease);
    const stopSettings = onHostCategories(deps.events, [REGISTRY_SETTINGS_CATEGORY], clearRelease);
    return () => {
      stopRegistries();
      stopSettings();
    };
  }, [deps.events, operations]);

  const requestRelease = (
    pluginID: string,
    release: Release,
    effectiveChannel: string,
    keepChannel: boolean,
  ) => {
    const row = model.row(pluginID);
    if (
      operations.getSnapshot().running !== null ||
      status !== 'ready' ||
      !availableRelease(release) ||
      releaseChangeBlocked(row, chosenRegistry) !== undefined
    ) {
      return;
    }

    // The listing of the plugin whose release this is: the page may be that of one that waits for it.
    const listed = catalog.entries.get(pluginID);
    const packageName = listed === undefined || listed.name === '' ? pluginID : listed.name;
    const pinned = Boolean(row?.plugin.releaseChannel);
    const explicitChannel = !keepChannel && (pinned || channelOf(release) !== effectiveChannel);
    setRequested({
      id: pluginID,
      name: row?.plugin.name ?? packageName,
      listing: [packageName, listed?.publisher_name].filter(Boolean).join(' · '),
      registry: chosenRegistry,
      release,
      verb: releaseVerb(row?.plugin, release),
      from: row?.plugin.versionIdentity,
      fromChannel: row?.plugin.releaseChannel,
      fromRevision: row?.plugin.revision,
      explicitChannel,
      followChannel:
        !pinned && !explicitChannel && effectiveChannel.startsWith('feature-')
          ? effectiveChannel
          : undefined,
      candidate: row === undefined && (listed?.channel_builds?.length ?? 0) !== 0,
      leaves:
        row !== undefined &&
        explicitChannel &&
        effectiveChannel.startsWith('feature-') &&
        channelOf(release) !== effectiveChannel
          ? effectiveChannel
          : '',
      kept: explicitChannel
        ? ''
        : channelKept(row?.plugin.releaseChannel ?? '', channelOf(release)),
    });
  };

  const submitRelease = (change: ReleaseChange) => {
    const now = model.row(change.id);
    setRequested(null);
    if (operations.getSnapshot().running !== null) {
      return;
    }

    if (
      now?.plugin.revision !== change.fromRevision ||
      releaseChangeBlocked(now, change.registry) !== undefined
    ) {
      setStaleSelection(change.id);
      return;
    }

    setStaleSelection(null);
    operations.start(change);
  };

  const installed = id === null ? undefined : model.row(id);
  // The page of a plugin that waits offers its owner's update, so it also shows how that update goes.
  const waitsFor = installed?.state.waitsFor;
  const changed = failed === null ? undefined : model.row(failed.change.id);
  const releaseFailure =
    staleSelection !== null && (staleSelection === id || staleSelection === waitsFor)
      ? { title: 'The plugin changed', detail: 'Review its current version and try again.' }
      : failed !== null &&
          (failed.change.id === id || failed.change.id === waitsFor) &&
          chosenRegistry?.id === failed.change.registry?.id
        ? {
            ...failed.failure,
            detail:
              failed.change.id === id
                ? failed.failure.detail
                : `${failed.change.name}: ${failed.failure.detail}`,
            settings:
              failed.settings && openSettings !== undefined
                ? () => {
                    openSettings('/settings?category=developer');
                  }
                : undefined,
            retry:
              failed.retryable &&
              running === null &&
              releaseChangeBlocked(changed, chosenRegistry) === undefined &&
              changed?.plugin.revision === failed.change.fromRevision
                ? () => {
                    setRequested(failed.change);
                  }
                : undefined,
          }
        : undefined;
  const openLink = useCallback(
    (url: string) => {
      void openExternal(url).catch(() => {
        store.notify({
          severity: 'error',
          title: 'Couldn’t open the link',
          detail: 'The host did not open this address.',
          initiator: 'user',
        });
      });
    },
    [store],
  );

  const declarations = requested?.release.capabilities;
  return (
    <div className={styles.page} data-pl-page="">
      <List
        key={themesOnly ? 'themes' : 'all'}
        model={model}
        catalog={source === 'registry' ? listCatalog : catalog}
        source={source}
        listingChoice={listingId}
        onListingChoice={setListingChoice}
        registry={source === 'registry' ? listRegistry : chosenRegistry}
        shared={
          !listsShared
            ? undefined
            : { catalog: sharedCatalog, registry: sharedRegistry, onSignIn: signIn.begin }
        }
        registryPicker={
          registries === undefined || browseRegistry === undefined
            ? undefined
            : {
                registries,
                selected: browseRegistry.id,
                onSelect: (next) => {
                  setRegistryChoice(next);
                  setListingChoice(null);
                  setRequested(null);
                  operations.clearFailure();
                  setStaleSelection(null);
                },
                onManage:
                  openSettings === undefined
                    ? undefined
                    : () => {
                        openSettings(REGISTRY_SETTINGS_TARGET);
                      },
              }
        }
        onSource={(next) => {
          if (themesOnly && next === 'installed') {
            clearThemeFilter(next);
          } else {
            setSource(next);
          }
        }}
        onClearThemeFilter={
          themesOnly
            ? () => {
                clearThemeFilter('registry');
              }
            : undefined
        }
        footer={
          <>
            {deps.kept === undefined ? null : (
              <Suspense fallback={null}>
                <KeptFiles
                  source={deps.kept}
                  events={deps.events}
                  nameOf={(pluginID) => model.row(pluginID)?.plugin.name}
                />
              </Suspense>
            )}
            {deps.shared === undefined ||
            sharedState === undefined ||
            (source === 'installed' && !fromShared) ||
            themesOnly ? null : (
              <SharedAccount
                state={sharedState}
                source={deps.shared}
                signIn={signIn}
                onOpenLink={openLink}
              />
            )}
          </>
        }
        working={installing}
        releaseChangingId={running?.id}
        localBusy={installFile.isPending || pickFolder.isPending || linkFolder.isPending}
        onLocalPick={
          deps.local === undefined
            ? undefined
            : (kind) => {
                if (kind === 'archive') {
                  installFile.mutate();
                } else {
                  pickFolder.mutate();
                }
              }
        }
      />
      <Detail
        key={revealed.count}
        model={model}
        id={id}
        source={source}
        offered={source === 'installed' && offered?.id === id ? offered : undefined}
        development={deps.development}
        viewFiles={deps.viewFiles}
        connections={connections?.store}
        plugins={plugins}
        events={deps.events}
        readInstalledReadme={deps.readInstalledReadme}
        onOpenLink={openLink}
        sharedNotice={
          !showsShared || id === null || sharedState === undefined ? undefined : (
            <SharedNotice
              id={id}
              entry={entry}
              installed={source === 'installed' ? installed?.plugin : undefined}
              state={sharedState}
              catalog={sharedCatalog}
              client={sharedClient}
              onSignIn={signIn.begin}
            />
          )
        }
        themePreview={
          entry
            ? (release) => <ThemeRegistryPreview listing={entry} release={release} />
            : undefined
        }
        releaseBusy={running !== null || status !== 'ready'}
        working={running !== null && running.id === id ? RELEASE_WORK[running.verb] : undefined}
        ownerWorking={
          running !== null && running.id === waitsFor ? RELEASE_WORK[running.verb] : undefined
        }
        failure={releaseFailure}
        registryMissing={missingRegistry && registries !== undefined}
        published={
          id === null || registryClient === undefined
            ? undefined
            : {
                entry,
                catalog,
                client: registryClient,
                onChoose: (release, channel, keepChannel, other) => {
                  requestRelease(other ?? id, release, channel, keepChannel);
                },
              }
        }
        onOpenPlugin={
          installed === undefined || canOpenPlugin?.(installed.id) !== true
            ? undefined
            : () => {
                openPlugin(installed.id, undefined);
              }
        }
        onOpenSettings={
          installed === undefined || openSettings === undefined
            ? undefined
            : () => {
                openSettings(pluginTarget(installed.id));
              }
        }
        onUninstall={(id) => {
          setConfirming(id);
        }}
      />
      {target === undefined ? null : (
        <Suspense fallback={null}>
          <UninstallConfirm
            plugin={target.plugin}
            id={target.id}
            tabs={
              Object.values(tabs.getSnapshot().tabs).filter(
                (tab) => tab.location.route.plugin === target.id,
              ).length
            }
            kept={deps.kept}
            elsewhere={deps.elsewhere}
            ends={deps.ends}
            onConfirm={() => {
              setConfirming(null);
              model.uninstall(target.id);
            }}
            onCancel={() => {
              setConfirming(null);
            }}
          />
        </Suspense>
      )}
      {requested === null ? null : (
        <Question
          of="plugin"
          {...askWords(requested)}
          data-pl-part="release-confirmation"
          icon="download"
          message={
            requested.verb === 'Downgrade'
              ? 'Omniview will replace the installed package with this older registry release. Its data may not work with the older version.'
              : requested.from === undefined
                ? `${requested.candidate ? `This is a release candidate: a test build from the ${channelOf(requested.release)} channel, not a finished release. ` : ''}Omniview will download and check this registry package before installing it.`
                : 'Omniview will download and check this registry package before replacing the installed package.'
          }
          tone={requested.verb === 'Downgrade' ? 'danger' : undefined}
          details={
            <>
              {requested.release.compatibility_reason === '' ? null : (
                <Text>{requested.release.compatibility_reason}</Text>
              )}
              <Text tone="muted">{`Registry package: ${requested.listing}`}</Text>
              {requested.registry === undefined ? null : (
                <Text tone="muted">{`Registry: ${requested.registry.name} · ${requested.registry.url}`}</Text>
              )}
              <Text tone="muted">
                {[
                  requested.from === undefined ? '' : `Current version: ${requested.from}`,
                  requested.registry?.id === SHARED_REGISTRY_ID
                    ? ''
                    : `Release channel: ${channelOf(requested.release)}`,
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </Text>
              {requested.followChannel === undefined ? null : (
                <Text>{`At startup, Omniview will automatically install newer compatible releases from ${requested.followChannel}.`}</Text>
              )}
              {requested.kept === '' || registryClient === undefined ? null : (
                <StaysOnChannel
                  client={registryClient}
                  id={requested.id}
                  version={requested.release.version}
                  kept={requested.kept}
                />
              )}
              {requested.explicitChannel ? <Text>{pinWords(requested)}</Text> : null}
              <Text tone="muted">{`Declared capabilities: ${declarations === undefined || declarations === null ? 'Not recorded' : declarations.length === 0 ? 'None declared' : capabilityList(declarations)}. The registry reports these across all platform packages. They are not permission grants.`}</Text>
              <Text>
                {isPortableTheme(declarations)
                  ? 'Data-only theme. Omniview will not install this release if it contains plugin code.'
                  : 'This plugin may run code. Install only a plugin you trust.'}
              </Text>
            </>
          }
          onCancel={() => {
            setRequested(null);
          }}
          onConfirm={() => {
            submitRelease(requested);
          }}
        />
      )}
      {localPreview === null ? null : (
        <Question
          of="plugin"
          title={`Link ${localPreview.name.trim() || localPreview.id}?`}
          icon="download"
          message="Omniview will build and run code from this folder. Link only a project you trust."
          confirmLabel="Link folder"
          details={
            <>
              <Text>{localPreview.description}</Text>
              <Text tone="muted">Signature: Unsigned (local)</Text>
              <Text tone="muted">
                {[localPreview.id, localPreview.version].filter(Boolean).join(' · ')}
              </Text>
              <Text tone="muted" data-ov-selectable="">
                {localPreview.path}
              </Text>
            </>
          }
          onCancel={() => {
            setLocalPreview(null);
          }}
          onConfirm={() => {
            setLocalPreview(null);
            linkFolder.mutate(localPreview.token);
          }}
        />
      )}
    </div>
  );
}

/** The Plugins page over `deps`: the host page the window registers (`registerHostPage`). */
export function createPluginsPage(deps: PluginsPageDeps): HostPageDefinition {
  const operations = releaseOperations(deps.registry);
  return {
    id: PLUGINS_PAGE,
    title: 'Plugins',
    icon: 'puzzle',
    layout: 'split',
    followsRoute: true,
    opened: (tabs, id) => {
      const route = tabs.selectors.location(tabs.getSnapshot(), id)?.route;
      if (route?.kind === undefined && route?.params.capability === THEMES_CAPABILITY) {
        tabs.replace(id, PLUGINS_ROUTE);
      }
    },
    Page: (props) => <PluginsPageView {...props} deps={deps} operations={operations} />,
  };
}

/** The route of the page. */
export const PLUGINS_ROUTE = { plugin: HOST_PLUGIN, contribution: PLUGINS_PAGE } as const;
