import { dispositionOf, type Contributions, type TabsStore } from '../../../shell';
import type { NoticesStore } from '../../../shell/core/notices';
import type {
  ActivityFeed,
  ActivityRecordLike,
  SourceResolver,
} from '../../../shell/panel/activity';
import { HOST_SOURCE } from '../../../shell/panel/activity';
import type { ToolBadges } from '../../../shell/panel/badge';
import type { OpenSubject, Subject } from '../../../shell/panel/subject';
import {
  OPERATIONS_TOOL_ID,
  type AnotherQuestion,
  type CancelFailure,
  type Operations,
} from '../../../shell/panel/operations';
import { PROBLEMS_TOOL_ID, type Fixes } from '../../../shell/panel/problems';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';
import type { WindowActionHost } from '../actions/host';
import {
  problemProposal,
  projectProblemFixes,
  sameProblemProposal,
  type ProblemProposal,
} from '../actions/project/problems';
import { triggerAction } from '../actions/run';
import type { ActionItemV1 } from '../actions/types';
import { activityConditions, extensionConditions, pluginConditions } from './conditions';
import type { ConnectionActions, ConnectionsStore } from '../../../shell/connections/contracts';
import type { HostConnection } from '../../../shell/connections/types';
import type { Route } from '../../../shell';
import type { LinkedResource } from '@omniviewdev/kit';
import { HOME_PAGE } from '../../../shell/hostPages';
import { type PluginSource } from '../../loader/pluginSource';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import { resourceRoute } from '../pages/resources';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import type { PluginEntry } from '../../loader/pluginStore';
import { addListener } from '../../../listen';

// The host's side of the Problems and Operations tools (ch16 S121, S122): what keeps them true while the window lives. The list of problems is the host's registry, which keeps the failed
// connections, the alerts of plugins, the problems of linked plugins and the findings of checks itself; the window reads it (`problems/store`) and publishes to it only what it alone knows, each read where it is already
// live and never polled:
//
//   plugins      the window's plugin entries (`PluginStore`: a plugin that stopped, did not start, was refused or whose interface did not load; the host's events keep it current, PU1 and PU2)
//   activity     the activity service itself: when the provider could not observe it the feed carries its sentence, and one condition of the host says that nothing is known of the alerts and the tasks while it stands
//   extensions   the extension authority's refusals (a plugin whose manifest was refused, an offer built against another definition than its owner's: from its static index, never the whole catalogue) and its diagnostics (one that failed, one that was slow)
//
// The window also offers a firing alert's fixes, which run through its action host, and feeds the Operations tool with the activity service's tasks. A change of a plugin's name makes the rows of every tool say the new
// name; a change of the records is read by the tool that reads them: a task's progress tick wakes the Operations model and nothing else.

/** The name of a plugin the window shows: its contribution's name once it is ready, else the name its manifest gives it, else its id (an installed plugin the window has not been told of). */
function nameOf(plugins: PluginSource, id: string): string {
  const entry = plugins.getSnapshot().find((candidate) => candidate.id === id);
  return entry === undefined
    ? (plugins.nameOf?.(id) ?? id)
    : entry.phase === 'ready'
      ? entry.contribution.plugin.name
      : entry.name;
}

/** The host's own work is `Omniview`: a record that names no plugin. */
export const HOST_NAME = 'Omniview';

/** The names of the connections that one list of the connection store holds, by the plugin and then by the connection's key. */
type ConnectionNames = ReadonlyMap<string, ReadonlyMap<string, string>>;

/** Reads each connection of the list once. A key that a plugin lists twice is named by its first entry, as a search for it would find it. */
function indexConnections(list: readonly HostConnection[]): ConnectionNames {
  const names = new Map<string, Map<string, string>>();
  for (const { plugin, key, name } of list) {
    let keys = names.get(plugin);
    if (keys === undefined) {
      keys = new Map();
      names.set(plugin, keys);
    }

    if (!keys.has(key)) {
      keys.set(key, name);
    }
  }

  return names;
}

