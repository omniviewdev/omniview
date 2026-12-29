import { scoreExactTextMatch, scoreTextMatch as scoreCandidate } from '@omniviewdev/kit';
import { normaliseRoute } from '../tabs/route';
import { normaliseSubject } from '../tabs/subject';
import type { VisualSubject } from '../tabs/types';
import { contextOf } from './recents';
import { rank, type RankSource } from './rank';
import {
  AVAILABLE,
  candidateOf,
  ownRow,
  rowFor,
  type Cand,
  type Owner,
  type RowOptions,
} from './results';
import type { Answer } from './runner';
import type { SyncReport } from './status';
import type { TabId } from '../tabs/types';
import {
  ACTIONS,
  LIMITS,
  RECENT,
  SUGGEST,
  type Availability,
  type Candidate,
  type Chip,
  type Description,
  type ErrorHook,
  type Note,
  type PaletteKind,
  type PalettePicker,
  type Provider,
  type Recent,
  type Route,
  type Row,
  type RowAction,
  type Section,
  type SearchScope,
  type SectionRef,
} from './types';

// The list: what each provider offers, ranked, grouped, ordered and bounded (ch16 S68, S73, SE1). Static providers answer in the same call; what asynchronous providers said comes in as
// answers. Nothing here keeps state: the store gives it the world and gets sections back, and what is expensive (ranking ten thousand candidates) is a function of the query, the kind and
// the chips alone, so the store can keep it while only an asynchronous answer changes.

/**
 * What a recent is about now: what its place says of itself, member by member over what the recent saved. A plugin that knows only the type of a resource (a page described again without the key of the resource it shows) does not take
 * back the resource's own key that the recent saved, which is what draws the picture a rule or a pack gave that resource.
 */
function aboutNow(
  said: VisualSubject | undefined,
  saved: VisualSubject | undefined,
): VisualSubject | undefined {
  return said === undefined || saved === undefined
    ? (said ?? saved)
    : normaliseSubject({
        identity: said.identity ?? saved.identity,
        visual: said.visual ?? saved.visual,
        type: said.type ?? saved.type,
        fallback: said.fallback ?? saved.fallback,
        marked: said.marked ?? saved.marked,
      });
}

/** A provider as the palette registered it. */
export type Entry = {
  readonly provider: Provider;
  /** The place in the order of registration: the order of equal sections (SE1) and of the sections a plugin brings. */
  readonly index: number;
  readonly mode: 'match' | 'search';
  readonly ref: SectionRef;
  readonly owner: Owner;
  readonly pluginName: string;
  readonly title: string;
  readonly limit: number;
};

type Opens = { readonly tab?: TabId | undefined; readonly route?: Route | undefined };

export type Seam = {
  readonly availability: (route: Route) => Availability;
  readonly describe: (route: Route) => Description | undefined;
  readonly placeOf: (route: Route) => string;
  readonly isElsewhere: (opens: Opens, scope: SearchScope) => boolean;
  readonly onError: ErrorHook;
};

export type ComposeInput = {
  /** As typed: the providers are given it trimmed. */
  readonly query: string;
  readonly words: readonly string[];
  readonly kind: PaletteKind;
  readonly chips: readonly Chip[];
  readonly scope: SearchScope;
  readonly entries: readonly Entry[];
  readonly recents: readonly Recent[];
  readonly current: Route | undefined;
  readonly seam: Seam;
};

export type StaticResult = {
  readonly sections: readonly Section[];
  readonly reports: ReadonlyMap<string, SyncReport>;
};

/** The order sections lead in when they match equally well (SE1); a section of a plugin's own comes after, in the order its provider registered. */
const ORDER: Readonly<Record<string, number>> = {
  [ACTIONS]: -1,
  [RECENT]: 0,
  tabs: 1,
  goto: 2,
  commands: 3,
  settings: 4,
  [SUGGEST]: 5,
};
const CUSTOM = 100;

export const TITLES: Readonly<Record<string, string>> = {
  [RECENT]: 'Recent',
  tabs: 'Tabs',
  goto: 'Go to',
  commands: 'Commands',
  settings: 'Settings',
  [SUGGEST]: 'Suggestions',
};

