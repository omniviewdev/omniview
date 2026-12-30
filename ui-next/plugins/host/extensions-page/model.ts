import { timeText } from '@omniviewdev/kit';
import type { ListFilterCatalog } from '@omniviewdev/runtime/ui/pages/v1';
import { EMPTY_LIST_FILTER, type AppliedListFilter } from '../../../page/listFilters';
import { normalizeSearch } from '../../../page/view';
import type {
  CatalogueEntry,
  DeclaredExtensionPoint,
  ExtensionCatalogue,
  ExtensionSwitches,
  Selector,
  SourceInfo,
} from '../extensions/extensionAuthority';
import type { ExtensionState } from '../../../shell/plugins-page/extensionTypes';
import { pluginOf } from '../extensions/extensionDeclarations';
import type { ExtensionRecord } from '../extensions/extensionDiagnostics';
import type { RuntimeCalls } from '../extensions/extensionRuntime';
import {
  actionWord,
  factsLine,
  milliseconds,
  PLACEMENT_WORD,
  shortGeneration,
  STATE_ROLE,
  STATE_WORD,
  STATES,
} from '../../../shell/plugins-page/extensionWords';

// The Extensions page's rows (EX5b): every point a running plugin declares, grouped by its owner, with the extensions bound to it in the order the host takes them, then the extensions that wait for an owner, the plugins whose manifest was refused and the plugins that are installed and
// not running. It is a pure function of what the authority says (its catalogue, its diagnostics, the facts of each plugin's load) and what the person chose (a search, filters), so it runs nothing of any plugin and is the same for the same facts. Every sentence in it is the authority's, in the
// names of the plugins; what this adds are the host's own words for a point and a count, and the sentence cut to what a row has room for.

/** What the person asked the page to show: a search in the words of a row (its names, its IDs, its state, its sentence and its condition; a plugin is found by its name or its ID) and the filters in force. */
export type ExtensionsFilter = AppliedListFilter;

export const NO_FILTER: ExtensionsFilter = EMPTY_LIST_FILTER;

/** What the search and the filters read of one extension (or one refused plugin): the rows of the page that are counted. */
export type ExtensionSubject = {
  readonly state: ExtensionState;
  /** The plugin that adds it, by the name the page calls it. */
  readonly plugin: string;
  /** The place it is added to, as `Owner \u203a Point`. A refused plugin adds to none. */
  readonly point: string | undefined;
  /** Everything a search finds it by, in lower case. */
  readonly text: string;
};

export const EXTENSION_FILTERS = {
  fields: [
    {
      id: 'state',
      label: 'State',
      kind: 'choice',
      options: STATES.map((state) => ({
        value: state,
        label: STATE_WORD[state],
        visual: { role: STATE_ROLE[state] },
      })),
      read: (subject) => subject.state,
    },
    {
      id: 'plugin',
      label: 'Plugin',
      aliases: ['contributor'],
      description: 'The plugin that adds the extension.',
      kind: 'string',
      suggest: 'observed',
      read: (subject) => subject.plugin,
    },
    {
      id: 'point',
      label: 'Point',
      aliases: ['extension point', 'slot'],
      description: 'The place the extension is added to.',
      kind: 'string',
      suggest: 'observed',
      read: (subject) => subject.point,
    },
  ],
  primary: 'state',
  pinned: ['state'],
} satisfies ListFilterCatalog<ExtensionSubject>;

export type ServedTypes = ReadonlyMap<string, { readonly none: boolean; readonly words: string }>;

export const selectorKey = ({ provider, type }: Selector): string =>
  JSON.stringify([provider, type]);

/** A label key that a condition asks, of the objects of the types that it names, or of any where it names none. */
export type LabelAsk = { readonly label: string; readonly types: readonly Selector[] };

export const labelKey = ({ label, types }: LabelAsk): string =>
  JSON.stringify([label, types.map(selectorKey)]);

// The label is of the object in view: what its connection serves (`serves`) says nothing of that object's type.
const labelsOf = ({
  labels = [],
  objectTypes = [],
}: Pick<CatalogueEntry, 'labels' | 'objectTypes'>): LabelAsk[] =>
  labels.map((label) => ({ label, types: objectTypes }));

