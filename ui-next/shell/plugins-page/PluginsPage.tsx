import { ConfirmDialog, Text } from '@omniviewdev/kit';
import { parseAppError } from '@omniviewdev/runtime/ui/v1';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { usePageMemory } from '../../plugins/host/pageMemory';
import type { EventSource } from '../../plugins/host/lifecycle';
import { HOST_PLUGIN, type HostPageDefinition, type HostPageProps } from '../../plugins/host/hostPages';
import { openExternal } from '../../plugins/host/openExternal';
import { useNotices } from '../notices/context';
import { pluginTarget } from '../settings/model/target';
import { capabilityWord } from './capabilityWords';
import { availableRelease, channelOf, releaseChangeBlocked, releaseVerb, type Marketplace, type Release, type ReleaseVerb, type Source } from './core/catalog';
import { uninstallWords } from './core/words';
import { createPluginsModel, type PluginActions } from './core/model';
import type { InventoryEntry, LocalPluginPick, LocalPluginPreview } from './core/types';
import { ConfirmUninstall } from './ConfirmUninstall';
import { Detail, type ReleaseFailure } from './Detail';
import type { DevelopmentClient } from './Development';
import { reportFailure } from './failureReport';
import { useList } from './hooks';
import { List } from './List';
import { useMarketplace } from './marketplace';
import styles from './PluginsPage.module.css';

// The installed inventory and its lifecycle actions remain the host's. The catalog augments it without taking ownership of installed state.

/** The id of the page in a route: `{ plugin: 'host', contribution: 'plugins' }`. */
export const PLUGINS_PAGE = 'plugins';

/** What the page reads of the host and asks of it. The real ones are `host.ts`; a test or a probe gives others. */
export type PluginsPageDeps = {
  /** The host's inventory (`PluginManager.ListPlugins`). */
  readonly read: () => Promise<readonly InventoryEntry[]>;
  readonly actions: PluginActions;
  readonly marketplace: Marketplace;
  readonly readInstalledReadme?: ((id: string, revision: string) => Promise<string>) | undefined;
  readonly local?: {
    readonly pick: (kind: LocalPluginPick) => Promise<LocalPluginPreview | null>;
    readonly install: (token: string) => Promise<void>;
  } | undefined;
  readonly development?: DevelopmentClient | undefined;
  /** The runtime's `Events`. */
  readonly events: EventSource;
  /** The inventory the window already holds, so the first frame has the list. */
  readonly seed?: ((queryClient: ReturnType<typeof useQueryClient>) => readonly InventoryEntry[] | undefined) | undefined;
};

type ReleaseChange = {
  readonly id: string;
  readonly name: string;
  readonly release: Release;
  readonly verb: ReleaseVerb;
  readonly from: string | undefined;
  readonly listing: string;
  readonly fromChannel: string | undefined;
  readonly fromRevision: string | undefined;
  readonly explicitChannel: boolean;
};

const RELEASE_WORK: Readonly<Record<ReleaseVerb, string>> = {
  Install: 'Installing…', Update: 'Updating…', Downgrade: 'Downgrading…', Reinstall: 'Reinstalling…', 'Switch channel': 'Switching channel…',
};

type ReleaseResult = { readonly change: ReleaseChange; readonly failure: ReleaseFailure; readonly retryable: boolean; readonly settings: boolean };
type ReleaseSnapshot = { readonly running: ReleaseChange | null; readonly failed: ReleaseResult | null };

function releaseOperations(marketplace: Marketplace) {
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
    subscribe: (listener: () => void) => {
      subscribers.add(listener);
      return () => {
        subscribers.delete(listener);
      };
    },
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
      const previous = change.from === undefined ? undefined : { version: change.from, channel: change.fromChannel ?? '', revision: change.fromRevision ?? '' };
      void marketplace.install(change.id, change.release, change.explicitChannel, previous).then(
        () => {
          publish({ running: null, failed: null });
        },
        (error: unknown) => {
          const problem = parseAppError(error);
          const committed = problem.type === 'omniview:plugin/committed-cleanup-pending';
          const uncertain = problem.type === 'omniview:plugin/commit-uncertain';
          const stale = problem.type === 'omniview:plugin/selection-changed';
          const settings = problem.type === 'omniview:settings/invalid-config';
          const failure = committed
            ? { title: 'Release applied; cleanup pending', detail: 'The host installed the selected release. Installation cleanup remains.' }
            : uncertain ? { title: 'Release change needs recovery', detail: 'The host could not confirm which release became active. Check the current version after recovery.' }
              : stale ? { title: 'The marketplace or plugin changed', detail: 'Refresh and review the current release before trying again.' }
                : settings ? { title: 'Invalid marketplace signing key', detail: 'Correct or clear the Marketplace Signing Key in Developer settings.' }
                  : { title: `${change.verb} failed`, detail: 'The host couldn’t complete the release change. Check the current version before trying again.' };
          publish({ running: null, failed: { change, failure, settings, retryable: !committed && !uncertain && !stale && !settings } });
        },
      );
    },
  };
}