/** Rows kept from a section in All, and in the kind that shows only it (S68, the mock's caps). */
const CAP_ALL: Readonly<Record<string, number>> = {
  [RECENT]: 8,
  tabs: 5,
  goto: 8,
  commands: 6,
  settings: 5,
  source: 5,
  [SUGGEST]: 8,
};
const CAP_ONE: Readonly<Record<string, number>> = {
  tabs: 30,
  goto: 30,
  commands: 40,
  settings: 40,
  source: 20,
  [SUGGEST]: 30,
};

const builtin = (id: string): boolean => Object.hasOwn(ORDER, id);

function capOf(id: string, kind: PaletteKind): number {
  const key = builtin(id) ? id : 'source';
  return (kind === 'all' ? CAP_ALL[key] : (CAP_ONE[key] ?? CAP_ALL[key])) ?? LIMITS.rowsPerProvider;
}

const shows = (section: SectionRef['kind'], kind: PaletteKind): boolean =>
  kind === 'all' || section === kind;

/** A provider is asked when the palette is not narrowed to another plugin: the host's are always asked (S69). Its own `supports` may say it has nothing to say here. */
export function participates(
  entry: Entry,
  scope: SearchScope,
  onError: ErrorHook,
  query: string,
): boolean {
  if (
    scope.plugin !== null &&
    entry.provider.plugin !== scope.plugin &&
    entry.provider.plugin !== 'host'
  ) {
    return false;
  }

  try {
    return entry.provider.supports?.(scope, query) !== false;
  } catch (error) {
    onError(error, `supports() of ${entry.provider.id}`);
    return true;
  }
}

/** Whether a chip names the connection that is searched: only then can a row be of another. */
const isNarrowed = ({ chips }: ComposeInput): boolean => chips.some(({ kind }) => kind === 'scope');

const isElsewhere = (input: ComposeInput, opens: Opens): boolean =>
  isNarrowed(input) && input.seam.isElsewhere(opens, input.scope);

/** The rows of the scope before those of other connections, each in the order they had. */
const scopeFirst = <T extends Opens>(input: ComposeInput, all: readonly T[]): readonly T[] => {
  if (!isNarrowed(input)) {
    return all;
  }

  const away = new Set(all.filter((one) => isElsewhere(input, one)));
  return away.size === 0 ? all : [...all.filter((one) => !away.has(one)), ...away];
};

type Made = Pick<RowOptions, 'section' | 'score'> & Partial<RowOptions>;

/** A row of the list: whatever source it is from, it is made here, and here it is asked whether it is of the scope. */
const makeRow = (input: ComposeInput, cand: Cand, made: Made): Row =>
  rowFor(cand, {
    words: input.words,
    availability: input.seam.availability,
    inert: false,
    ...made,
    elsewhere: isElsewhere(input, cand),
  });

function section(
  id: string,
  title: string,
  rows: readonly Row[],
  more: number,
  to: Section['to'],
  source?: string,
): Section {
  return { id, title, rows, more, to, source };
}

const defaultOrder = (id: string, entries: readonly Entry[]): number => {
  if (builtin(id)) {
    return ORDER[id] ?? CUSTOM;
  }

  return CUSTOM + (entries.find((entry) => entry.ref.id === id)?.index ?? 0);
};

const toOf = (id: string, ref: SectionRef | undefined): Section['to'] => {
  if (id === RECENT || id === SUGGEST) {
    return undefined;
  }

  return builtin(id) ? (id as PaletteKind) : ref?.kind;
};

const messageOf = (error: unknown): string =>
  error instanceof Error && error.message !== '' ? error.message : 'It did not answer.';

/** What a synchronous provider offers for a query, contained: a provider that throws or answers what is not a list is reported, and offers nothing. */
function callMatch(
  entry: Entry,
  query: string,
  input: ComposeInput,
  reports: Map<string, SyncReport>,
): readonly Candidate[] {
  try {
    const result: unknown = entry.provider.match?.(query, input.scope);
    if (!Array.isArray(result)) {
      throw new TypeError('A match() must answer with a list of candidates.');
    }

    const list = result as readonly Candidate[];
    const report = reports.get(entry.provider.id) ?? { error: '', invalid: 0, limited: 0 };
    reports.set(entry.provider.id, {
      ...report,
      limited: Math.max(report.limited, list.length > LIMITS.candidates ? list.length : 0),
    });
    return list.length > LIMITS.candidates ? list.slice(0, LIMITS.candidates) : list;
  } catch (error) {
    input.seam.onError(error, `match() of ${entry.provider.id}`);
    reports.set(entry.provider.id, { error: messageOf(error), invalid: 0, limited: 0 });
    return [];
  }
}