/**
 * What a person reads for a plugin and for a connection, from what the window holds now: the plugin store and the connection store are the sources, and a name that changes (a plugin that has finished loading, a connection that
 * was renamed) is the next answer. The connection store's list is the same array until something in it changes, so the names are indexed when the list is another one and not before: a lookup costs one step however many connections
 * the window has and however many rows ask (a hundred alerts over five thousand connections would otherwise read about a million of them every time the alerts are made again, which is every tick of every task).
 */
export function resolverOf(
  plugins: PluginSource,
  connections: Pick<ConnectionsStore, 'getSnapshot'> | undefined,
): SourceResolver {
  // The list that the index was made from, and the index.
  let listed: readonly HostConnection[] | undefined;
  let names: ConnectionNames = new Map();
  return {
    plugin: (id) =>
      id === undefined || id === ''
        ? { id: HOST_SOURCE, name: HOST_NAME }
        : { id, name: nameOf(plugins, id) },
    opens: (id) => plugins.getSnapshot().some((entry) => entry.id === id),
    connection: (plugin, key) => {
      if (connections === undefined) {
        return undefined;
      }

      const { connections: list } = connections.getSnapshot();
      if (list !== listed) {
        names = indexConnections(list);
        listed = list;
      }

      return names.get(plugin)?.get(key);
    },
    shows: (plugin, connection, address) =>
      resourceRoute(plugins, { plugin, connection, reference: { address } }) !== undefined,
  };
}

export type PanelToolsDeps = {
  readonly plugins: PluginSource;
  /** Absent: the window has no connection data, and names none. */
  readonly connections: Pick<ConnectionsStore, 'getSnapshot' | 'subscribe'> | undefined;
  /** Absent: the window has no extension authority, and no extension is ever a problem. */
  readonly extensions?:
    | Pick<ExtensionAuthority, 'refusals' | 'sourceName' | 'subscribeCatalogue' | 'diagnostics'>
    | undefined;
  /** The one action host of this window. */
  readonly actions?:
    | Pick<WindowActionHost, 'store' | 'runner' | 'connectionReady' | 'subscribe'>
    | undefined;
  readonly problemActionOwners?: ProblemActionOwners | undefined;
  readonly feed: ActivityFeed;
  readonly problems: Pick<HostProblems, 'attach' | 'publish' | 'fixes' | 'renamed'>;
  readonly operations: Operations;
  readonly resolve: SourceResolver;
};

type Sighting = {
  readonly occurrences: number;
  /** Unbound before the first ready UI load, null once a bound load ends. */
  readonly load: symbol | undefined | null;
};

export type ProblemActionOwners = {
  readonly sightings: Map<string, Sighting>;
  readonly loadOf: (entry: PluginEntry | undefined) => symbol | undefined;
};

/** Preserve scalar load evidence across reattachments without keeping unloaded contributions alive. */
export function createProblemActionOwners(): ProblemActionOwners {
  const loads = new WeakMap<
    Record<string, unknown>,
    { readonly generation: string | undefined; readonly token: symbol }
  >();
  return {
    sightings: new Map(),
    loadOf: (entry) => {
      if (entry?.phase !== 'ready') {
        return undefined;
      }

      let load = loads.get(entry.contribution);
      if (load === undefined || load.generation !== entry.generation) {
        load = { generation: entry.generation, token: Symbol() };
        loads.set(entry.contribution, load);
      }

      return load.token;
    },
  };
}

type LiveProposal = {
  readonly occurrences: number;
  readonly proposal: ProblemProposal;
  readonly load: symbol;
  readonly disabledReason: string | undefined;
  catalog?: { version: number; items: readonly ActionItemV1[]; fixes: Fixes | undefined };
};
type ProblemActionDeps = Pick<PanelToolsDeps, 'plugins' | 'feed'>;

