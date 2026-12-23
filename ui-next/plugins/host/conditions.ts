import { subjectOf, type ActivityRecordLike, type ActivitySeverity, type SourceResolver } from '../../shell/panel/activity';
import type { Condition, Severity } from '../../shell/panel/problems';
import type { DevPlugin } from '../../shell/dev-plugins-page';
import { problemRows } from '../../shell/dev-plugins-page/core/model';
import { PAGE as DEV_PLUGINS, toolWord } from '../../shell/dev-plugins-page/core/words';
import { failureWords } from '../loader/failure';
import { faceOf, type ConnectionState, type ConnectionsState } from './connections';
import type { ExtensionRefusals } from './extensionAuthority';
import type { ExtensionDiagnosticsSnapshot } from './extensionDiagnostics';
import type { PluginEntry } from './pluginStore';

// The producers of the Problems tool that exist today, as the conditions they state (ch16 S74, S94, S121; docs/ui-next/status/PT1.md, section 3). Each is a pure function of what the window already holds: the host calls it
// whenever its source says it changed and gives the list to `problems.set(producer, list)`, which replaces what that producer said. The PRODUCER states the fact and these functions only word it, so nothing here guesses:
// a plugin that is starting again is not a problem (nothing failed), a connection that is not connected is not one either (disconnected is a normal idle state, S94), and an alert whose plugin stopped reporting is neither
// hidden nor claimed to be true. Keys are prefixed with the producer's own word, so two producers never say one key. The host knows no plugin: every name comes from the stores.

/**
 * The plugins the window could not keep running: the entries that are failed and whose failure `failureWords` says is a fault. A plugin that is `reloaded` is starting again, and one that is loading or ready has no
 * fault, so none of them is listed. The row is about the plugin and goes to its own page (the one that says what happened and offers the Retry).
 */
export function pluginConditions(entries: readonly PluginEntry[]): readonly Condition[] {
  const conditions: Condition[] = [];
  for (const entry of entries) {
    if (entry.phase !== 'failed') {
      continue;
    }

    const words = failureWords(entry.failure);
    if (!words.faulted) {
      continue;
    }

    conditions.push({
      key: `plugin:${entry.id}`,
      severity: 'error',
      label: words.caption,
      title: `${entry.name}: ${entry.failure.message}`,
      source: { id: entry.id, name: entry.name },
      target: entry.name,
      subject: { kind: 'plugin', plugin: entry.id },
    });
  }

  return conditions;
}

/**
 * How bad each state of a connection is. The three that are not a failure have none: `connected` is well, `connecting` is on its way, and `disconnected` is a normal idle state, never counted or shown as a problem (S94: "27
 * disconnected" was permanent noise). A start that needs the person to sign in is a warning, because only they can fix it and nothing is broken; the others are errors.
 */
const CONNECTION_SEVERITY: Readonly<Record<ConnectionState, Severity | undefined>> = {
  connected: undefined,
  connecting: undefined,
  disconnected: undefined,
  unauthorized: 'warning',
  forbidden: 'error',
  certificate: 'error',
  unreachable: 'error',
  failed: 'error',
};

/**
 * The connections whose start failed, by the class of the failure (the host's words: "Not responding", "Connection failed", "Access denied", "Needs sign-in"). The key is the pair of the plugin and the connection's key as one
 * JSON text, so a plugin id and a key that run together are still two conditions. The sentence is the connection's name and the host's one safe line about the failure, or the state's word when the host gave none. The row
 * is about the connection and goes to it, started the way Home and the picker start one.
 */
export function connectionConditions(state: ConnectionsState, pluginName: (id: string) => string): readonly Condition[] {
  const conditions: Condition[] = [];
  for (const connection of state.connections) {
    const severity = CONNECTION_SEVERITY[connection.state];
    if (severity === undefined) {
      continue;
    }

    const { word } = faceOf(connection.state);
    const reason = connection.reason?.trim();
    conditions.push({
      key: `connection:${JSON.stringify([connection.plugin, connection.key])}`,
      severity,
      label: word,
      title: `${connection.name}: ${reason === undefined || reason === '' ? word : reason}`,
      source: { id: connection.plugin, name: pluginName(connection.plugin) },
      target: connection.name,
      subject: { kind: 'connection', plugin: connection.plugin, connection: connection.key },
    });
  }

  return conditions;
}