/** A provider offered candidates that were not valid data: said once for each. */
const tally = (reports: Map<string, SyncReport>, id: string, invalid: number): void => {
  if (invalid > 0) {
    const report = reports.get(id) ?? { error: '', invalid: 0, limited: 0 };
    reports.set(id, { ...report, invalid: report.invalid + invalid });
  }
};

/** The candidates of the entries that answer, in a section, ranked for the words of the query: the best `cap` of them, as rows. */
function ranked(
  input: ComposeInput,
  id: string,
  entries: readonly Entry[],
  reports: Map<string, SyncReport>,
): Section {
  const sources: RankSource[] = entries.map((entry) => ({
    owner: entry.provider.id,
    candidates: callMatch(entry, input.query.trim(), input, reports),
  }));
  const owners = new Map(entries.map((entry) => [entry.provider.id, entry.owner]));
  // Asked of many on each key: only what the answer needs is read.
  const isLast = ({ kind, tab, route }: Candidate): boolean =>
    isElsewhere(input, {
      tab: kind === 'tab' ? tab : undefined,
      route: route === undefined ? undefined : normaliseRoute(route),
    });

  const { hits, total, invalid } = rank(
    sources,
    input.words,
    capOf(id, input.kind),
    isNarrowed(input) ? isLast : undefined,
  );
  for (const [owner, count] of invalid) {
    tally(reports, owner, count);
  }

  const rows: Row[] = [];
  const seen = new Set<string>();
  for (const hit of hits) {
    const owner = owners.get(hit.owner);
    const cand = owner === undefined ? undefined : candidateOf(hit.candidate, owner);
    if (cand === undefined) {
      tally(reports, hit.owner, 1);
    } else if (!seen.has(cand.key)) {
      seen.add(cand.key);
      rows.push(makeRow(input, cand, { section: id, score: hit.score }));
    }
  }

  const head = entries[0];
  return section(
    id,
    head?.ref.title ?? '',
    rows,
    Math.max(0, total - rows.length),
    toOf(id, head?.ref),
  );
}

type Listing = { readonly cap: number; readonly homesOnly: boolean };

/** What a kind holds before anything is typed: the candidates as the providers gave them, in order, and not the ones that cannot open (S73: they never lead before a query matches them). */
function listed(
  input: ComposeInput,
  id: string,
  entries: readonly Entry[],
  reports: Map<string, SyncReport>,
  listing: Listing,
): Section {
  const own: Row[] = [];
  const away: Row[] = [];
  const seen = new Set<string>();
  let count = 0;
  let scanned = 0;
  for (const entry of entries) {
    const list = callMatch(entry, '', input, reports);
    count += list.length;
    let index = 0;
    for (; index < list.length && own.length < listing.cap; index += 1) {
      const cand = candidateOf(list[index], entry.owner);
      if (cand === undefined) {
        tally(reports, entry.provider.id, 1);
      } else if (!(listing.homesOnly && cand.kind !== 'home') && !seen.has(cand.key)) {
        seen.add(cand.key);
        const row = makeRow(input, cand, { section: id, words: [], score: 0 });
        if (row.availability.state !== 'unavailable') {
          (row.elsewhere === true ? away : own).push(row);
        }
      }
    }

    scanned += index;
    if (own.length >= listing.cap) {
      break;
    }
  }

  const rows = [...own, ...away].slice(0, listing.cap);
  const left = own.length + away.length - rows.length;
  const head = entries[0];
  return section(
    id,
    head?.ref.title ?? TITLES[id] ?? '',
    rows,
    left + (own.length >= listing.cap ? Math.max(0, count - scanned) : 0),
    toOf(id, head?.ref),
  );
}