const STALE_ALERT = 'This alert is no longer confirmed by the current plugin.';
const UNOBSERVED_ALERT = 'Activity is unavailable.';
const UNOBSERVED_ROUTE = 'The alert’s connection is not ready.';
const UNKNOWN_INSTANCE = 'This alert does not identify the current resource instance.';

function problemActions(
  { store, runner, connectionReady }: NonNullable<PanelToolsDeps['actions']>,
  { plugins, feed }: ProblemActionDeps,
  { sightings, loadOf }: ProblemActionOwners,
) {
  let live: ReadonlyMap<string, LiveProposal> | undefined;
  const releases = new Map<string, () => void>();
  const parsed = new WeakMap<ActivityRecordLike, ProblemProposal | null>();
  const running = new Set<() => void>();

  const ownerOf = (id: string) => plugins.getSnapshot().find((entry) => entry.id === id);

  function sync(records: readonly ActivityRecordLike[]): void {
    let next: Map<string, LiveProposal> | undefined;
    let needed: Set<string> | undefined;
    const observable = feed.getError() === undefined;
    const seen = observable && sightings.size > 0 ? new Set<string>() : undefined;
    for (const record of records) {
      if (record.kind !== 'alert' || record.alert === undefined) {
        continue;
      }

      if (seen !== undefined && sightings.has(record.id)) {
        seen.add(record.id);
      }

      if (!record.presentation.actions?.length) {
        continue;
      }

      let proposal = parsed.get(record);
      if (proposal === undefined) {
        proposal = problemProposal(record) ?? null;
        parsed.set(record, proposal);
      }

      if (proposal === null) {
        continue;
      }

      const {
        target: { pluginID, route, reference },
      } = proposal;
      const { occurrences } = record.alert;
      const load = loadOf(ownerOf(pluginID));
      let sighting = sightings.get(record.id);
      // The activity service supplies proposals only while their native reporter is live.
      // Bind those proposals to the first ready UI load, including when the feed arrives before inventory.
      if (
        observable &&
        (sighting === undefined ||
          sighting.occurrences < occurrences ||
          (sighting.occurrences === occurrences &&
            sighting.load === undefined &&
            load !== undefined))
      ) {
        sighting = { occurrences, load };
        sightings.set(record.id, sighting);
        seen?.add(record.id);
      } else if (
        sighting?.occurrences === occurrences &&
        typeof sighting.load === 'symbol' &&
        sighting.load !== load
      ) {
        // Seeing the bound load end is irreversible for this occurrence.
        sighting = { occurrences, load: null };
        sightings.set(record.id, sighting);
      }

      if (load === undefined) {
        continue;
      }

      // Use the action host's live route (including event transport readiness), not a cached
      // connected state. Drop the type lease across gaps so recovery starts a fresh catalog read.
      const routeReady = connectionReady(pluginID, route.connection);
      if (routeReady) {
        const key = JSON.stringify([pluginID, route.connection, reference.address.type]);
        needed ??= new Set();
        needed.add(key);
        if (!releases.has(key)) {
          releases.set(key, store.retain(proposal.target));
        }
      }

      const proposer = sighting?.occurrences === occurrences ? sighting.load : undefined;
      const reason = !observable
        ? UNOBSERVED_ALERT
        : proposer !== load
          ? STALE_ALERT
          : !routeReady
            ? UNOBSERVED_ROUTE
            : reference.incarnation === undefined
              ? UNKNOWN_INSTANCE
              : undefined;
      const previous = live?.get(record.id);
      next ??= new Map();
      next.set(
        record.id,
        previous?.occurrences === occurrences &&
          previous.load === load &&
          previous.disabledReason === reason &&
          (previous.proposal === proposal || sameProblemProposal(previous.proposal, proposal))
          ? previous
          : { occurrences, proposal, load, disabledReason: reason },
      );
    }

    live = next;
    if (seen !== undefined) {
      for (const id of sightings.keys()) {
        if (!seen.has(id)) {
          sightings.delete(id);
        }
      }
    }

    for (const [key, release] of releases) {
      if (needed?.has(key)) {
        continue;
      }

      releases.delete(key);
      release();
    }

    for (const changed of running) {
      changed();
    }
  }

  function fixesOf(record: ActivityRecordLike): Fixes | undefined {
    const { id } = record;
    const held = live?.get(id);
    if (held === undefined) {
      return undefined;
    }

    const version = store.snapshot();
    const previous = held.catalog;
    if (previous?.version === version) {
      return previous.fixes;
    }

    const items = projectProblemFixes(held.proposal, store.items(held.proposal.target));
    if (
      previous?.items.length === items.length &&
      previous.items.every(
        (item, index) => item.descriptor === items[index].descriptor && store.current(item),
      )
    ) {
      previous.version = version;
      return previous.fixes;
    }

    const fixes =
      items.length === 0
        ? undefined
        : items.map((item) => {
            const disabledReason = held.disabledReason ?? item.disabledReason;
            const current = (): boolean => {
              if (
                disabledReason !== undefined ||
                live?.get(id) !== held ||
                feed.getError() !== undefined ||
                !store.current(item)
              ) {
                return false;
              }

              const { pluginID, route } = held.proposal.target;
              if (
                loadOf(ownerOf(pluginID)) !== held.load ||
                !connectionReady(pluginID, route.connection)
              ) {
                return false;
              }

              const record = feed.getSnapshot().find((entry) => entry.id === id);
              const proposal =
                record?.alert?.occurrences === held.occurrences
                  ? problemProposal(record)
                  : undefined;
              return proposal !== undefined && sameProblemProposal(held.proposal, proposal);
            };

            return {
              label: item.descriptor.label,
              disabledReason,
              destructive: item.descriptor.effect === 'destructive',
              run: () => {
                if (!current()) {
                  return;
                }

                triggerAction(runner, item, {
                  current,
                  watch: (changed) => addListener(running, changed),
                });
              },
            };
          });
    held.catalog = { version, items, fixes };
    return fixes;
  }

  return {
    sync,
    fixesOf,
    stop: () => {
      live = undefined;
      for (const changed of running) {
        changed();
      }

      running.clear();
      for (const release of releases.values()) {
        release();
      }

      releases.clear();
    },
  };
}

