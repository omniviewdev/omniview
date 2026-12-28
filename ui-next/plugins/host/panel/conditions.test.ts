import { describe, expect, it } from 'vitest';
import type { SourceResolver } from '../../../shell/panel/activity';
import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { incompatibleFailure, unloadedFailure, type LoadFailure } from '../../loader/failure';
import { activityConditions, extensionConditions, pluginConditions } from './conditions';
import type { CatalogueEntry, ExtensionRefusals } from '../extensions/extensionAuthority';
import type {
  ExtensionDiagnosticsSnapshot,
  ExtensionRecord,
} from '../extensions/extensionDiagnostics';
import type { PluginEntry } from '../../loader/pluginStore';

// What the window alone knows is wrong, as the rows it publishes (ch16 S74, S121): the plugins the window could not keep running, an activity service it cannot observe, and the
// extensions that cannot do what they declare. The source states the fact and the function only words it: a plugin that is starting again is not a problem. Invented names throughout: the host knows no plugin.

const contribution: ContributionV1 = {
  plugin: { name: 'Alpha Cloud' },
  sidebar: { label: 'Alpha Cloud', title: 'Alpha Cloud', nodes: [] },
  pages: {},
  home: 'items',
};

const failed = (id: string, name: string, failure: LoadFailure): PluginEntry => ({
  id,
  name,
  phase: 'failed',
  failure,
});
const loading = (id: string, name: string): PluginEntry => ({ id, name, phase: 'loading' });
const ready = (id: string, name: string): PluginEntry => ({
  id,
  name,
  phase: 'ready',
  contribution,
});

describe('pluginConditions: the plugins that could not be kept running', () => {
  const INCOMPATIBLE = incompatibleFailure({
    pluginProtocol: 3,
    accepted: { oldest: 1, newest: 2 },
  });
  const CASES: ReadonlyArray<readonly [string, LoadFailure, string]> = [
    ['its process stopped', unloadedFailure('crashed'), 'Stopped'],
    ['it did not start', unloadedFailure('failed'), 'Did not start'],
    ['it took too long to start', unloadedFailure('timeout'), 'Timed out'],
    ['the host refused it for its protocol', INCOMPATIBLE, 'Update required'],
    [
      'its interface could not be read',
      { kind: 'missing', message: "The plugin's interface could not be read." },
      'Did not load',
    ],
    [
      'its interface failed to start',
      { kind: 'broken', message: "The plugin's interface failed to start." },
      'Did not load',
    ],
    [
      'its interface took too long to load',
      { kind: 'timeout', message: 'The plugin took too long to load.' },
      'Did not load',
    ],
    [
      'its interface was built for another version',
      {
        kind: 'incompatible',
        message: 'This plugin was built for another version of the app. Update it.',
      },
      'Did not load',
    ],
    [
      'its interface is not one this version understands',
      {
        kind: 'contract',
        message: 'This plugin does not describe its pages in a way this version understands.',
      },
      'Did not load',
    ],
  ];

  it.each(CASES)(
    'is an error when %s, worded as the plugin list words it (%s)',
    (_what, failure, caption) => {
      expect(pluginConditions([failed('alpha', 'Alpha Cloud', failure)])).toEqual([
        {
          key: 'plugin:alpha',
          severity: 'error',
          label: caption,
          title: `Alpha Cloud: ${failure.message}`,
          source: { id: 'alpha', name: 'Alpha Cloud' },
          target: 'Alpha Cloud',
          subject: { kind: 'plugin', plugin: 'alpha' },
        },
      ]);
    },
  );

  // Each case that is NOT a problem is listed beside one that is (a control), so a list that says nothing at all cannot pass for the rule, and an adapter that counts the case fails by listing it.
  it('is not a problem while the plugin is starting again: the host is bringing it back, and nothing has failed', () => {
    const conditions = pluginConditions([
      failed('alpha', 'Alpha Cloud', unloadedFailure('reloaded')),
      failed('beta', 'Beta Cloud', unloadedFailure('crashed')),
    ]);
    expect(conditions.map((condition) => condition.key)).toEqual(['plugin:beta']);
  });

  it('is not a problem while the plugin loads, nor when it is ready', () => {
    const conditions = pluginConditions([
      loading('alpha', 'Alpha Cloud'),
      ready('beta', 'Beta Cloud'),
      failed('gamma', 'Gamma Cloud', unloadedFailure('crashed')),
    ]);
    expect(conditions.map((condition) => condition.key)).toEqual(['plugin:gamma']);
  });

  it('lists the faulted plugins of a window and no other, in the order the store lists them', () => {
    const conditions = pluginConditions([
      ready('a', 'A'),
      failed('b', 'B', unloadedFailure('crashed')),
      loading('c', 'C'),
      failed('d', 'D', unloadedFailure('reloaded')),
      failed('e', 'E', unloadedFailure('timeout')),
    ]);
    expect(conditions.map((condition) => condition.key)).toEqual(['plugin:b', 'plugin:e']);
    expect(conditions.map((condition) => condition.label)).toEqual(['Stopped', 'Timed out']);
  });

  it('says nothing when there is no plugin', () => {
    expect(pluginConditions([])).toEqual([]);
  });

  it('names the plugin by what the store calls it, its id staying the id of its page', () => {
    const [condition] = pluginConditions([
      failed('acme-1', 'Acme Plugin', unloadedFailure('crashed')),
    ]);
    expect(condition?.source).toEqual({ id: 'acme-1', name: 'Acme Plugin' });
    expect(condition?.subject).toEqual({ kind: 'plugin', plugin: 'acme-1' });
    expect(condition?.title).toBe(
      "Acme Plugin: The plugin process stopped unexpectedly, so its pages can't load data.",
    );
  });
});