/** The recent destinations (S73): newest first, not the place the user is on, not one of another connection than the palette is narrowed to, not one that cannot open now; described again by its plugin when it says something. */
function recentSection(input: ComposeInput): Section | undefined {
  const plugin = input.scope.plugin;
  const here = input.current === undefined ? undefined : input.seam.placeOf(input.current);
  // One row for each place, the last that was opened: what was saved before its plugin loaded may hold several of one.
  const places = new Set<string>();
  const cap = capOf(RECENT, 'all');
  const rows: Row[] = [];
  let eligible = 0;
  for (const recent of input.recents) {
    const place = input.seam.placeOf(recent.route);
    if (
      (plugin !== null && recent.route.plugin !== plugin) ||
      place === here ||
      places.has(place) ||
      isElsewhere(input, recent)
    ) {
      continue;
    }

    const availability = input.seam.availability(recent.route);
    if (availability.state === 'unavailable') {
      continue;
    }

    places.add(place);
    eligible += 1;
    if (rows.length < cap) {
      const description = input.seam.describe(recent.route);
      const said =
        description !== undefined && description.provisional !== true ? description : undefined;
      const cand: Cand = {
        key: `${RECENT}|${recent.key}`,
        id: recent.key,
        provider: RECENT,
        plugin: recent.route.plugin,
        section: RECENT,
        kind: recent.kind,
        title: said?.title ?? recent.title,
        context: said === undefined ? recent.context : contextOf(said),
        matchContext: undefined,
        keywords: '',
        aliases: '',
        icon: said?.icon ?? recent.icon,
        tone: recent.tone,
        brand: undefined,
        subject: aboutNow(normaliseSubject(said?.subject), recent.subject),
        noun: recent.noun,
        route: recent.route,
        reveal: undefined,
        command: undefined,
        tab: undefined,
        into: undefined,
        unavailable: undefined,
        shortcut: undefined,
        suggestion: undefined,
        order: undefined,
      };
      rows.push(
        makeRow(input, cand, {
          section: RECENT,
          words: [],
          availability: () => availability,
          score: 0,
        }),
      );
    }
  }

  return rows.length === 0
    ? undefined
    : section(RECENT, TITLES[RECENT] ?? '', rows, eligible - rows.length, undefined);
}

/** The places the plugins offer before anything is typed: the plugin homes, or when narrowed to a plugin, its own suggestions for the scope (S73). */
function places(
  input: ComposeInput,
  id: string,
  reports: Map<string, SyncReport>,
  cap: number,
): Section {
  const entries = input.entries.filter(
    (entry) =>
      entry.mode === 'match' &&
      entry.ref.kind === 'goto' &&
      participates(entry, input.scope, input.seam.onError, ''),
  );
  const made = listed(input, id, entries, reports, { cap, homesOnly: input.scope.plugin === null });
  return { ...made, id, title: TITLES[id] ?? '', to: id === 'goto' ? 'goto' : undefined };
}

/** Everything the static providers offer for the query, the kind and the chips: the sections, and what became of each provider. */
export function composeStatic(input: ComposeInput): StaticResult {
  const reports = new Map<string, SyncReport>();
  const sections: Section[] = [];
  const empty = input.words.length === 0;
  if (empty && input.kind === 'all') {
    const recent = recentSection(input);
    if (recent !== undefined) {
      sections.push(recent);
    }

    const scoped = input.chips.length > 0;
    const around = places(
      input,
      scoped ? SUGGEST : 'goto',
      reports,
      capOf(scoped ? SUGGEST : 'goto', 'all'),
    );
    if (around.rows.length > 0) {
      sections.push(around);
    }

    return { sections, reports };
  }

  const groups = new Map<string, Entry[]>();
  const query = input.query.trim();
  for (const entry of input.entries) {
    if (
      entry.mode === 'match' &&
      shows(entry.ref.kind, input.kind) &&
      participates(entry, input.scope, input.seam.onError, query)
    ) {
      groups.set(entry.ref.id, [...(groups.get(entry.ref.id) ?? []), entry]);
    }
  }

  for (const [id, entries] of groups) {
    const made = empty
      ? listed(input, id, entries, reports, { cap: capOf(id, input.kind), homesOnly: false })
      : ranked(input, id, entries, reports);
    if (made.rows.length > 0) {
      sections.push(made);
    }
  }

  return { sections, reports };
}

/** The answers that are part of what is in memory, as sections. A source that is asked again keeps the rows it has. */
export function composeAsync(input: ComposeInput, answers: readonly Answer[]): Section[] {
  const groups = new Map<
    string,
    { readonly entry: Entry; readonly cands: Cand[]; readonly source: string }
  >();
  for (const answer of answers) {
    const entry = input.entries.find(({ provider }) => provider.id === answer.id);
    if (
      entry === undefined ||
      answer.state === 'error' ||
      answer.state === 'timeout' ||
      answer.state === 'idle'
    ) {
      continue;
    }

    const group = groups.get(entry.ref.id) ?? { entry, cands: [], source: answer.id };
    groups.set(entry.ref.id, group);
    group.cands.push(...shownOf(input, answer));
  }

  const out: Section[] = [];
  for (const [id, group] of groups) {
    const rows = rowsOf(input, id, group.cands, capOf(id, input.kind));
    if (rows.length > 0) {
      out.push(
        section(
          id,
          group.entry.ref.title,
          rows,
          group.cands.length - rows.length,
          input.kind === 'commands' ? 'commands' : group.entry.ref.kind,
          group.source,
        ),
      );
    }
  }

  return out;
}