/** Keeps both tools current without polling. Detaching releases all retained catalogs. */
export function attachPanelTools({
  plugins,
  connections,
  feed,
  problems,
  operations,
  resolve,
  extensions,
  actions,
  problemActionOwners = createProblemActionOwners(),
}: PanelToolsDeps): () => void {
  const fixes =
    actions === undefined
      ? undefined
      : problemActions(actions, { plugins, feed }, problemActionOwners);
  let syncingAlerts = false;
  let stopped: ReturnType<typeof pluginConditions> = [];
  const syncPlugins = (): void => {
    stopped = pluginConditions(plugins.getSnapshot(), stopped);
    problems.publish('plugins', stopped);
  };

  const syncAlerts = (): void => {
    // Releasing a catalog can synchronously notify the action host. Publish the completed reconciliation once.
    if (syncingAlerts) {
      return;
    }

    syncingAlerts = true;
    try {
      const records = feed.getSnapshot();
      fixes?.sync(records);
      const offered = new Map<string, Fixes>();
      for (const record of records) {
        const of = record.alert?.state === 'firing' ? fixes?.fixesOf(record) : undefined;
        if (of !== undefined) {
          offered.set(record.id, of);
        }
      }

      problems.fixes(offered);
    } finally {
      syncingAlerts = false;
    }
  };

  // The feed says the service could not be observed with a sentence: the one condition of the host that says so is true for as long as the sentence is there.
  const syncActivity = (): void => {
    problems.publish('activity', activityConditions(feed.getError(), resolve));
  };

  const syncExtensions = (): void => {
    problems.publish(
      'extensions',
      extensions === undefined
        ? []
        : extensionConditions(
            extensions.refusals(),
            extensions.diagnostics.getSnapshot(),
            (id) => extensions.sourceName(id) ?? resolve.plugin(id).name,
          ),
    );
  };

  // A plugin's name or a connection's changed: every row that names one is made again.
  const renamed = (): void => {
    syncAlerts();
    problems.renamed();
    operations.refresh();
  };

  syncPlugins();
  syncAlerts();
  syncActivity();
  syncExtensions();
  const stops = [
    problems.attach(),
    plugins.subscribe(() => {
      syncPlugins();
      syncExtensions();
      renamed();
    }),
    connections?.subscribe(renamed),
    extensions?.subscribeCatalogue(syncExtensions),
    extensions?.diagnostics.subscribe(syncExtensions),
    actions?.subscribe(syncAlerts),
    feed.subscribe(() => {
      syncAlerts();
      syncActivity();
    }),
    operations.attach(),
  ];
  return () => {
    for (const stop of stops) {
      stop?.();
    }

    fixes?.stop();
  };
}