/** The label keys that the plugins in development name in their conditions, each once: what the page asks the host about. */
export function developedLabels(
  catalogue: ExtensionCatalogue,
  source: (plugin: string) => SourceInfo | undefined,
): readonly LabelAsk[] {
  const named = new Map<string, LabelAsk>();
  for (const entry of [
    ...catalogue.points.flatMap((point) => point.entries),
    ...catalogue.waiting,
  ]) {
    if (source(pluginOf(entry.offer))?.dev === true) {
      for (const ask of labelsOf(entry)) {
        named.set(labelKey(ask), ask);
      }
    }
  }

  return [...named.values()];
}

/** The types that the plugins in development name in their conditions, each once: what the page asks the open connections about. */
export function developed(
  catalogue: ExtensionCatalogue,
  source: (plugin: string) => SourceInfo | undefined,
): readonly Selector[] {
  const named = new Map<string, Selector>();
  for (const { offer, selectors = [] } of [
    ...catalogue.points.flatMap((point) => point.entries),
    ...catalogue.waiting,
  ]) {
    if (source(pluginOf(offer))?.dev === true) {
      for (const selector of selectors.flat()) {
        named.set(selectorKey(selector), selector);
      }
    }
  }

  return [...named.values()];
}

export type ExtensionsInput = {
  readonly catalogue: ExtensionCatalogue;
  /** The diagnostics' records, by `<point>|<offer>`: the latest time of each step and what failed or was slow. */
  readonly records: ReadonlyMap<string, ExtensionRecord>;
  /** What a person calls a plugin. */
  readonly name: (plugin: string) => string;
  /** The facts of a plugin's load, for a plugin that has a source. */
  readonly source: (plugin: string) => SourceInfo | undefined;
  /** What a plugin's code asked of its runtime since this load of it began. */
  readonly calls: (plugin: string) => Readonly<RuntimeCalls> | undefined;
  /** What the point says of itself beyond the catalogue's: what it accepts and the version of the contract it was built against. */
  readonly declared: (point: string) => DeclaredExtensionPoint | undefined;
  readonly switches: ExtensionSwitches;
  /** Whether no page of a connection of these plugins, or of any plugin where none is named, can hold a panel: each is loaded and has no overview page. Not known is false. */
  readonly noOverview?: ((plugins: readonly string[]) => boolean) | undefined;
  /** What the open connections say of a type that a plugin in development names, by `selectorKey`; nothing for a type that is not known of (`served.ts`). */
  readonly served?: ServedTypes | undefined;
  /** Why no switch of a row can be changed, for a window that keeps none. */
  readonly unswitchable?: string | undefined;
};

/** The first of a plugin's rows: who it is and how this load of it came to be. */
export type OwnerRow = {
  readonly kind: 'owner';
  readonly key: string;
  readonly id: string;
  readonly name: string;
  readonly version: string | undefined;
  readonly generation: string | undefined;
  /** Linked to its source tree, so that an edit is another generation. */
  readonly dev: boolean;
  /** How many of the owner's points the rows below it are of, and how many extensions they hold. */
  readonly points: number;
  readonly extensions: number;
};

/** A place that plugins may extend, or one an extension names that no running plugin declares. */
export type PointRow = {
  readonly kind: 'point';
  readonly key: string;
  readonly point: string;
  readonly label: string;
  /** What the point says of itself, in two lines: what it is, and what it gives and reads. */
  readonly what: string;
  readonly facts: string;
  readonly declared: boolean;
  /** How many extensions it holds, by state, in the words a person reads. `Empty` when it holds none. */
  readonly summary: string;
};

export type Timings = {
  readonly load?: number;
  readonly evaluate?: number;
  readonly render?: number;
};

/** What an extension's row says in its Why column: the two lines it has room for and all of it, for the tooltip. */
export type Why = { readonly first: string; readonly second: string; readonly full: string };