/** What an answer holds that the kind on screen shows. */
const shownOf = (input: ComposeInput, answer: Answer): readonly Cand[] =>
  input.kind === 'commands' ? answer.rows.filter((cand) => cand.kind === 'command') : answer.rows;

const rowsOf = (input: ComposeInput, id: string, cands: readonly Cand[], cap: number): Row[] =>
  scopeFirst(input, cands)
    .slice(0, cap)
    .map((cand) =>
      makeRow(input, cand, {
        section: id,
        score: cand.rank ?? scoreCandidate(input.words, cand) ?? 0,
      }),
    );

const moreRow = (id: string, title: string, more: number, action: RowAction): Row =>
  ownRow({
    id: `${id}|more`,
    section: id,
    kind: 'more',
    title: `${String(more)} more in ${title}`,
    context: '',
    icon: 'ellipsis',
    action,
    availability: AVAILABLE,
    word: '',
  });

/** The rows a searched source shows also where what is in memory fills the list. */
const LEAST_BELOW = 5;

/** A source that has said nothing of this query yet: not one that is asked again, after it failed or for what it found since. */
export const awaitsFirst = (answer: Answer): boolean =>
  answer.state === 'pending' && answer.doneAt === 0 && answer.rows.length === 0;

/** A source that is asked and holds nothing: what it has may yet come. Not one that looks again by itself. */
export const isAsked = (answer: Answer): boolean =>
  answer.state === 'pending' && answer.rows.length === 0 && answer.stands === undefined;

/** What is of the scope, and apart from it the rows of other connections. */
export function splitElsewhere(
  input: ComposeInput,
  sections: readonly Section[],
): { readonly here: readonly Section[]; readonly away: readonly Row[] } {
  const here: Section[] = [];
  const away: Row[] = [];
  for (const made of sections) {
    const own = made.rows.filter((row) => row.elsewhere !== true);
    if (own.length === made.rows.length) {
      here.push(made);
    } else if (own.some(({ kind }) => kind !== 'more')) {
      here.push({ ...made, rows: own });
      away.push(...made.rows.filter((row) => row.elsewhere === true));
    } else {
      // Nothing of the scope is in the section: the way to the rest of it goes with its rows.
      const more =
        own.length === 0 && made.more > 0 && made.to !== undefined && input.kind === 'all'
          ? [moreRow(made.id, made.title, made.more, { type: 'kind', kind: made.to })]
          : [];
      away.push(
        ...[...made.rows, ...more].map((row) =>
          Object.freeze({ ...row, elsewhere: true as const }),
        ),
      );
    }
  }

  return { here, away };
}

/** The rows of other connections, as the group that stands under everything else. */
export const awaySection = (rows: readonly Row[]): Section => ({
  id: 'elsewhere',
  title: 'Other connections',
  rows,
  more: 0,
  to: undefined,
  source: undefined,
  below: true,
});

/** The place of what a source that is asked may find, where nothing else of the scope is listed: those of other connections do not stand first meanwhile, and its first row comes where this one is. */
export function searchingSection({ ref }: Entry): Section {
  const row = ownRow({
    id: `${ref.id}|searching`,
    section: ref.id,
    kind: 'source',
    title: 'Searching\u2026',
    context: '',
    icon: 'loader-circle',
    action: { type: 'none' },
    availability: AVAILABLE,
    word: '',
  });
  return {
    id: ref.id,
    title: ref.title,
    rows: [Object.freeze({ ...row, inert: true, stale: true })],
    more: 0,
    to: undefined,
    source: undefined,
    below: true,
  };
}

/**
 * The groups below what is in memory, one for each source that has rows to show, in the order `answers` are given. A source that has not answered this query yet shows what it showed of the one before (`old`). `room` is what the list still holds
 * of its 50 rows; each source shows some of its rows whatever the room, and all of them where the person asked (`whole`).
 */