/** An alert's severity as the tool counts it: a success that fires is information. */
const ALERT_SEVERITY: Readonly<Record<ActivitySeverity, Severity>> = { error: 'error', warning: 'warning', info: 'info', success: 'info' };

/** The label of an alert the host does not know to be true any more. */
const NOT_CONFIRMED = 'Not confirmed';

/**
 * The alerts that plugins report through the activity service, which keeps them by the plugin's own key (the SDK's `Alert`): the ones that are FIRING are conditions, worded by the alert's own title and message; the ones that
 * RESOLVED are not (a condition goes when it stops being true); and the ones that are UNKNOWN are shown as "Not confirmed", as a warning whatever their severity was. The host turns a firing alert unknown when its plugin's
 * process is lost, so it does not know that the alert is still true and says so, in a sentence that names the plugin, instead of hiding what may well be true or claiming it is. A task and a message are never a condition. The
 * row is about the connection when the window knows it and goes to it, else to the plugin; a record of the host's own work names no plugin and has no page.
 */
export function alertConditions(records: readonly ActivityRecordLike[], resolve: SourceResolver, fixesOf?: (record: ActivityRecordLike) => Condition['fixes']): readonly Condition[] {
  const conditions: Condition[] = [];
  for (const record of records) {
    if (record.kind !== 'alert' || record.alert === undefined || record.alert.state === 'resolved') {
      continue;
    }

    const { pluginID, connectionID } = record.source;
    const plugin = resolve.plugin(pluginID);
    const { title, message } = record.presentation;
    const firing = record.alert.state === 'firing';
    const fixes = firing ? fixesOf?.(record) : undefined;
    conditions.push({
      key: `alert:${record.id}`,
      severity: firing ? ALERT_SEVERITY[record.severity] : 'warning',
      label: firing ? title : NOT_CONFIRMED,
      title: firing ? (message === undefined || message === '' ? title : `${title}. ${message}`) : `${title}. ${plugin.name} is not reporting, so it is not known whether this is still true.`,
      source: { id: plugin.id, name: plugin.name },
      target: pluginID === undefined || pluginID === '' || connectionID === undefined ? undefined : resolve.connection(pluginID, connectionID),
      subject: subjectOf(record.source, resolve),
      ...(fixes === undefined ? {} : { fixes }),
    });
  }

  return conditions;
}

/** The label of the one condition that the activity service's own failure is: the Condition column's word, which the tool's cell cuts when it must. */
const ACTIVITY_UNAVAILABLE = 'Activity isn\'t available';

/**
 * The failure to observe the host's activity service, as a condition of the host. The alerts of the plugins and their tasks come through that service, and a read of it that failed holds no record, as a read of no activity does not:
 * without this the two look alike and the tools say "no problems" for a window that knows nothing. The producer (the runtime's provider, through the feed) states the fact and `error` is its sentence, so the condition is true for
 * exactly as long as the sentence is there and goes the moment the feed has none (S74). It is a warning (nothing is broken that this window can name; what it knows is not complete), has no target and no page of its own, and is the
 * host's source as the resolver says it, as an alert that names no plugin is. One key for every sentence, so it is one row while the failure is told in other words. The sentence is worded as a connection's reason is: without the space
 * around it, and as the label alone when there is none.
 */
export function activityConditions(error: string | undefined, resolve: SourceResolver): readonly Condition[] {
  if (error === undefined) {
    return [];
  }

  const host = resolve.plugin(undefined);
  const sentence = error.trim();
  return [
    {
      key: 'activity:unavailable',
      severity: 'warning',
      label: ACTIVITY_UNAVAILABLE,
      title: sentence === '' ? ACTIVITY_UNAVAILABLE : sentence,
      source: { id: host.id, name: host.name },
      target: undefined,
      subject: undefined,
    },
  ];
}

/**
 * The extensions that cannot do what they declare (EX4), as the conditions that say so, each worded with the names of `<plugin>/<offer>` and its `<owner>/<point>` and each about the plugin that offers it, which is where choosing the row goes: a plugin whose manifest the host
 * refused (an error); an offer built against another definition than its owner's (a warning, one row for each such offer; the authority holds a point only while its owner runs, so an owner that stopped is not a reason to be told); an offer whose last step failed (an error,
 * until a later one completes); and one that was slow to load or to render (a warning, until a later one is not). Waiting, turned off and over the limit are states of the Extensions page and not problems. The keys name the binding and not its generation, so a rebuilt offer that
 * still fails is the same row, and one that works is gone. It reads the authority's refusals, the cheap part of its catalogue, and its diagnostics, and takes the sentences as they are: nothing of a plugin is worded here but the names `name` gives.
 */