export type EntryRow = {
  readonly kind: 'entry';
  readonly key: string;
  /** `<plugin>/<offer>`: what the switch of the row takes. */
  readonly offer: string;
  readonly point: string;
  readonly label: string;
  readonly contributor: string;
  readonly contributorName: string;
  readonly version: string | undefined;
  readonly state: ExtensionState;
  /** Why it is not active, in the authority's words; empty when it is. */
  readonly sentence: string;
  /** What the extension does when it is chosen, as a phrase after its kind, for a menu item; empty for what is not one. */
  readonly action: string;
  readonly why: Why;
  /** The latest time of each step, in whole milliseconds, for what has run. */
  readonly timings: Timings;
  /** The step that is slow now, if one is. */
  readonly slow: 'load' | 'render' | undefined;
  /** Whether the switch of the row is on: it is until a person turned the extension off. */
  readonly on: boolean;
  /** Why the switch cannot be changed, when it cannot. */
  readonly locked: string | undefined;
};

/** The head of a list that is not a plugin's points. */
export type GroupRow = {
  readonly kind: 'group';
  readonly key: 'waiting' | 'refused' | 'newer' | 'idle';
  readonly title: string;
  readonly hint: string;
  readonly count: number;
};

/** A plugin with no points of its own to list: its manifest was refused, or it is installed and not running. */
export type PluginRow = {
  readonly kind: 'plugin';
  readonly key: string;
  readonly id: string;
  readonly name: string;
  readonly version: string | undefined;
  /** Refused whole, loaded in part (it is made for a later Omniview), or installed and not running. */
  readonly state: 'refused' | 'part' | 'idle';
  readonly sentence: string;
};

export type ExtensionsRow = OwnerRow | PointRow | EntryRow | GroupRow | PluginRow;

export type ExtensionsView = {
  readonly rows: readonly ExtensionsRow[];
  /** Every extension and refused plugin there is, whatever is asked: what the filter bar counts and suggests from. */
  readonly subjects: readonly ExtensionSubject[];
  /** What the page lists, and all there is to list. */
  readonly shown: number;
  readonly total: number;
  /** Whether a search or a filter is in force. */
  readonly active: boolean;
};

/** Why the switch of a row cannot be changed while every extension is off: turning one on does nothing until the person turns them all on. */
export const ALL_OFF_REASON = 'Every extension is turned off. Turn them on first.';

const STEPS = ['load', 'evaluate', 'render'] as const;
const plural = (n: number, one: string, many = `${one}s`): string =>
  `${String(n)} ${n === 1 ? one : many}`;
const noCounts = (): Record<ExtensionState, number> => ({
  active: 0,
  waiting: 0,
  refused: 0,
  failed: 0,
  off: 0,
  over: 0,
});
const clock = (at: number): string => timeText(at, 'time');

/** What a point says of itself: the place (which says what it accepts), the protocol it is built to and the version of the contract; and what it gives and reads. */
function describePoint(
  info: DeclaredExtensionPoint | undefined,
  fields: readonly string[],
  protocol: string,
  placement: keyof typeof PLACEMENT_WORD,
): { readonly what: string; readonly facts: string } {
  const contract = info?.declaration.contract?.version;
  return {
    what: [
      PLACEMENT_WORD[placement],
      protocol,
      contract === undefined ? undefined : `contract ${contract}`,
    ]
      .filter((part) => part !== undefined)
      .join(' · '),
    facts: factsLine(fields),
  };
}

function summaryOf(counts: Readonly<Record<ExtensionState, number>>, total: number): string {
  if (total === 0) {
    return 'Empty';
  }

  return STATES.filter((state) => counts[state] > 0)
    .map((state) => `${String(counts[state])} ${STATE_WORD[state].toLowerCase()}`)
    .join(' · ');
}

type Facts = {
  readonly record: ExtensionRecord | undefined;
  readonly calls: Readonly<RuntimeCalls> | undefined;
  readonly source: SourceInfo | undefined;
  readonly served: ServedTypes | undefined;
};

/**
 * What an extension's row says in its Why column. An extension that is not showing says what is wrong and what to do about it. One that is active says when it shows (a condition on the facts of the page in view: active is not showing, it is showing where it holds) and what a developer
 * looks for: its times (the slow step says so), the stage and time of a failure, what its plugin's code asked of its backend (and what failed), and the load it came from. The whole of it is the tooltip.
 */