export function composeBelow(
  input: ComposeInput,
  answers: readonly Answer[],
  room: number,
  old: ReadonlyMap<string, Section>,
  whole: ReadonlySet<string>,
): Section[] {
  const out: Section[] = [];
  let left = room;
  for (const answer of answers) {
    const entry = input.entries.find(({ provider }) => provider.id === answer.id);
    if (
      entry === undefined ||
      answer.state === 'error' ||
      answer.state === 'timeout' ||
      answer.state === 'idle'
    ) {
      continue;
    }

    // Two sources may name one section, and each has a place of its own here.
    const { id: section, title, kind } = entry.ref;
    const id = out.some((one) => one.id === section) ? `${section}|${answer.id}` : section;
    const before = awaitsFirst(answer) ? old.get(answer.id) : undefined;
    if (before !== undefined) {
      out.push({ ...before, id });
      left -= before.rows.length;
      continue;
    }

    const cands = shownOf(input, answer);
    const cap = capOf(section, input.kind);
    const rows = rowsOf(
      input,
      section,
      cands,
      whole.has(answer.id) ? cap : Math.max(Math.min(LEAST_BELOW, cap), Math.min(cap, left)),
    );
    left -= rows.length;
    const more = cands.length - rows.length;
    const to = input.kind === 'commands' ? 'commands' : kind;
    if (more > 0 && to !== undefined) {
      // In the kind that shows the source whole there is no other place to go to: the rows come here.
      rows.push(
        moreRow(
          section,
          title,
          more,
          input.kind === 'all' ? { type: 'kind', kind: to } : { type: 'expand', source: answer.id },
        ),
      );
    }

    if (rows.length > 0) {
      out.push({ id, title, rows, more, to, source: answer.id, below: true });
    }
  }

  return out;
}

export type Arranged = {
  readonly sections: readonly Section[];
  readonly note: Note | undefined;
  readonly total: number;
};

type Draft = {
  id: string;
  title: string;
  rows: Row[];
  more: number;
  to: Section['to'];
  source: string | undefined;
};

export const canPreselect = (row: Row): boolean =>
  !row.inert && row.availability.state !== 'unavailable';

const PICKER_OWNER: Owner = { provider: 'host:picker', plugin: 'host', section: 'picker' };

/** A picker only ranks its own choices, with no results or fallback suggestions from other sources. */
export function composePicker(picker: PalettePicker, words: readonly string[], seam: Seam) {
  const candidates = picker.choices();
  const rows: Row[] = [];
  let initial: Row | undefined;
  const add = (candidate: Candidate, score: number) => {
    const cand = candidateOf(candidate, PICKER_OWNER);
    if (cand === undefined) {
      return;
    }

    const row = rowFor(cand, {
      section: PICKER_OWNER.section,
      words,
      availability: seam.availability,
      inert: false,
      score,
    });
    rows.push(row);
    if (cand.id === picker.initial && canPreselect(row)) {
      initial = row;
    }
  };

  if (words.length === 0) {
    for (const candidate of candidates) {
      add(candidate, 0);
    }
  } else {
    const { hits } = rank([{ owner: PICKER_OWNER.provider, candidates }], words, candidates.length);
    for (const { candidate, score } of hits) {
      add(candidate, score);
    }
  }

  return { rows: Object.freeze(rows), initial };
}

type Lane = {
  readonly order: number;
  readonly rows: readonly Row[];
  at: number;
  next: Row | undefined;
};

/** Merge only the displayed hits. Each source still owns the order of its own rows. */
export function rankAllRows(
  input: ComposeInput,
  sections: readonly Section[],
  previous: readonly Row[] | undefined,
): Row[] {
  const blocked: Row[] = [];
  const controls: Row[] = [];
  const advance = (lane: Lane): Row | undefined => {
    for (let row = lane.rows[lane.at]; row !== undefined; row = lane.rows[lane.at]) {
      lane.at += 1;
      if (row.kind === 'more') {
        controls.push(row);
      } else if (canPreselect(row)) {
        return row;
      } else {
        blocked.push(row);
      }
    }

    return undefined;
  };

  const lanes = sections.map(({ id, rows }): Lane => {
    const lane: Lane = { order: defaultOrder(id, input.entries), rows, at: 0, next: undefined };
    lane.next = advance(lane);
    return lane;
  });
  const exact = scoreExactTextMatch(input.words.length);
  const exactResource = (row: Row): number =>
    row.kind === 'resource' && row.score === exact ? 1 : 0;
  const rows: Row[] = [];
  while (true) {
    let lead: Lane | undefined;
    for (const lane of lanes) {
      const row = lane.next;
      if (
        row !== undefined &&
        (lead?.next === undefined ||
          (row.score - lead.next.score ||
            exactResource(row) - exactResource(lead.next) ||
            lead.order - lane.order) > 0)
      ) {
        lead = lane;
      }
    }

    if (lead?.next === undefined) {
      break;
    }

    rows.push(lead.next);
    lead.next = advance(lead);
  }

  rows.push(...blocked, ...controls);
  if (previous !== undefined) {
    // The user has moved. Keep the visible rows in place and add new hits below them.
    const position = new Map<string, number>();
    previous.forEach((row, index) => position.set(row.id, index));
    rows.sort(
      (a, b) =>
        (position.get(a.id) ?? Number.POSITIVE_INFINITY) -
          (position.get(b.id) ?? Number.POSITIVE_INFINITY) || 0,
    );
  }

  return rows;
}