export function extensionConditions(refusals: ExtensionRefusals, d: ExtensionDiagnosticsSnapshot, name: (id: string) => string): readonly Condition[] {
  const about = (id: string): Pick<Condition, 'source' | 'target' | 'subject'> => {
    const plugin = name(id);
    return { source: { id, name: plugin }, target: plugin, subject: { kind: 'plugin', plugin: id } };
  };

  const contributor = (offer: string): string => offer.slice(0, offer.indexOf('/'));
  const conditions: Condition[] = [];
  for (const [id, sentence] of refusals.refusedSources) {
    conditions.push({ key: `extension:source:${id}`, severity: 'error', label: 'Extensions refused', title: `${name(id)}'s extensions were refused: ${sentence}`, ...about(id) });
  }

  for (const [id, sentence] of refusals.newer) {
    conditions.push({ key: `extension:part:${id}`, severity: 'warning', label: 'Extensions in part', title: `${name(id)}: ${sentence}`, ...about(id) });
  }

  for (const entry of refusals.refusedOffers) {
    conditions.push({ key: `extension:edge:${entry.point}|${entry.offer}`, severity: 'warning', label: 'Extension incompatible', title: entry.sentence, ...about(contributor(entry.offer)) });
  }

  for (const record of d.records.values()) {
    if (record.failure) {
      conditions.push({ key: `extension:failed:${record.key}`, severity: 'error', label: 'Extension failed', title: record.failure.sentence, ...about(contributor(record.offer)) });
    }

    if (record.slow) {
      conditions.push({ key: `extension:slow:${record.key}`, severity: 'warning', label: 'Slow extension', title: record.slow.sentence, ...about(contributor(record.offer)) });
    }
  }

  return conditions;
}

/** The word a problem of a linked plugin's source is a row of Problems by: the tool that found it and how bad it is (`Go build error`, `Vite warning`), or the severity alone for a problem no tool said. */
function developmentLabel(tool: string, severity: 'error' | 'warning'): string {
  const word = toolWord(tool);
  const how = severity === 'error' ? 'error' : 'warning';
  return word === '' ? `${how.charAt(0).toUpperCase()}${how.slice(1)}` : `${word} ${how}`;
}

/**
 * What the plugins a developer linked from a checkout say is wrong with their source (the host's development service, `shell/dev-plugins-page`): each problem its build or its dev server left (a compiler's error with the place it names, a bundler's failure to
 * transform a file) is a condition of its own, worded by the problem and its place, and a plugin that failed with no problem the tools could place (its dev server did not start, its load failed) is one condition worded by the host's sentence. A problem
 * lasts as long as the tool says it does: the next build ends the compiler's, a hot update of the file ends the bundler's, so a condition goes the moment the producer stops saying it (S74). The row is about the plugin and goes to the Dev plugins page, which
 * has its output.
 */
export function devPluginConditions(plugins: readonly DevPlugin[]): readonly Condition[] {
  const conditions: Condition[] = [];
  for (const plugin of plugins) {
    const source = { id: plugin.id, name: plugin.name };
    const subject = { kind: 'host', page: DEV_PLUGINS.id } as const;
    const rows = problemRows(plugin);
    for (const [index, row] of rows.entries()) {
      const problem = plugin.problems[index];
      if (problem === undefined) {
        continue;
      }

      conditions.push({
        key: `devtools:${JSON.stringify([plugin.id, row.id])}`,
        severity: row.severity,
        label: developmentLabel(problem.source, problem.severity),
        title: `${plugin.name}: ${row.message}${row.location === undefined ? '' : ` (${row.location})`}`,
        source,
        target: plugin.name,
        subject,
      });
    }

    if (rows.length === 0 && plugin.phase === 'failed' && plugin.error !== undefined) {
      conditions.push({ key: `devtools:${JSON.stringify([plugin.id])}`, severity: 'error', label: 'Failed', title: `${plugin.name}: ${plugin.error}`, source, target: plugin.name, subject });
    }
  }

  return conditions;
}