describe('activityConditions: an activity service that could not be observed', () => {
  // The alerts of the plugins come through the activity service. A read of it that failed holds no record, as a read of no activity does not, so the failure is a condition of its own, the host's: nothing is known of the alerts
  // and the tasks while it stands, and it goes the moment the feed says the service can be observed again.
  const SENTENCE = 'The activity service did not answer.';
  const resolver: SourceResolver = {
    plugin: (id) =>
      id === undefined || id === '' ? { id: 'host', name: 'Omniview' } : { id, name: id },
    connection: () => undefined,
  };

  it('says nothing while the service can be observed', () => {
    expect(activityConditions(undefined, resolver)).toEqual([]);
  });

  it('is one warning when it cannot: the label says what is not available, the sentence is the title, and there is no target and no page to open', () => {
    expect(activityConditions(SENTENCE, resolver)).toEqual([
      {
        key: 'activity:unavailable',
        severity: 'warning',
        label: "Activity isn't available",
        title: SENTENCE,
        source: { id: 'host', name: 'Omniview' },
        target: undefined,
        subject: undefined,
      },
    ]);
  });

  it("is the host's own source as the resolver says it, as an alert that names no plugin is: the adapter names no host of its own", () => {
    const named: SourceResolver = {
      ...resolver,
      plugin: () => ({ id: 'the-host', name: 'The Host' }),
    };
    expect(activityConditions(SENTENCE, named)[0]?.source).toEqual({
      id: 'the-host',
      name: 'The Host',
    });
  });

  it('keeps its key whatever the sentence is, so the row is the same row while the failure is told in other words', () => {
    expect(activityConditions('The first sentence.', resolver)[0]?.key).toBe(
      activityConditions('The second sentence.', resolver)[0]?.key,
    );
  });

  it("words the sentence as a connection's reason is worded: without the space around it, and as the label alone when there is none", () => {
    expect(activityConditions(`  ${SENTENCE}\n`, resolver)[0]?.title).toBe(SENTENCE);
    expect(activityConditions('', resolver)[0]?.title).toBe("Activity isn't available");
    expect(activityConditions('  \n ', resolver)[0]?.title).toBe("Activity isn't available");
  });
});