/**
 * The sections in order, bounded to 50 rows, with the "N more" rows and any empty state. The leading usable row sets a section's rank; equal sections keep the default order (SE1).
 * `pinned` is the order the list is shown in already: it is kept, and a section that is new comes after them (S71: the list does not move under the cursor). `waiting`: a group below holds or may yet hold rows, so nothing is said to be missing.
 */
export function arrange(
  input: ComposeInput,
  fixed: readonly Section[],
  dynamic: readonly Section[],
  pinned: readonly string[] | undefined,
  waiting = false,
): Arranged {
  const groups = [...fixed, ...dynamic].filter((made) => made.rows.length > 0);
  const lead = new Map(
    groups.map((made) => [
      made,
      input.words.length === 0
        ? 0
        : (made.rows.find(canPreselect)?.score ?? Number.NEGATIVE_INFINITY),
    ]),
  );
  const compare = (a: Section, b: Section): number =>
    (lead.get(b) ?? 0) - (lead.get(a) ?? 0) ||
    defaultOrder(a.id, input.entries) - defaultOrder(b.id, input.entries);
  groups.sort((a, b) => {
    const [pa, pb] = [pinned?.indexOf(a.id) ?? -1, pinned?.indexOf(b.id) ?? -1];
    return pa >= 0 || pb >= 0
      ? (pa < 0 ? Number.POSITIVE_INFINITY : pa) - (pb < 0 ? Number.POSITIVE_INFINITY : pb) ||
          compare(a, b)
      : compare(a, b);
  });

  // The whole list is at most 50 rows: the longest section gives one up at a time, so no source crowds out the rest.
  const drafts: Draft[] = groups.map((made) => ({ ...made, rows: [...made.rows] }));
  let count = drafts.reduce((sum, made) => sum + made.rows.length, 0);
  while (count > LIMITS.rows) {
    let longest: Draft | undefined;
    for (const made of drafts) {
      if (longest === undefined || made.rows.length > longest.rows.length) {
        longest = made;
      }
    }

    if (longest === undefined) {
      break;
    }

    longest.rows.pop();
    longest.more += 1;
    count -= 1;
  }

  const counted = count;
  const out: Section[] = drafts.map((made) => {
    if (input.kind === 'all' && made.more > 0 && made.to !== undefined) {
      return {
        ...made,
        rows: [
          ...made.rows,
          moreRow(made.id, made.title, made.more, { type: 'kind', kind: made.to }),
        ],
      };
    }

    return made;
  });

  let summary: Note | undefined;
  if (counted === 0 && !waiting) {
    summary =
      input.query.trim() === ''
        ? { type: 'nothing' }
        : { type: 'no-results', query: input.query.trim() };
    if (input.chips.length > 0) {
      const everywhere = ownRow({
        id: `${ACTIONS}|everywhere`,
        section: ACTIONS,
        kind: 'everywhere',
        title: 'Search everywhere',
        context: 'Remove the scope',
        icon: 'globe',
        action: { type: 'everywhere' },
        availability: AVAILABLE,
        word: '',
      });
      out.unshift(section(ACTIONS, '', [everywhere], 0, undefined));
    }

    // An empty state is somewhere to go from: the plugin's suggestions when narrowed, the plugin homes otherwise.
    const around = places(input, SUGGEST, new Map(), 5);
    if (around.rows.length > 0) {
      out.push(around);
    }
  }

  return { sections: out, note: summary, total: counted };
}