function PluginsPageView({ tabs, tabId, plugins, onRetry, openPlugin, canOpenPlugin, openSettings, deps, operations }: HostPageProps & {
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
  const catalog = useMarketplace(deps.marketplace);
  const [source, setSource] = useState<Source>('installed');
  const [marketChoice, setMarketChoice] = useState<string | null>(null);
  const marketId = marketChoice !== null && catalog.entries.has(marketChoice) ? marketChoice : catalog.entries.keys().next().value ?? null;
  const id = source === 'installed' ? selected : marketId;
  const entry = id === null ? undefined : catalog.entries.get(id);
  const [requested, setRequested] = useState<ReleaseChange | null>(null);
  const { running, failed } = useSyncExternalStore(operations.subscribe, operations.getSnapshot);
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
    const { type } = parseAppError(error);
    if (type === 'omniview:cancelled') {
      return;
    }

    const detail = type === 'omniview:plugin/selection-changed'
      ? 'The selection changed or this plugin is already installed. Choose a new plugin.'
      : 'The host did not complete the local plugin installation. Check Installed for its status.';
    store.notify({ severity: 'error', title: 'Couldn’t add the plugin', detail, initiator: 'user' });
  };

  const picker = useMutation({
    mutationFn: async (kind: LocalPluginPick) => deps.local?.pick(kind),
    onSuccess: (preview) => {
      setLocalPreview(preview ?? null);
    },
    onError: localError,
  });
  const installLocal = useMutation({
    mutationFn: async (token: string) => deps.local?.install(token),
    onSettled: () => {
      model.refresh();
    },
    onError: localError,
  });
  const target = confirming === null ? undefined : model.row(confirming);
  useEffect(() => deps.events.On('settings/changed', ({ data }) => {
    if (typeof data === 'object' && data !== null && 'kind' in data && data.kind === 'host') {
      setRequested(null);
      operations.clearFailure();
      setStaleSelection(null);
    }
  }), [deps.events, operations]);

  const requestRelease = (pluginID: string, release: Release, effectiveChannel: string, keepChannel: boolean) => {
    const row = model.row(pluginID);
    if (operations.getSnapshot().running !== null || status !== 'ready' || !availableRelease(release) || releaseChangeBlocked(row) !== undefined) {
      return;
    }

    const listing = entry?.name;
    const packageName = listing === undefined || listing === '' ? pluginID : listing;
    setRequested({
      id: pluginID,
      name: row?.plugin.name ?? packageName,
      listing: [packageName, entry?.publisher_name].filter(Boolean).join(' · '),
      release,
      verb: releaseVerb(row?.plugin, release),
      from: row?.plugin.versionIdentity,
      fromChannel: row?.plugin.releaseChannel,
      fromRevision: row?.plugin.revision,
      explicitChannel: !keepChannel && (Boolean(row?.plugin.releaseChannel) || channelOf(release) !== effectiveChannel),
    });
  };

  const submitRelease = (change: ReleaseChange) => {
    const now = model.row(change.id);
    setRequested(null);
    if (operations.getSnapshot().running !== null) {
      return;
    }

    if (now?.plugin.revision !== change.fromRevision || releaseChangeBlocked(now) !== undefined) {
      setStaleSelection(change.id);
      return;
    }

    setStaleSelection(null);
    operations.start(change);
  };

  const installed = id === null ? undefined : model.row(id);
  const releaseFailure = staleSelection !== null && id === staleSelection
    ? { title: 'The plugin changed', detail: 'Review its current version and try again.' }
    : failed !== null && id === failed.change.id ? {
      ...failed.failure,
      settings: failed.settings && openSettings !== undefined ? () => {
        openSettings('/settings?category=developer');
      } : undefined,
      retry: failed.retryable && running === null && releaseChangeBlocked(installed) === undefined && installed?.plugin.revision === failed.change.fromRevision
        ? () => {
          setRequested(failed.change);
        } : undefined,
    } : undefined;
  const openLink = useCallback((url: string) => {
    void openExternal(url).catch(() => {
      store.notify({ severity: 'error', title: 'Couldn’t open the link', detail: 'The host did not open this address.', initiator: 'user' });
    });
  }, [store]);

  const declarations = requested?.release.capabilities;
  return (
    <div className={styles.page} data-pl-page="">
      <List model={model} catalog={catalog} source={source} onSource={setSource} marketChoice={marketId} onMarketChoice={setMarketChoice}
        releaseChangingId={running?.id} onLocalPick={deps.local === undefined || picker.isPending || installLocal.isPending ? undefined : (kind) => {
          picker.mutate(kind);
        }} />
      <Detail
        model={model}
        id={id}
        source={source}
        development={deps.development}
        events={deps.events}
        readInstalledReadme={deps.readInstalledReadme}
        onOpenLink={openLink}
        releaseBusy={running !== null || status !== 'ready'}
        working={running !== null && running.id === id ? RELEASE_WORK[running.verb] : undefined}
        failure={releaseFailure}
        published={id === null ? undefined : {
          entry, client: deps.marketplace,
          onChoose: (release, channel, keepChannel) => {
            requestRelease(id, release, channel, keepChannel);
          },
        }}
        onOpenPlugin={installed === undefined || canOpenPlugin?.(installed.id) !== true ? undefined : () => {
          openPlugin(installed.id, undefined);
        }}
        onOpenSettings={installed === undefined || openSettings === undefined ? undefined : () => {
          openSettings(pluginTarget(installed.id));
        }}
        onUninstall={(id) => {
          setConfirming(id);
        }}
      />
      {target === undefined ? null : (
        <ConfirmUninstall
          words={uninstallWords(
            target.plugin.name,
            target.plugin.devMode,
            Object.values(tabs.getSnapshot().tabs).filter((tab) => tab.location.route.plugin === target.id).length,
          )}
          version={target.plugin.version}
          onConfirm={() => {
            setConfirming(null);
            model.uninstall(target.id);
          }}
          onCancel={() => {
            setConfirming(null);
          }}
        />
      )}
      {requested === null ? null : (
        <ConfirmDialog
          title={`${requested.verb} ${requested.name} ${requested.release.version}?`}
          data-pl-part="release-confirmation"
          icon="download"
          message={requested.verb === 'Downgrade'
            ? 'Omniview will replace the installed package with this older marketplace release. Its data may not work with the older version.'
            : requested.from === undefined
              ? 'Omniview will download and check this marketplace package before installing it.'
              : 'Omniview will download and check this marketplace package before replacing the installed package.'}
          confirmLabel={requested.verb}
          tone={requested.verb === 'Downgrade' ? 'danger' : undefined}
          details={<>
            <Text tone="muted">{`Marketplace package: ${requested.listing}`}</Text>
            <Text tone="muted">{`${requested.from === undefined ? '' : `Current version: ${requested.from} · `}Release channel: ${channelOf(requested.release)}`}</Text>
            <Text tone="muted">{`Declared capabilities: ${declarations === undefined || declarations === null ? 'Not recorded' : declarations.length === 0 ? 'None declared' : declarations.map(capabilityWord).join(', ')}. The registry reports these across all platform packages. They are not permission grants.`}</Text>
          </>}
          onCancel={() => {
            setRequested(null);
          }}
          onConfirm={() => {
            submitRelease(requested);
          }}
        />
      )}
      {localPreview === null ? null : (
        <ConfirmDialog
          title={`${localPreview.dev ? 'Link' : 'Install'} ${localPreview.name.trim() || localPreview.id}?`}
          icon="download"
          message={localPreview.dev
            ? 'Omniview will build and run code from this folder. Link only a project you trust.'
            : 'Omniview will load this local package. Install only a plugin you trust.'}
          confirmLabel={localPreview.dev ? 'Link folder' : 'Install plugin'}
          details={<>
            <Text>{localPreview.description}</Text>
            <Text tone="muted">{[localPreview.id, localPreview.version].filter(Boolean).join(' · ')}</Text>
            <Text tone="muted" data-ov-selectable="">{localPreview.path}</Text>
          </>}
          onCancel={() => {
            setLocalPreview(null);
          }}
          onConfirm={() => {
            setLocalPreview(null);
            installLocal.mutate(localPreview.token);
          }}
        />
      )}
    </div>
  );
}

/** The Plugins page over `deps`: the host page the window registers (`registerHostPage`). */
export function createPluginsPage(deps: PluginsPageDeps): HostPageDefinition {
  const operations = releaseOperations(deps.marketplace);
  return {
    id: PLUGINS_PAGE,
    title: 'Plugins',
    icon: 'puzzle',
    layout: 'split',
    Page: (props) => <PluginsPageView {...props} deps={deps} operations={operations} />,
  };
}

/** The route of the page. */
export const PLUGINS_ROUTE = { plugin: HOST_PLUGIN, contribution: PLUGINS_PAGE } as const;
