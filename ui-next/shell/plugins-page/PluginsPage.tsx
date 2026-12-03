import { ConfirmDialog, Text } from '@omniviewdev/kit';
import { parseAppError } from '@omniviewdev/runtime/ui/v1';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { pageMemoryOf } from '../../plugins/host/pageMemory';
import type { EventSource } from '../../plugins/host/lifecycle';
import { HOST_PLUGIN, type HostPageDefinition, type HostPageProps } from '../../plugins/host/hostPages';
import { openExternal } from '../../plugins/host/openExternal';
import { useNotices } from '../notices/context';
import { pluginTarget } from '../settings/model/target';
import { capabilityWord } from './capabilityWords';
import { availableRelease, channelOf, releaseChangeBlocked, releaseVerb, type Marketplace, type Release, type ReleaseVerb, type Source } from './core/catalog';
import { uninstallWords } from './core/words';
import { createPluginsModel, type PluginActions } from './core/model';
import type { InventoryEntry, LocalPluginPick } from './core/types';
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
  readonly pickLocal?: ((kind: LocalPluginPick) => Promise<unknown>) | undefined;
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
  readonly explicitChannel: boolean;
};

const RELEASE_WORK: Readonly<Record<ReleaseVerb, string>> = {
  Install: 'Installing…', Update: 'Updating…', Downgrade: 'Downgrading…', Reinstall: 'Reinstalling…', 'Switch channel': 'Switching channel…',
};

type ReleaseResult = { readonly change: ReleaseChange; readonly failure: ReleaseFailure; readonly retryable: boolean };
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
      const previous = change.from === undefined ? undefined : { version: change.from, channel: change.fromChannel ?? '' };
      void marketplace.install(change.id, change.release, change.explicitChannel, previous).then(
        () => {
          publish({ running: null, failed: null });
        },
        (error: unknown) => {
          const problem = parseAppError(error);
          const committed = problem.type === 'omniview:plugin/committed-cleanup-pending';
          const uncertain = problem.type === 'omniview:plugin/commit-uncertain';
          const stale = problem.status === 409;
          const failure = committed
            ? { title: 'Release active; cleanup pending', detail: 'The selected release is active. The host still has installation cleanup to finish.' }
            : uncertain ? { title: 'Release change needs recovery', detail: 'The host could not confirm which release became active. Check the current version after recovery.' }
              : stale ? { title: 'The marketplace or plugin changed', detail: 'Refresh and review the current release before trying again.' }
                : { title: `${change.verb} failed`, detail: 'The host couldn’t complete the release change. Check the current version before trying again.' };
          publish({ running: null, failed: { change, failure, retryable: !committed && !uncertain && !stale } });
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
      memory: pageMemoryOf(tabs, tabId),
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
  const [localPick, setLocalPick] = useState<LocalPluginPick | null>(null);
  const picker = useMutation({
    mutationFn: async (kind: LocalPluginPick) => deps.pickLocal?.(kind),
    onSuccess: () => {
      model.refresh();
    },
    onError: (error: unknown) => {
      if (parseAppError(error).type !== 'omniview:cancelled') {
        store.notify({ severity: 'error', title: 'Couldn’t add the plugin', detail: 'The host did not complete the local plugin installation.', initiator: 'user' });
      }
    },
  });
  const target = confirming === null ? undefined : model.row(confirming);
  useEffect(() => deps.events.On('settings/changed', ({ data }) => {
    if (typeof data === 'object' && data !== null && 'kind' in data && data.kind === 'host') {
      setRequested(null);
      operations.clearFailure();
      setStaleSelection(null);
    }
  }), [deps.events, operations]);

  const requestRelease = (pluginID: string, release: Release, effectiveChannel: string) => {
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
      explicitChannel: Boolean(row?.plugin.releaseChannel) || channelOf(release) !== effectiveChannel,
    });
  };

  const submitRelease = (change: ReleaseChange) => {
    const now = model.row(change.id);
    setRequested(null);
    if (operations.getSnapshot().running !== null) {
      return;
    }

    if (now?.plugin.versionIdentity !== change.from || now?.plugin.releaseChannel !== change.fromChannel || releaseChangeBlocked(now) !== undefined) {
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
      retry: failed.retryable && running === null && releaseChangeBlocked(installed) === undefined && installed?.plugin.versionIdentity === failed.change.from &&
        installed?.plugin.releaseChannel === failed.change.fromChannel
        ? () => {
          setRequested(failed.change);
        } : undefined,
    } : undefined;
  const openLink = (url: string) => {
    void openExternal(url).catch(() => {
      store.notify({ severity: 'error', title: 'Couldn’t open the link', detail: 'The host did not open this address.', initiator: 'user' });
    });
  };

  const declarations = requested?.release.capabilities;
  return (
    <div className={styles.page} data-pl-page="">
      <List model={model} catalog={catalog} source={source} onSource={setSource} marketChoice={marketId} onMarketChoice={setMarketChoice}
        releaseChangingId={running?.id} onLocalPick={deps.pickLocal === undefined || picker.isPending ? undefined : setLocalPick} />
      <Detail
        model={model}
        id={id}
        development={deps.development}
        releaseBusy={running !== null || status !== 'ready'}
        working={running !== null && running.id === id ? RELEASE_WORK[running.verb] : undefined}
        failure={releaseFailure}
        published={id === null ? undefined : {
          entry, client: deps.marketplace, onOpenLink: openLink,
          onChoose: (release, channel) => {
            requestRelease(id, release, channel);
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
            <Text tone="muted">{`Declared capabilities: ${declarations === undefined || declarations === null || declarations.length === 0 ? 'Not reported' : declarations.map(capabilityWord).join(', ')}. These are not permission grants.`}</Text>
          </>}
          onCancel={() => {
            setRequested(null);
          }}
          onConfirm={() => {
            submitRelease(requested);
          }}
        />
      )}
      {localPick === null ? null : (
        <ConfirmDialog
          title={localPick === 'archive' ? 'Install from a file?' : 'Link a development folder?'}
          icon="download"
          message={localPick === 'archive'
            ? 'Omniview will load the package you select. Choose only a plugin archive you trust.'
            : 'Omniview will build and run code from the folder you select. Link only a project you trust.'}
          confirmLabel={localPick === 'archive' ? 'Choose file' : 'Choose folder'}
          onCancel={() => {
            setLocalPick(null);
          }}
          onConfirm={() => {
            setLocalPick(null);
            picker.mutate(localPick);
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