function whyOf(entry: CatalogueEntry, { record, calls, source, served }: Facts): Why {
  const times = STEPS.flatMap((step) => {
    const ms = record?.timings[step];
    return ms === undefined
      ? []
      : [`${milliseconds(ms)} ${step}${record?.slow?.stage === step ? ' (slow)' : ''}`];
  }).join(' · ');
  const asked =
    calls === undefined
      ? ''
      : `${plural(calls.calls, 'backend call')}${calls.failed > 0 ? `, ${String(calls.failed)} failed` : ''}${calls.last === undefined ? '' : `, last ${calls.last.call}`}`;
  const load =
    source === undefined
      ? ''
      : [`generation ${shortGeneration(source.generation)}`, source.dev ? 'dev-served' : '']
          .filter((part) => part !== '')
          .join(' · ');
  const failure =
    record?.failure === undefined
      ? ''
      : `failed at ${record.failure.stage}, ${clock(record.failure.at)}`;
  const ran = [times, asked].filter((part) => part !== '').join(' · ');
  const details = [failure, ran, load].filter((part) => part !== '').join(' · ');
  const when = entry.when === undefined || entry.state === 'over' ? '' : `Shows when ${entry.when}`;
  // Told of a plugin in development alone: of an installed one, a type that no connection serves is nothing a person can mend.
  // A label key is a test of its own.
  const keys =
    source?.dev === true
      ? [
          ...(entry.selectors ?? []).map((test) => test.map(selectorKey)),
          ...labelsOf(entry).map((ask) => [labelKey(ask)]),
        ]
      : [];
  const tests = keys.map((test) => test.flatMap((key) => served?.get(key) ?? []));
  const types = [...new Set(tests.flat())];
  // A test holds for any of its types: one that is served somewhere is no reason why the extension does not show.
  const missing = [...new Set(tests.filter((test) => test.every(({ none }) => none)).flat())];
  const absent =
    missing.length === 0
      ? ''
      : `${missing[0].words}${missing.length === 1 ? '' : `, and ${String(missing.length - 1)} more`}`;
  const [problem, remedy] =
    entry.brief === undefined
      ? [entry.sentence, '']
      : [entry.brief.problem, entry.brief.remedy ?? ''];
  const [first, second] =
    entry.sentence === ''
      ? absent !== ''
        ? [absent, when]
        : when === ''
          ? [ran, load]
          : [when, details]
      : [problem, remedy === '' ? details : remedy];
  return {
    first,
    second,
    full: [entry.sentence, ...types.map(({ words }) => words), when, details]
      .filter((part) => part !== '')
      .join(' · '),
  };
}