/**
 * What the tool tabs carry: the Problems tab how many are open, the Operations tab a dot for an unread failure (ch16 S114). One object for the window: its `of` answers the model's own badge, which keeps its
 * identity while it says the same, and a tab is told whenever either model changes and renders when its own badge did.
 */
export function badgesOf(
  problems: Pick<HostProblems, 'getSnapshot' | 'subscribe'>,
  operations: Operations,
): ToolBadges {
  return {
    subscribe: (listener) => {
      const stopProblems = problems.subscribe(listener);
      const stopOperations = operations.subscribe(listener);
      return () => {
        stopProblems();
        stopOperations();
      };
    },
    of: (tool) =>
      tool === PROBLEMS_TOOL_ID
        ? problems.getSnapshot().badge
        : tool === OPERATIONS_TOOL_ID
          ? operations.getSnapshot().badge
          : undefined,
  };
}

/**
 * What the person is told when the host did not stop a task they asked it to stop (S84: Cancel never claims more than the producer did): an error notice of the host, which stays until they have seen it, as every error does (S78). While the
 * work is still running (`running`, read after the row was made again from the feed's latest record) it says so, with a Retry that asks again, which is the model's and puts the row back to `requested`. Once the work has ended there is
 * nothing to stop, and nothing is said: its row says how it ended. The words are the host's own: nothing
 * of the error's text is drawn (the host's refusals are plain Go errors whose text holds what the producer wrote).
 */
export function cancelFailed(
  store: NoticesStore,
  { title, error, running, retry }: CancelFailure,
): void {
  if (!running) {
    return;
  }

  console.error(`[operations] the host did not cancel "${title}"`, error);
  store.notify({
    severity: 'error',
    title: `Couldn't cancel ${title}`,
    detail: 'The work is still running.',
    initiator: 'user',
    actions: [{ id: 'again', label: 'Retry', icon: 'refresh', primary: true, run: retry }],
  });
}

/** Says that the question of an operation could not be brought to the front. */
export function questionNotShown(
  store: NoticesStore,
  title: string,
  another?: AnotherQuestion,
): void {
  if (another !== undefined) {
    store.notify({
      severity: 'info',
      title: 'Another question is open',
      detail: another.title === undefined ? undefined : `“${another.title}”`,
      initiator: 'user',
      actions:
        another.answer === undefined
          ? []
          : [{ id: 'answer', label: 'Answer', primary: true, run: another.answer }],
    });
    return;
  }

  store.notify({
    severity: 'warning',
    title: `Couldn't show the question of ${title}`,
    detail: 'It may have been answered.',
    initiator: 'user',
  });
}

