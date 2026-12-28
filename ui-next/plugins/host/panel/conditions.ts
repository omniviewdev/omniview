import type { SourceResolver } from '../../../shell/panel/activity';
import type { Condition } from '../../../shell/panel/problems';
import { failureWords } from '../../loader/failure';
import type { ExtensionRefusals } from '../extensions/extensionAuthority';
import type { ExtensionDiagnosticsSnapshot } from '../extensions/extensionDiagnostics';
import type { PluginEntry } from '../../loader/pluginStore';

// What the window alone knows is wrong (ch16 S74, S121). Each is a pure function of what the window already holds: the host calls it whenever its source says it changed and
// publishes the list to the host's registry under the function's own name, which replaces what was published under it. The source states the fact and these functions only word it, so nothing here guesses: a plugin that
// is starting again is not a problem (nothing failed). Keys are prefixed with the source's own word, so two sources never say one key. The host knows no plugin: every name comes from the stores. The connections that
// failed, the alerts and the linked plugins' problems are the registry's own.

/**
 * The plugins the window could not keep running: the entries that are failed and whose failure `failureWords` says is a fault. A plugin that is `reloaded` is starting again, and one that is loading or ready has no
 * fault, so none of them begins a row. A row of `before` stays as it was while its plugin is being started again: nothing has healed until it runs, and a start that fails goes on in the same row. The row is about the plugin and goes to its own page (the one that says what happened and offers the Retry).
 */
export function pluginConditions(
  entries: readonly PluginEntry[],
  before: readonly Condition[] = [],
): readonly Condition[] {
  const conditions: Condition[] = [];
  for (const entry of entries) {
    const words = entry.phase === 'failed' ? failureWords(entry.failure) : undefined;
    if (entry.phase !== 'failed' || words?.faulted !== true) {
      const held =
        entry.phase === 'ready'
          ? undefined
          : before.find((row) => row.key === `plugin:${entry.id}`);
      if (held !== undefined) {
        conditions.push(held);
      }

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

/** The label of the one condition that the activity service's own failure is: the Condition column's word, which the tool's cell cuts when it must. */
const ACTIVITY_UNAVAILABLE = "Activity isn't available";

/**
 * The failure to observe the host's activity service, as a condition of the host. The alerts of the plugins and their tasks come through that service, and a read of it that failed holds no record, as a read of no activity does not:
 * without this the two look alike and the tools say "no problems" for a window that knows nothing. The producer (the runtime's provider, through the feed) states the fact and `error` is its sentence, so the condition is true for
 * exactly as long as the sentence is there and goes the moment the feed has none (S74). It is a warning (nothing is broken that this window can name; what it knows is not complete), has no target and no page of its own, and is the
 * host's source as the resolver says it, as an alert that names no plugin is. One key for every sentence, so it is one row while the failure is told in other words. The sentence is worded as a connection's reason is: without the space
 * around it, and as the label alone when there is none.
 */
export function activityConditions(
  error: string | undefined,
  resolve: SourceResolver,
): readonly Condition[] {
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
export function extensionConditions(
  refusals: ExtensionRefusals,
  d: ExtensionDiagnosticsSnapshot,
  name: (id: string) => string,
): readonly Condition[] {
  const about = (id: string): Pick<Condition, 'source' | 'target' | 'subject'> => {
    const plugin = name(id);
    return {
      source: { id, name: plugin },
      target: plugin,
      subject: { kind: 'plugin', plugin: id },
    };
  };

  const contributor = (offer: string): string => offer.slice(0, offer.indexOf('/'));
  const conditions: Condition[] = [];
  for (const [id, sentence] of refusals.refusedSources) {
    conditions.push({
      key: `extension:source:${id}`,
      severity: 'error',
      label: 'Extensions refused',
      title: `${name(id)}'s extensions were refused: ${sentence}`,
      ...about(id),
    });
  }

  for (const [id, sentence] of refusals.newer) {
    conditions.push({
      key: `extension:part:${id}`,
      severity: 'warning',
      label: 'Extensions in part',
      title: `${name(id)}: ${sentence}`,
      ...about(id),
    });
  }

  for (const entry of refusals.refusedOffers) {
    conditions.push({
      key: `extension:edge:${entry.point}|${entry.offer}`,
      severity: 'warning',
      label: 'Extension incompatible',
      title: entry.sentence,
      ...about(contributor(entry.offer)),
    });
  }

  for (const record of d.records.values()) {
    if (record.failure) {
      conditions.push({
        key: `extension:failed:${record.key}`,
        severity: 'error',
        label: 'Extension failed',
        title: record.failure.sentence,
        ...about(contributor(record.offer)),
      });
    }

    if (record.slow) {
      conditions.push({
        key: `extension:slow:${record.key}`,
        severity: 'warning',
        label: 'Slow extension',
        title: record.slow.sentence,
        ...about(contributor(record.offer)),
      });
    }
  }

  return conditions;
}