describe('extensionConditions: extensions that cannot do what they declare', () => {
  // The authority's refusals and the diagnostics say what is wrong and in whose words; the adapter only chooses which of it is a problem and about whom. Waiting, turned off and over the limit are states of the Extensions page, not problems.
  const names: Record<string, string> = { bad: 'Bad Plugin', peer: 'Peer Tools' };
  const name = (id: string) => names[id] ?? id;
  const entry = (offer = 'peer/detail', sentence = ''): CatalogueEntry => ({
    point: 'owner/tabs',
    offer,
    label: 'Detail',
    state: 'refused',
    sentence,
  });
  const refusals = (
    offers: readonly CatalogueEntry[] = [],
    refused: ReadonlyArray<readonly [string, string]> = [],
    newer: ReadonlyArray<readonly [string, string]> = [],
  ): ExtensionRefusals => ({
    refusedSources: new Map(refused),
    refusedOffers: offers,
    newer: new Map(newer),
  });
  const record = (patch: Partial<ExtensionRecord> = {}): ExtensionRecord => ({
    key: 'owner/tabs|peer/detail',
    point: 'owner/tabs',
    offer: 'peer/detail',
    timings: {},
    ...patch,
  });
  const diagnostics = (...records: readonly ExtensionRecord[]): ExtensionDiagnosticsSnapshot => ({
    records: new Map(records.map((r) => [r.key, r])),
    failures: 0,
  });
  const about = {
    source: { id: 'peer', name: 'Peer Tools' },
    target: 'Peer Tools',
    subject: { kind: 'plugin', plugin: 'peer' },
  };

  it('is a warning for a plugin in development that this Omniview loads only in part, with what was left out and why', () => {
    expect(
      extensionConditions(
        refusals(
          [],
          [],
          [['peer', 'Left out: offers.pulse.kind (kind of offer "pulse": expected item)']],
        ),
        diagnostics(),
        name,
      ),
    ).toEqual([
      {
        key: 'extension:part:peer',
        severity: 'warning',
        label: 'Extensions in part',
        title: 'Peer Tools: Left out: offers.pulse.kind (kind of offer "pulse": expected item)',
        ...about,
      },
    ]);
  });

  it('is an error for a plugin whose manifest the host refused, worded with its name and the host’s sentence', () => {
    expect(
      extensionConditions(
        refusals([], [['bad', 'extensions.v2.json could not be read.']]),
        diagnostics(),
        name,
      ),
    ).toEqual([
      {
        key: 'extension:source:bad',
        severity: 'error',
        label: 'Extensions refused',
        title: "Bad Plugin's extensions were refused: extensions.v2.json could not be read.",
        source: { id: 'bad', name: 'Bad Plugin' },
        target: 'Bad Plugin',
        subject: { kind: 'plugin', plugin: 'bad' },
      },
    ]);
  });

  it('is a warning for each offer built for another definition than its owner declares, about the plugin that offers it', () => {
    const one = 'Peer Tools › Detail was built for owner/item@2; Owner now declares owner/item@1.';
    const other = 'Peer Tools › Other was built for owner/item@2; Owner now declares owner/item@1.';
    expect(
      extensionConditions(
        refusals([entry('peer/detail', one), entry('peer/other', other)]),
        diagnostics(),
        name,
      ),
    ).toEqual([
      {
        key: 'extension:edge:owner/tabs|peer/detail',
        severity: 'warning',
        label: 'Extension incompatible',
        title: one,
        ...about,
      },
      {
        key: 'extension:edge:owner/tabs|peer/other',
        severity: 'warning',
        label: 'Extension incompatible',
        title: other,
        ...about,
      },
    ]);
  });

  it('is an error for an offer whose last step failed, and a warning for one that was slow, each with the sentence the diagnostics worded', () => {
    const failure = {
      stage: 'render',
      sentence: 'Peer Tools › Detail failed in Owner › Detail tabs: boom',
      message: 'boom',
      at: 1,
    } as const;
    const slow = {
      stage: 'load',
      ms: 1400,
      sentence: 'Peer Tools › Detail took 1,400 ms to load in Owner › Detail tabs.',
    } as const;
    expect(extensionConditions(refusals(), diagnostics(record({ failure, slow })), name)).toEqual([
      {
        key: 'extension:failed:owner/tabs|peer/detail',
        severity: 'error',
        label: 'Extension failed',
        title: failure.sentence,
        ...about,
      },
      {
        key: 'extension:slow:owner/tabs|peer/detail',
        severity: 'warning',
        label: 'Slow extension',
        title: slow.sentence,
        ...about,
      },
    ]);
  });

  it('says nothing when nothing is refused and a record has only timings', () => {
    expect(
      extensionConditions(refusals(), diagnostics(record({ timings: { render: 4 } })), name),
    ).toEqual([]);
  });

  it('keeps a key for the binding and not its generation, so the same fault is the same row', () => {
    const failure = { stage: 'render', sentence: 'First.', message: 'First.', at: 1 } as const;
    const first = extensionConditions(refusals(), diagnostics(record({ failure })), name);
    const again = extensionConditions(
      refusals(),
      diagnostics(record({ failure: { ...failure, sentence: 'Other words.', at: 2 } })),
      name,
    );
    expect(first.map((c) => c.key)).toEqual(again.map((c) => c.key));
  });
});