/** The rows of the page for what the person chose, and what the filter bar counts. */
export function buildExtensionsView(
  input: ExtensionsInput,
  filter: ExtensionsFilter,
): ExtensionsView {
  const { catalogue, records, switches } = input;
  const query = normalizeSearch(filter.text);
  const matches = (text: string): boolean => query === '' || text.toLowerCase().includes(query);
  const asked = new Map(filter.clauses.map(({ field, values }) => [field, new Set(values)]));
  /** Whether nothing but this filter is asked, and it takes the value: what a row that is no extension must pass. */
  const only = (field: 'plugin' | 'point', value: string): boolean =>
    [...asked].every(([id, values]) => id === field && values.has(value));
  const subjects: ExtensionSubject[] = [];
  /** Counts the subject among all there are, and says whether the search and the filters let it through. */
  const passes = (subject: ExtensionSubject): boolean => {
    subjects.push(subject);
    return (
      (query === '' || subject.text.includes(query)) &&
      EXTENSION_FILTERS.fields.every((field) => {
        const values = asked.get(field.id);
        const value = field.read(subject);
        return values === undefined || (value !== undefined && values.has(value));
      })
    );
  };

  const entryRow = (said: CatalogueEntry): EntryRow => {
    // A panel of a connection stands on an overview page alone: one that no such page can hold is not active.
    const entry: CatalogueEntry =
      said.point === 'host/connection-panel' &&
      said.state === 'active' &&
      input.noOverview?.(said.ofPlugins ?? []) === true
        ? {
            ...said,
            state: 'waiting',
            sentence: 'No overview page',
            brief: { problem: 'No overview page' },
          }
        : said;
    const contributor = pluginOf(entry.offer);
    const key = `${entry.point}|${entry.offer}`;
    const record = records.get(key);
    const source = input.source(contributor);
    return {
      kind: 'entry',
      key,
      offer: entry.offer,
      point: entry.point,
      label: entry.label,
      contributor,
      contributorName: input.name(contributor),
      version: entry.version,
      state: entry.state,
      sentence: entry.sentence,
      action: entry.action === undefined ? '' : actionWord(entry.action),
      why: whyOf(entry, { record, calls: input.calls(contributor), source, served: input.served }),
      timings: {
        ...(record?.timings.load === undefined ? {} : { load: record.timings.load }),
        ...(record?.timings.evaluate === undefined ? {} : { evaluate: record.timings.evaluate }),
        ...(record?.timings.render === undefined ? {} : { render: record.timings.render }),
      },
      slow: record?.slow?.stage,
      on: entry.state !== 'off',
      locked: input.unswitchable ?? (switches.enabled ? undefined : ALL_OFF_REASON),
    };
  };

  const textOfEntry = (row: EntryRow, entry: CatalogueEntry): string =>
    `${row.label}\n${row.offer}\n${row.contributorName}\n${STATE_WORD[row.state]}\n${row.sentence}\n${entry.when ?? ''}\n${row.action}`;

  /** The entries of one point that the person's choices let through. */
  const choose = (
    entries: readonly CatalogueEntry[],
    pointText: string,
    pointName: string,
  ): readonly EntryRow[] => {
    const rows: EntryRow[] = [];
    for (const entry of entries) {
      const row = entryRow(entry);
      // A search that finds the point finds everything at it, so the point's words are part of what finds each.
      if (
        passes({
          state: row.state,
          plugin: row.contributorName,
          point: pointName,
          text: `${pointText}\n${textOfEntry(row, entry)}`.toLowerCase(),
        })
      ) {
        rows.push(row);
      }
    }

    return rows;
  };

  const rows: ExtensionsRow[] = [];
  const owners = new Map<string, Array<(typeof catalogue.points)[number]>>();
  for (const point of catalogue.points) {
    owners.set(point.owner, [...(owners.get(point.owner) ?? []), point]);
  }

  let total = catalogue.waiting.length + catalogue.refusedSources.size;
  let shown = 0;
  for (const [id, points] of owners) {
    const body: ExtensionsRow[] = [];
    let held = 0;
    for (const point of points) {
      total += point.entries.length;
      const { what, facts } = describePoint(
        input.declared(point.point),
        point.fields,
        point.protocol,
        point.placement,
      );
      const pointText = `${point.label}\n${point.point}\n${input.name(id)}\n${what}\n${facts}`;
      const pointName = `${input.name(id)} \u203a ${point.label}`;
      const chosen = choose(point.entries, pointText, pointName);
      const own = noCounts();
      for (const entry of point.entries) {
        own[entry.state]++;
      }

      // A point with nothing in it shows when nothing is asked of its extensions: it is a place a plugin may extend, and an empty one is the answer to "where".
      const empty = point.entries.length === 0 && only('point', pointName) && matches(pointText);
      if (chosen.length === 0 && !empty) {
        continue;
      }

      held += chosen.length;
      body.push(
        {
          kind: 'point',
          key: point.point,
          point: point.point,
          label: point.label,
          what,
          facts,
          declared: true,
          summary: summaryOf(own, point.entries.length),
        },
        ...chosen,
      );
    }

    if (body.length === 0) {
      continue;
    }

    shown += held;
    const info = input.source(id);
    rows.push(
      {
        kind: 'owner',
        key: `owner:${id}`,
        id,
        name: input.name(id),
        version: points[0]?.version ?? info?.version,
        generation: info?.generation,
        dev: info?.dev === true,
        points: body.filter((row) => row.kind === 'point').length,
        extensions: held,
      },
      ...body,
    );
  }

  // The extensions that name a point no running plugin declares, a point at a time.
  const waiting = new Map<string, CatalogueEntry[]>();
  for (const entry of catalogue.waiting) {
    waiting.set(entry.point, [...(waiting.get(entry.point) ?? []), entry]);
  }

  const waitingRows: ExtensionsRow[] = [];
  let waitingShown = 0;
  for (const [point, entries] of waiting) {
    const owner = pluginOf(point);
    const label = point.slice(owner.length + 1);
    const chosen = choose(
      entries,
      `${point}\n${input.name(owner)}`,
      `${input.name(owner)} \u203a ${label}`,
    );
    if (chosen.length === 0) {
      continue;
    }

    waitingShown += chosen.length;
    const own = noCounts();
    for (const entry of entries) {
      own[entry.state]++;
    }

    waitingRows.push(
      {
        kind: 'point',
        key: `waiting:${point}`,
        point,
        label,
        what: `${input.name(owner)} does not declare it`,
        facts: point,
        declared: false,
        summary: summaryOf(own, entries.length),
      },
      ...chosen,
    );
  }

  if (waitingRows.length > 0) {
    shown += waitingShown;
    rows.push(
      {
        kind: 'group',
        key: 'waiting',
        title: 'Waiting for an owner',
        hint: 'Extensions built for a plugin or a point that is not here.',
        count: waitingShown,
      },
      ...waitingRows,
    );
  }

  // A plugin whose manifest was refused is one more refusal in the counts, as an extension that is refused is. One that is made in part for a later Omniview is not: its other parts are above, so it is no extension and
  // is listed while nothing but its plugin is asked for.
  for (const [group, title, hint, listed, state] of [
    [
      'refused',
      'Refused plugins',
      'Plugins whose extension manifest could not be used. None of their extensions is placed.',
      catalogue.refusedSources,
      'refused',
    ],
    ['newer', 'Needs a newer Omniview', 'The rest of each is loaded.', catalogue.newer, 'part'],
  ] as const) {
    const plugins: PluginRow[] = [];
    for (const [id, sentence] of listed) {
      const row: PluginRow = {
        kind: 'plugin',
        key: `${group}:${id}`,
        id,
        name: input.name(id),
        version: input.source(id)?.version,
        state,
        sentence,
      };
      const text = `${row.name}\n${id}\n${sentence}\n${title}`;
      if (
        state === 'refused'
          ? passes({ state, plugin: row.name, point: undefined, text: text.toLowerCase() })
          : only('plugin', row.name) && matches(text)
      ) {
        plugins.push(row);
      }
    }

    if (plugins.length > 0) {
      shown += state === 'refused' ? plugins.length : 0;
      rows.push({ kind: 'group', key: group, title, hint, count: plugins.length }, ...plugins);
    }
  }

  // Installed plugins that are not running have no state to count: they are listed apart, while nothing but a plugin is asked, and they are not extensions.
  const idle: PluginRow[] = catalogue.notRunning
    .filter(
      (plugin) =>
        only('plugin', plugin.name) &&
        matches(`${plugin.name}\n${plugin.id}\n${plugin.sentence}\nNot running`),
    )
    .map((plugin) => ({
      kind: 'plugin',
      key: `idle:${plugin.id}`,
      id: plugin.id,
      name: plugin.name,
      version: plugin.version,
      state: 'idle',
      sentence: plugin.sentence,
    }));
  if (idle.length > 0) {
    rows.push(
      {
        kind: 'group',
        key: 'idle',
        title: 'Not running',
        hint: 'Plugins that could add extensions and are not running. What they add is read when they run.',
        count: idle.length,
      },
      ...idle,
    );
  }

  return { rows, subjects, shown, total, active: query !== '' || asked.size > 0 };
}

/** The first word of an owner's second line: how this load of it came to be. */
export function loadOf(row: OwnerRow): string {
  return [
    row.generation === undefined ? undefined : `generation ${shortGeneration(row.generation)}`,
    row.dev ? 'dev-served' : undefined,
  ]
    .filter((part) => part !== undefined)
    .join(' · ');
}

/** What an owner's row says of what it holds. */
export const holdsOf = (row: OwnerRow): string =>
  `${plural(row.points, 'point')} · ${plural(row.extensions, 'extension')}`;