export type SubjectOpenerDeps = {
  readonly tabs: Pick<TabsStore, 'open'>;
  /** The address of the page that shows one resource, where the window has one (`resources.ts`). */
  readonly resourceRoute: (resource: LinkedResource) => Route | undefined;
  /** `home` is where a plugin's first page is asked of; `availability`, why the host cannot serve a route (the words it would refuse an open of a plugin it does not have with). */
  readonly contributions: Pick<Contributions, 'home' | 'availability'>;
  /** Absent: the window has no connection data, and a row about a connection opens nothing. */
  readonly connections: { readonly actions: Pick<ConnectionActions, 'go'> } | undefined;
  /** Where a choice that could not open its page says why: the window's notices, which a cancel that failed is told to as well. */
  readonly notices: Pick<NoticesStore, 'notify'>;
  /** What the person calls what a row is about, for the notice: the connection's name, else its plugin's. */
  readonly resolve: SourceResolver;
  readonly platform: 'mac' | 'other';
};

/**
 * What choosing a row of Problems or Operations does (ch16 S121: "Open {target}"): it goes to the thing the row is about, by the open model's rules, and the modifiers of the click or key pick the disposition as they do for a link. A
 * plugin is opened at its own first page, which says what happened to it and offers the Retry when it did not start; a connection is chosen the way Home and the picker choose one (`../connections/actions.ts`): the host starts it first and
 * only a connection that is connected is routed to. A row whose subject cannot be opened is not a dead button: the choice is told in a notice of the host, an error that names what the button named (`Open north`: `Couldn't open north`)
 * and says why in a sentence made for the person, with no Retry. For a connection that is the refusal of the actions (it did not start, its plugin is not available now, the open model refused the page, the tab it would replace has unsaved
 * changes). For a plugin the window does not have (uninstalled or turned off while a record of it remained: an alert, a task of its history) it is what the host says of a route it cannot serve (`availability`), asked of the host and written
 * nowhere here. `source` names the tool in the tab model's record of where an open came from.
 */
export function subjectOpener(
  {
    tabs,
    resourceRoute,
    contributions,
    connections,
    notices,
    resolve,
    platform,
  }: SubjectOpenerDeps,
  source: string,
): OpenSubject {
  /** Tells that what the button named could not be opened, with the sentence it was given when it was given one. */
  const refused = (
    subject: Exclude<Subject, { readonly kind: 'host' | 'resource' }>,
    detail: string | undefined,
  ): void => {
    const name =
      (subject.kind === 'connection'
        ? resolve.connection(subject.plugin, subject.connection)
        : undefined) ?? resolve.plugin(subject.plugin).name;
    notices.notify({
      severity: 'error',
      title: `Couldn't open ${name}`,
      detail,
      initiator: 'user',
    });
  };

  return (subject, event) => {
    const how = dispositionOf(event, { platform });
    if (subject.kind === 'host') {
      // A page of the host is always there to open: the tab model's own rules (smart open, a singleton page shown where it is) decide where.
      tabs.open(
        {
          route: { plugin: HOST_PLUGIN, contribution: subject.page, params: subject.params ?? {} },
        },
        { how, source },
      );
      return;
    }

    if (subject.kind === 'resource') {
      const { plugin, connection, address } = subject;
      const route = resourceRoute({ plugin, connection, reference: { address } });
      if (route === undefined) {
        notices.notify({
          severity: 'error',
          title: `Couldn't open ${address.id}`,
          detail: 'No page shows this resource.',
          initiator: 'user',
        });
      } else {
        tabs.open({ route }, { how, source });
      }

      return;
    }

    if (subject.kind === 'connection') {
      void connections?.actions
        .go(subject.plugin, subject.connection, { how, source })
        .then((result) => {
          if (!result.ok && !result.cancelled && !result.told) {
            refused(subject, result.reason);
          }
        });
      return;
    }

    const home = contributions.home?.(subject.plugin);
    if (home === undefined) {
      // The window holds no page of the plugin. The host says why in its own words, the ones it would refuse an open of it with.
      const verdict = contributions.availability?.({
        plugin: subject.plugin,
        contribution: HOME_PAGE,
        params: {},
      });
      refused(
        subject,
        verdict === undefined || verdict.state === 'available' ? undefined : verdict.reason,
      );
      return;
    }

    tabs.open({ route: home }, { how, source });
  };
}
