import { searchWords as wordsOf } from '@omniviewdev/kit';
import { dispositionOf } from '../tabs/disposition';
import { isObject } from '../tabs/json';
import type { ContextIdentity } from '../tabs/types';
import {
  arrange,
  awaitsFirst,
  awaySection,
  canPreselect,
  composeAsync,
  composeBelow,
  composePicker,
  composeStatic,
  isAsked,
  participates,
  rankAllRows,
  searchingSection,
  splitElsewhere,
  TITLES,
  type Arranged,
  type ComposeInput,
  type Entry,
  type Seam,
  type StaticResult,
} from './compose';
import { record, recentOf, routeKey, serialiseRecents } from './recents';
import { AVAILABLE, chipOf, clip, ownRow, sentenceCase } from './results';
import { createRunner, isLocal, type Answer, type AsyncSource, type Runner } from './runner';
import {
  failedCount,
  hintsOf,
  plural,
  runsOf,
  sentenceOf,
  sourcesOf,
  waitingOf,
  type SyncReport,
} from './status';
import {
  kindOfPrefix,
  LIMITS,
  PALETTE_VERSION,
  SOURCES,
  TIMING,
  type ActivateResult,
  type Availability,
  type Chip,
  type CommandOutcome,
  type CommandRef,
  type Description,
  type ErrorHook,
  type Focus,
  type KeyInput,
  type KeyOutcome,
  type Memo,
  type ModifierEvent,
  type Note,
  type OpenHow,
  type OpenResult,
  type OpenPalette,
  type PaletteKind,
  type PalettePicker,
  type PaletteSeam,
  type PaletteState,
  type PersistedPalette,
  type Provider,
  type RecordInput,
  type Recent,
  type Registration,
  type Route,
  type Row,
  type Scheduler,
  type SearchScope,
  type Section,
  type SectionRef,
} from './types';
import { addListener, tellPresent } from '../../../listen';

// The store: one immutable snapshot, `subscribe`, and the operations. It is the shape `useSyncExternalStore` wants (`getSnapshot` and `subscribe`), and nothing in it knows React. The
// tab model's store (../tabs/store.ts) is the pattern. The snapshot is the whole palette as data (rows, sections, the active row, the status runs, the keys of the footer, the sentence);
// the view draws it and calls the operations. What a key does, what a row does when it is chosen, and the order of everything, are decided here.

export type PaletteOptions = PaletteSeam & {
  /** The recents to start with: what `restoreRecents` read. */
  readonly initial?: readonly Recent[] | undefined;
  /** Timers and the clock. Default: the platform's. A test drives its own. */
  readonly scheduler?: Scheduler | undefined;
  /** Which key is the command key: Command on macOS, Control elsewhere (S64). Default `other`. */
  readonly platform?: 'mac' | 'other' | undefined;
  /** Hears every failure of a plugin's code. Default: the console. */
  readonly onError?: ErrorHook | undefined;
  /** Whether the host can open a window of its own (Shift+Enter, S64). Default `false`: the footer does not say New window and the key is refused with the reason, until a host that can says so. */
  readonly windows?: boolean | undefined;
  /** Whether choosing a row records its own route as a recent. Default `true`. A host that records what its tab model made of the open (the route with the connection the tab was given) turns it off and does. */
  readonly recordOpens?: boolean | undefined;
};

/** What the view has drawn of the list (`PaletteStore.setShown`). */
export type Shown = { readonly rows: () => number; readonly active: () => string };

export type PaletteStore = {
  readonly getSnapshot: () => PaletteState;
  /** Called after every change of the snapshot, and never for an operation that changed nothing. Returns the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Called with the new value when what `select` reads changed by `equals` (default `Object.is`). */
  readonly subscribeTo: <T>(
    select: (state: PaletteState) => T,
    listener: (value: T, previous: T) => void,
    equals?: (a: T, b: T) => boolean,
  ) => () => void;

  /** Registers a source of results (the host's, `plugin: 'host'`, or a plugin's). A provider that is not valid is refused, with the reason. Registered again under its id it replaces the one before. */
  readonly registerProvider: (provider: Provider) => Registration;
  /** A plugin left (PO1): its providers, its pending requests and its rows go in one change, and so do the chips that narrowed the search to it. */
  readonly removePlugin: (plugin: string) => boolean;
  /** An authorization boundary changed what sources may show. Drop the frame and ask again if open. */
  readonly invalidate: () => void;
  /**
   * What the static providers say changed (a tab opened, a command became unavailable): the list is made again. `moved`: the shell went somewhere else while the palette was open, and Recent leaves out the place the
   * user is on, so it is the new one; the query and the chips stay.
   */
  readonly refresh: (moved?: { readonly route: Route | undefined }) => void;
  /** Refreshes one local provider against the current query. An invalidation also discards the visible frame. */
  readonly refreshSource: (id: string, invalidate?: boolean) => boolean;

  /** Opening a picker replaces the current search; it keeps the same modal surface. */
  readonly open: (options?: OpenPalette) => boolean;
  readonly close: () => boolean;
  readonly toggle: (options?: OpenPalette) => boolean;

  /** What the input holds. A first character that names a kind is taken into the kind (S67). */
  readonly setQuery: (text: string) => void;
  readonly compositionStart: () => void;
  /** The IME finished with `text`: only now is it searched. */
  readonly compositionEnd: (text: string) => void;
  readonly setKind: (kind: PaletteKind) => boolean;
  readonly showSources: (frameRevision?: number) => boolean;
  readonly showResults: () => boolean;

  /**
   * The view says, when the store asks, what it has drawn: how many rows of the list are on screen, counted from its first (a group may only be put above another that starts after them), and which row of the results it
   * last drew as active, on screen or not (only that one has led for good). Returns the function that ends it.
   */
  readonly setShown: (shown: Shown) => () => void;

  /** `→`, or a row's `›`: search inside the row (the active one by default). */
  readonly enter: (id?: string, frameRevision?: number) => boolean;
  /** Accept: runs the accept command of the suggestion a row shows (the active row by default). */
  readonly accept: (id?: string, frameRevision?: number) => ActivateResult;
  readonly removeChip: (index: number) => boolean;
  readonly selectChip: (index: number) => boolean;
  /** Search everywhere: the chips go, the query stays. */
  readonly clearChips: () => boolean;

  readonly move: (
    delta: number,
    options?: { readonly wrap?: boolean | undefined; readonly frameRevision?: number | undefined },
  ) => boolean;
  /** The pointer moved to a row: it is the active row, and the user's. */
  readonly focus: (id: string, frameRevision?: number) => boolean;
  /** Enter, or a click, on a row (the active one by default). Supply the rendered revision for a UI gesture. */
  readonly activate: (
    id?: string,
    how?: ModifierEvent | OpenHow,
    frameRevision?: number,
  ) => ActivateResult;
  /** A key pressed in the input or on a chip: what it did, and where the focus goes. */
  readonly key: (input: KeyInput) => KeyOutcome;

  readonly retry: (source: string, frameRevision?: number) => boolean;
  readonly retryAll: () => number;

  /** Remembers a place the user went to (a tab they switched to, a page they opened another way). */
  readonly record: (input: RecordInput) => boolean;
  readonly clearRecents: () => boolean;
  /** What the session saves; see `restoreRecents` for the way back and `createPaletteSaver` for the writing. */
  readonly serialise: () => PersistedPalette;
  /** Stops listening, drops the timers and the requests. */
  readonly dispose: () => void;
};

type Core = {
  open: boolean;
  query: string;
  /** The last query that was typed or composed, not a composition in progress: the prefix rule asks if it was empty. */
  applied: string;
  kind: PaletteKind;
  view: 'results' | 'sources';
  chips: readonly Chip[];
  memo: readonly Memo[];
  chip: number;
  composing: boolean;
  /** The chosen row ID; empty while Enter follows the first available result. */
  active: string;
  /** The person chose the row as one of another connection. */
  away: boolean;
  /** Keep a targeted choice by ID, even after the source drops that row. */
  guardedFocus: boolean;
  /** An implicit targeted choice stays pinned until the next search or explicit selection. */
  guardedDefault: string;
  /** The row Enter was for as the search was first shown. It stays so while it is in the list, whatever is shown after it. */
  led: string;
  /** `led` was seen drawn as active at some time since it came to lead: it stays, also after its row has left and nothing is drawn active. */
  ledDrawn: boolean;
  current: Route | undefined;
  running: string;
  notice: string;
  recents: readonly Recent[];
};

type Selection = Pick<Core, 'active' | 'away' | 'guardedFocus'>;
type Frame = Pick<
  PaletteState,
  | 'frameQuery'
  | 'sections'
  | 'rows'
  | 'active'
  | 'activeIndex'
  | 'focused'
  | 'note'
  | 'total'
  | 'folded'
  | 'sources'
  | 'runs'
  | 'hints'
  | 'sentence'
  | 'notice'
  | 'waiting'
  | 'later'
  | 'nothing'
>;
type Wanted = { readonly list: readonly AsyncSource[]; readonly overflow: number };

const EMPTY = Object.freeze([]);

const fresh = (recents: readonly Recent[]): Core => ({
  open: false,
  query: '',
  applied: '',
  kind: 'all',
  view: 'results',
  chips: EMPTY,
  memo: EMPTY,
  chip: -1,
  composing: false,
  active: '',
  away: false,
  guardedFocus: false,
  guardedDefault: '',
  led: '',
  ledDrawn: false,
  current: undefined,
  running: '',
  notice: '',
  recents,
});

function guardsCommand(row: Row | undefined): boolean {
  return row?.action.type === 'run' && row.action.command.requireReselection === true;
}

function selectionOf(row: Row | undefined): Selection {
  return {
    active: row?.id ?? '',
    away: row?.elsewhere === true,
    guardedFocus: row?.action.type === 'resolve' || guardsCommand(row),
  };
}

const ASYNC_KINDS: readonly PaletteKind[] = ['all', 'goto', 'commands'];
const BUILTIN_SECTIONS: readonly string[] = ['tabs', 'goto', 'commands', 'settings'];
const RECENT_KINDS: readonly string[] = ['page', 'home', 'scope', 'type', 'resource', 'setting'];

/** A row that is still the one it was: what it is called, what it does and whether it can be used. */
const sameRow = (a: Row, b: Row | undefined): boolean =>
  b !== undefined &&
  a.id === b.id &&
  a.name === b.name &&
  a.inert === b.inert &&
  a.availability.state === b.availability.state &&
  (a.action === b.action || JSON.stringify(a.action) === JSON.stringify(b.action));

/** A group as it is kept while its source is asked about the next query. */
const staleSection = (section: Section): Section => ({
  ...section,
  rows: Object.freeze(
    section.rows.map((row) =>
      row.stale === true ? row : Object.freeze({ ...row, inert: true, stale: true }),
    ),
  ),
});

/** The keys that are kept while the list of a new search is not shown yet, and done once it is. */
const MOVES: Readonly<Record<string, true>> = {
  ArrowDown: true,
  ArrowUp: true,
  PageDown: true,
  PageUp: true,
};

const platformScheduler: Scheduler = {
  now: () => globalThis.performance.now(),
  setTimeout: (callback, ms) => globalThis.setTimeout(callback, ms),
  clearTimeout: (handle) => {
    globalThis.clearTimeout(handle as ReturnType<typeof globalThis.setTimeout>);
  },
};

const logError: ErrorHook = (error, where) => {
  console.error(`[palette] ${where}`, error);
};

const BLANK_FRAME: Frame = Object.freeze({
  frameQuery: '',
  sections: EMPTY,
  rows: EMPTY,
  active: '',
  activeIndex: -1,
  focused: false,
  note: undefined,
  total: 0,
  folded: 0,
  sources: EMPTY,
  runs: EMPTY,
  hints: EMPTY,
  sentence: '',
  notice: '',
  waiting: '',
  later: false,
  nothing: '',
});

const closedState = (recents: readonly Recent[]): PaletteState =>
  Object.freeze({
    ...BLANK_FRAME,
    version: PALETTE_VERSION,
    open: false,
    query: '',
    kind: 'all',
    view: 'results',
    chips: EMPTY,
    memo: EMPTY,
    chip: -1,
    composing: false,
    frameRevision: 0,
    frameCurrent: false,
    searching: false,
    running: '',
    recents,
  });

export type SeedInput = {
  readonly plugin: string;
  readonly pluginName: string;
  readonly pluginIcon?: string | undefined;
  readonly pluginBrand?: string | undefined;
  readonly scope?: { readonly id: string; readonly label: string } | undefined;
  /** The connection that the scope is. */
  readonly scopeIdentity?: ContextIdentity | undefined;
  readonly scopeNoun?: string | undefined;
  readonly scopeIcon?: string | undefined;
  /** False: this plugin does not want the palette narrowed to the tab it is on (ch16 S69). */
  readonly seed?: boolean | undefined;
};

/** The chips the palette opens with when it is opened from a tab that has a scope (S69): the plugin's, then the scope's. None when the tab has no scope or its plugin opts out. */
export function seedChips(input: SeedInput): readonly Chip[] {
  if (input.scope === undefined || input.seed === false) {
    return [];
  }

  return Object.freeze([
    Object.freeze<Chip>({
      kind: 'plugin',
      id: input.plugin,
      label: input.pluginName,
      plugin: input.plugin,
      noun: 'plugin',
      icon: input.pluginIcon ?? '',
      ...(input.pluginBrand === undefined ? {} : { brand: input.pluginBrand }),
    }),
    Object.freeze<Chip>({
      kind: 'scope',
      id: input.scope.id,
      label: clip(input.scope.label, LIMITS.chipLabel),
      plugin: input.plugin,
      noun: input.scopeNoun ?? 'scope',
      icon: input.scopeIcon ?? '',
      ...(input.scopeIdentity === undefined ? {} : { identity: input.scopeIdentity }),
    }),
  ]);
}

const stable = (chips: readonly Chip[]): string =>
  chips.map((chip) => `${chip.kind}:${chip.id}`).join('|');

const messageOf = (error: unknown, fallback: string): string =>
  error instanceof Error && error.message !== '' ? error.message : fallback;

const isThenable = (value: unknown): value is PromiseLike<unknown> =>
  isObject(value) && typeof value.then === 'function';

/** A provider is valid when it has an id, a plugin, one way to answer and a section its way may use. */
function readProvider(
  provider: unknown,
):
  | { readonly ok: true; readonly entry: Omit<Entry, 'index'> }
  | { readonly ok: false; readonly reason: string } {
  if (!isObject(provider)) {
    return { ok: false, reason: 'A provider is an object.' };
  }

  const { id, plugin, match, search, section } = provider as Partial<Provider>;
  if (
    typeof id !== 'string' ||
    id.trim() === '' ||
    typeof plugin !== 'string' ||
    plugin.trim() === ''
  ) {
    return { ok: false, reason: 'A provider needs an id and the plugin it belongs to.' };
  }

  const hasMatch = typeof match === 'function';
  const hasSearch = typeof search === 'function';
  if (hasMatch === hasSearch) {
    return {
      ok: false,
      reason:
        'A provider has exactly one way to answer: `match` for a small set held in memory, or `search` for a large one asked on demand.',
    };
  }

  const pluginName =
    typeof provider.pluginName === 'string' && provider.pluginName.trim() !== ''
      ? provider.pluginName.trim()
      : sentenceCase(plugin);
  let ref: SectionRef;
  if (typeof section === 'string') {
    if (!BUILTIN_SECTIONS.includes(section) || hasSearch) {
      return {
        ok: false,
        reason: hasSearch
          ? 'A provider that answers asynchronously has a section of its own: its late rows must not move rows that are already shown.'
          : `There is no section "${section}".`,
      };
    }

    ref = { id: section, title: TITLES[section] ?? section, kind: section };
  } else if (
    isObject(section) &&
    typeof section.id === 'string' &&
    section.id.trim() !== '' &&
    typeof section.title === 'string' &&
    section.title.trim() !== ''
  ) {
    const kind = section.kind === 'commands' ? 'commands' : 'goto';
    ref = {
      id: `${plugin}:${section.id}`,
      title: plugin === 'host' ? section.title.trim() : `${pluginName} · ${section.title.trim()}`,
      kind,
    };
  } else {
    return {
      ok: false,
      reason: "A section is one of the host's (tabs, goto, commands, settings) or `{ id, title }`.",
    };
  }

  const limit =
    typeof provider.limit === 'number' && Number.isFinite(provider.limit) && provider.limit >= 1
      ? Math.min(LIMITS.rowsPerProvider, Math.floor(provider.limit))
      : LIMITS.rowsPerProvider;
  const pluginIcon =
    typeof provider.pluginIcon === 'string' && provider.pluginIcon !== ''
      ? provider.pluginIcon
      : undefined;
  const pluginBrand =
    typeof provider.pluginBrand === 'string' && provider.pluginBrand !== ''
      ? provider.pluginBrand
      : undefined;
  const title =
    typeof provider.title === 'string' && provider.title.trim() !== '' ? provider.title.trim() : id;
  return {
    ok: true,
    entry: {
      provider: provider as Provider,
      mode: hasMatch ? 'match' : 'search',
      ref,
      owner: { provider: id, plugin, pluginName, pluginIcon, pluginBrand, section: ref.id },
      pluginName,
      title,
      limit,
    },
  };
}

export function createPaletteStore(options: PaletteOptions): PaletteStore {
  const scheduler = options.scheduler ?? platformScheduler;
  const onError = options.onError ?? logError;
  const platform = options.platform ?? 'other';
  let core: Core = fresh(Object.freeze([...(options.initial ?? [])]));
  let state: PaletteState = closedState(core.recents);
  let displayed = BLANK_FRAME;
  let results = BLANK_FRAME;
  let details = BLANK_FRAME;
  let resultRunning = '';
  let detailChoice: Selection = selectionOf(undefined);
  let resultsCurrent = false;
  let resultsDirty = false;
  let detailsDirty = false;
  // The sources of the host's own index, which a search waits a moment for; those of them that were not in time are shown below, with the sources that are not in memory.
  let awaited: ReadonlySet<string> = new Set();
  let late: ReadonlySet<string> = new Set();
  let waiting: unknown;
  // The sources below that have a group, in the order the groups stand; what each showed of the query before, greyed until it answers; and those whose group the person asked to see whole.
  let arrived: string[] = [];
  let old: ReadonlyMap<string, Section> = new Map();
  let whole: ReadonlySet<string> = new Set();
  let onScreen: Shown | undefined;
  // Keys pressed while the list of a new search was not shown yet, or had nothing to use yet (`awaitsRows`): those are `searched`, for an answer that is still to come.
  let held: Array<KeyInput & { readonly searched?: boolean }> = [];
  let replay: () => void = () => undefined;
  const listeners = new Set<() => void>();
  const entries = new Map<string, Entry>();
  let sequence = 0;
  let memo: { readonly input: ComposeInput; readonly fixed: StaticResult } | undefined;
  let overflow = 0;
  let announced = '';
  let settle: unknown;
  let session = 0;
  let boundary = 0;
  let batching = 0;
  let opening: AbortController | undefined;
  let picker: PalettePicker | undefined;
  let pickerLabels: PaletteState['picker'];
  let disposed = false;

  const guarded = <T>(run: () => T, fallback: T, where: string): T => {
    try {
      return run();
    } catch (error) {
      onError(error, where);
      return fallback;
    }
  };

  const seam: Seam = {
    availability: (route) => {
      const answer = guarded<unknown>(
        () => options.availability?.(route),
        undefined,
        `availability() of ${route.plugin}`,
      );
      if (isObject(answer) && answer.state === 'unavailable') {
        return Object.freeze({
          state: 'unavailable',
          reason: typeof answer.reason === 'string' ? answer.reason : '',
        });
      }

      return isObject(answer) && answer.state === 'degraded'
        ? Object.freeze({
            state: 'degraded',
            ...(typeof answer.reason === 'string' ? { reason: answer.reason } : {}),
          })
        : AVAILABLE;
    },
    describe: (route) => {
      const answer = guarded<unknown>(
        () => options.describe?.(route),
        undefined,
        `describe() of ${route.plugin}`,
      );
      return isObject(answer) ? (answer as Description) : undefined;
    },
    placeOf: (route) =>
      guarded(() => options.placeOf?.(route), undefined, `placeOf() of ${route.plugin}`) ??
      routeKey(route),
    // A row of which it cannot be said is not one of the scope.
    isElsewhere: (opens, scope) =>
      guarded(() => options.isElsewhere?.(opens, scope) === true, true, 'isElsewhere()'),
    onError,
  };

  const scopeOf = (): SearchScope => {
    const below = core.chips.slice(1);
    return {
      plugin: core.chips[0]?.plugin ?? null,
      chips: below,
      scope: below[0] ?? null,
      kind: core.kind,
    };
  };

  const fixedOf = (): NonNullable<typeof memo> => {
    if (memo === undefined) {
      const query = core.applied;
      const input: ComposeInput = {
        query,
        words: wordsOf(query),
        kind: core.kind,
        chips: core.chips,
        scope: scopeOf(),
        entries: [...entries.values()],
        recents: core.recents,
        current: core.current,
        seam,
      };
      memo = { input, fixed: composeStatic(input) };
    }

    return memo;
  };

  const sourceRows = (
    answers: readonly Answer[],
    reports: ReadonlyMap<string, SyncReport>,
  ): Row[] => {
    const rows: Row[] = [];
    for (const answer of answers) {
      const who = `${answer.source.pluginName} · ${answer.source.title}`;
      let word = '';
      let availability: Availability = AVAILABLE;
      let context = `${plural(answer.rows.length, 'result')}${answer.ms > 0 ? ` · ${String(answer.ms)} ms` : ''}${answer.live ? '' : ' · no live updates'}`;
      if (answer.state === 'pending') {
        [word, availability, context] = ['Searching…', { state: 'degraded', reason: '' }, ''];
      } else if (answer.state === 'error' || answer.state === 'timeout') {
        [word, availability, context] = [
          answer.word === '' ? 'Unavailable' : answer.word,
          { state: 'degraded', reason: answer.message },
          answer.message,
        ];
      } else if (answer.state === 'partial') {
        [word, availability] = [
          answer.coverage || 'Partial results',
          { state: 'degraded', reason: answer.message },
        ];
      } else if (answer.state === 'limited') {
        [word, availability] = [
          `Showing ${String(answer.rows.length)} of ${String(answer.limited)}`,
          { state: 'degraded', reason: '' },
        ];
      }

      const failed = answer.state === 'error' || answer.state === 'timeout';
      rows.push(
        ownRow({
          id: `${SOURCES}|${answer.id}`,
          section: SOURCES,
          kind: 'source',
          title: who,
          context,
          icon: 'puzzle',
          action: failed ? { type: 'retry', source: answer.id } : { type: 'none' },
          availability,
          word,
        }),
      );
    }

    for (const [id, report] of reports) {
      const who = entries.get(id);
      if (who !== undefined && report.error !== '') {
        rows.push(
          ownRow({
            id: `${SOURCES}|${id}`,
            section: SOURCES,
            kind: 'source',
            title: `${who.pluginName} · ${who.title}`,
            context: report.error,
            icon: 'puzzle',
            action: { type: 'retry', source: id },
            availability: { state: 'degraded', reason: report.error },
            word: 'Unavailable',
          }),
        );
      }
    }

    return rows;
  };

  /** Selection and the running action can change explicitly without computing search candidates again. */
  const present = (frame: Frame, view: Core['view'], wasRunning: string): Frame => {
    let { rows, sections } = frame;
    const running = view === 'results' ? core.running : '';
    if (running !== wasRunning) {
      const replacements = new Map<string, Row>();
      for (const row of rows) {
        const inert = row.id === running || row.stale === true;
        if (row.inert !== inert) {
          replacements.set(row.id, Object.freeze({ ...row, inert }));
        }
      }

      if (replacements.size > 0) {
        const replace = (row: Row): Row => replacements.get(row.id) ?? row;
        rows = Object.freeze(rows.map(replace));
        sections = Object.freeze(
          sections.map((section) =>
            section.rows.some((row) => replacements.has(row.id))
              ? Object.freeze({ ...section, rows: Object.freeze(section.rows.map(replace)) })
              : section,
          ),
        );
      }
    }

    let selected: Selection = view === 'results' ? core : detailChoice;
    // A row whose source is asked again is not gone: the choice stays, and nothing is active until it is back.
    const asked = (id: string): boolean =>
      view === 'results' &&
      picker === undefined &&
      runner
        .answers()
        .some(
          (answer) =>
            answer.state === 'pending' && id.startsWith(`${entries.get(answer.id)?.ref.id ?? ''}|`),
        );
    const chosen = rows.find((row) => row.id === selected.active);
    if (
      selected.active !== '' &&
      (chosen === undefined
        ? !selected.guardedFocus && !asked(selected.active)
        : chosen.elsewhere === true && !selected.away)
    ) {
      // The row the person moved to is gone, or opens in another connection by now. The row beside it is not their choice: the first one is active again.
      selected = selectionOf(undefined);
      if (view === 'results') {
        core = { ...core, ...selected };
      } else {
        detailChoice = selected;
      }
    }

    // A row of another connection than the palette is narrowed to is only ever the person's own choice. Beside one, with no row of the scope that can be used, nothing is active.
    const isOwn = (row: Row): boolean => row.elsewhere !== true;
    const target = selected.active || (view === 'results' ? core.guardedDefault : '');
    let index = target === '' ? -1 : rows.findIndex((row) => row.id === target);
    if (target === '') {
      index =
        view === 'results' && core.led !== ''
          ? rows.findIndex((row) => row.id === core.led && isOwn(row))
          : -1;
      if (index < 0) {
        index = rows.findIndex((row) => canPreselect(row) && isOwn(row));
        index =
          index < 0 && rows.every(isOwn) ? rows.findIndex((row) => row.stale !== true) : index;
      }

      // Only a row that can be used is kept: one that cannot gives way to the first that can.
      const row = rows[index];
      if (view === 'results' && row !== undefined && canPreselect(row)) {
        core = {
          ...core,
          led: row.id,
          ledDrawn: core.ledDrawn && core.led === row.id,
          ...(guardsCommand(row) ? { guardedDefault: row.id } : {}),
        };
      }
    }

    const active = rows[index];
    const hints =
      picker === undefined
        ? index < 0 && !rows.every(isOwn) && !runner.answers().some(isAsked)
          ? [{ keys: 'ArrowDown', label: 'to choose' }]
          : hintsOf(active, view, options.windows === true)
        : [
            ...(active !== undefined && canPreselect(active)
              ? [{ keys: 'Enter', label: 'Select' }]
              : []),
            { keys: 'Escape', label: 'Cancel' },
          ];
    return {
      ...frame,
      sections,
      rows,
      active: active?.id ?? '',
      activeIndex: index,
      focused: selected.active !== '' && rows.length > 0,
      hints: Object.freeze(hints),
      notice: core.notice,
    };
  };

  /** The rows of an arrangement in the order the list has them. */
  const orderOf = (
    input: ComposeInput,
    { sections, total }: Pick<Arranged, 'sections' | 'total'>,
    previous: readonly Row[] | undefined,
  ): readonly Row[] =>
    total > 0 && input.kind === 'all' && input.words.length > 0
      ? rankAllRows(input, sections, previous)
      : sections.flatMap((section) => section.rows);

  const composeFrame = (view: Core['view'], previous: Frame): Frame => {
    if (picker !== undefined) {
      const query = core.applied;
      const words = wordsOf(query);
      const { rows, initial } = composePicker(picker, words, seam);
      if (core.active === '' && words.length === 0 && initial !== undefined) {
        core = { ...core, ...selectionOf(initial) };
      }

      const total = rows.length;
      const note: Note | undefined =
        total > 0
          ? undefined
          : query.trim() === ''
            ? { type: 'nothing' }
            : { type: 'no-results', query: query.trim() };
      return present(
        { ...BLANK_FRAME, frameQuery: query, rows, note, total, sentence: sentenceOf(total, 0) },
        view,
        '',
      );
    }

    // Two answers can be composed before the list is drawn once: a row that was to lead and was not drawn leading gives way to whichever is first now.
    if (view === 'results' && core.led !== '' && !core.ledDrawn && onScreen !== undefined) {
      if (onScreen.active() === core.led) {
        core = { ...core, ledDrawn: true };
      } else if (core.active === '') {
        core = {
          ...core,
          led: '',
          guardedDefault: core.guardedDefault === core.led ? '' : core.guardedDefault,
        };
      }
    }

    const { input, fixed } = fixedOf();
    const answers = runner.answers();
    let sections: readonly Section[];
    let rows: readonly Row[];
    let note: Note | undefined;
    let total = 0;
    let asked = '';
    let later = false;
    let nothing = '';
    let elsewhere = 0;
    if (view === 'sources') {
      const listed = sourceRows(answers, fixed.reports);
      sections =
        listed.length === 0
          ? EMPTY
          : [
              {
                id: SOURCES,
                title: 'Sources',
                rows: listed,
                more: 0,
                to: undefined,
                source: undefined,
              },
            ];
      rows = listed;
    } else {
      const memory = answers.filter((answer) => isLocal(answer.source) && !late.has(answer.id));
      const rest = answers.filter((answer) => !memory.includes(answer));
      later = rest.length > 0;
      // What is on screen of this search already keeps its order.
      const shown = resultsCurrent ? previous : undefined;
      // What opens in other connections stands under all that the scope has or may yet have, whatever it matches.
      const known = splitElsewhere(input, fixed.sections);
      const found = splitElsewhere(
        input,
        memory.length === 0 ? EMPTY : composeAsync(input, memory),
      );
      const awayRows = known.away.length + found.away.length;
      const arranged = arrange(
        input,
        known.here,
        found.here,
        shown?.sections.filter((section) => !section.below).map((section) => section.id),
        awayRows > 0 || rest.some((answer) => answer.state === 'pending' || answer.rows.length > 0),
      );
      const first = orderOf(input, arranged, shown?.rows);
      const searched = splitElsewhere(
        input,
        composeBelow(
          input,
          inOrder(rest, previous),
          LIMITS.rows - first.length - awayRows,
          old,
          whole,
        ),
      );
      const below = [...searched.here];
      const away = [...known.away, ...found.away, ...searched.away];
      if (away.length > 0) {
        const isEmpty = first.length === 0 && below.length === 0;
        const next = isEmpty ? entries.get(answers.find(isAsked)?.id ?? '') : undefined;
        below.push(...(next === undefined ? [] : [searchingSection(next)]), awaySection(away));
        elsewhere = isEmpty ? away.filter((row) => row.kind !== 'more').length : 0;
        // Said only where every source has told all that it has.
        const isWhole =
          overflow === 0 &&
          answers.every(({ state: is, stands }) => (is === 'pending' ? stands : is) === 'ready') &&
          [...fixed.reports.values()].every(
            (report) => report.error === '' && report.limited === 0,
          );
        const scope = core.chips.find(({ kind }) => kind === 'scope');
        nothing =
          isEmpty &&
          isWhole &&
          input.kind === 'all' &&
          input.words.length > 0 &&
          scope !== undefined
            ? `Nothing in ${scope.label}`
            : '';
      }

      // What is still asked and has shown nothing. Not the host's own index, which is to answer before anyone could read that it is searched.
      asked = waitingOf(
        answers.filter(
          (answer) =>
            answer.state === 'pending' && answer.rows.length === 0 && !isLocal(answer.source),
        ),
      );
      sections = [...arranged.sections, ...below];
      rows = below.length === 0 ? first : [...first, ...below.flatMap((section) => section.rows)];
      note = arranged.note;
      total = below.reduce(
        (sum, section) =>
          sum + section.rows.filter((row) => row.kind !== 'more' && row.stale !== true).length,
        arranged.total,
      );
    }

    const runs = runsOf(entries, answers, fixed.reports, overflow);
    let sentence =
      view === 'results'
        ? sentenceOf(total, failedCount(answers, fixed.reports), { nothing, elsewhere })
        : '';
    for (const answer of answers) {
      if (view === 'results' && answer.state === 'partial' && answer.coverage !== '') {
        sentence += `. ${answer.coverage}`;
      }
    }

    return present(
      {
        ...BLANK_FRAME,
        frameQuery: input.query,
        sections: Object.freeze(
          sections.map((section) =>
            Object.freeze({ ...section, rows: Object.freeze(section.rows) }),
          ),
        ),
        rows: Object.freeze(rows),
        note,
        total,
        folded: Math.max(0, runs.length - LIMITS.runs),
        sources: Object.freeze(sourcesOf(entries, answers, fixed.reports)),
        runs: Object.freeze(runs),
        sentence,
        waiting: asked,
        later,
        nothing,
      },
      view,
      '',
    );
  };

  /**
   * The sources below in the order of their groups: that of registration, which is the rail's. A group that comes after one that is registered behind it goes above it only where that one starts past the rows on screen, and else after it:
   * a row that is shown never moves. A group on screen is one of `previous`, the frame drawn last.
   */
  const inOrder = (answers: readonly Answer[], previous: Frame): readonly Answer[] => {
    const answered = answers
      .filter((answer) => answer.rows.length > 0 || (awaitsFirst(answer) && old.has(answer.id)))
      .map((answer) => answer.id);
    arrived = arrived.filter((id) => answered.includes(id));
    const rank = (id: string): number => entries.get(id)?.index ?? 0;
    let shown: number | undefined;
    const startsOffScreen = (id: string): boolean => {
      const first = previous.sections.find((section) => section.below && section.source === id)
        ?.rows[0];
      const at = first === undefined ? -1 : previous.rows.findIndex((row) => row.id === first.id);
      shown ??= onScreen?.rows() ?? Number.POSITIVE_INFINITY;
      return at < 0 || at >= shown;
    };

    for (const id of answered
      .filter((one) => !arrived.includes(one))
      .sort((a, b) => rank(a) - rank(b))) {
      let at = arrived.length;
      while (at > 0 && rank(arrived[at - 1]) > rank(id) && startsOffScreen(arrived[at - 1])) {
        at -= 1;
      }

      arrived.splice(at, 0, id);
    }

    const at = (id: string): number => arrived.indexOf(id);
    return [...answers].sort((a, b) => at(a.id) - at(b.id));
  };

  const release = (): void => {
    scheduler.clearTimeout(waiting);
    waiting = undefined;
  };

  const staticChanged = (): void => {
    memo = undefined;
    resultsDirty = true;
    detailsDirty = true;
  };

  const build = (): PaletteState => {
    const searching = core.open && runner.pending() > 0;
    if (core.open && !core.composing) {
      const asked =
        waiting !== undefined &&
        runner.answers().some((answer) => awaited.has(answer.id) && answer.state === 'pending');
      if (resultsDirty && (resultsCurrent || !asked)) {
        if (!resultsCurrent) {
          late = new Set(
            runner
              .answers()
              .filter((answer) => awaited.has(answer.id) && answer.state === 'pending')
              .map((answer) => answer.id),
          );
          release();
        }

        const next = composeFrame('results', results);
        // Host subscriptions also request refreshes that change nothing. Only compare frames of one search.
        if (!resultsCurrent || JSON.stringify(next) !== JSON.stringify(results)) {
          results = next;
        }

        resultRunning = core.running;
        resultsDirty = false;
        resultsCurrent = true;
      }

      if (core.view === 'sources' && detailsDirty) {
        details = composeFrame('sources', details);
        detailsDirty = false;
      }

      if (
        core.view === 'results' &&
        resultsCurrent &&
        (resultRunning !== core.running || results.notice !== core.notice)
      ) {
        results = present(results, 'results', resultRunning);
        resultRunning = core.running;
      } else if (core.view === 'sources' && details.notice !== core.notice) {
        details = { ...details, notice: core.notice };
      }
    }

    const frame = !core.open ? BLANK_FRAME : core.view === 'results' ? results : details;
    const frameCurrent =
      core.open &&
      !core.composing &&
      opening === undefined &&
      (core.view === 'sources' || resultsCurrent);
    if (
      frame === displayed &&
      core.open === state.open &&
      pickerLabels === state.picker &&
      core.query === state.query &&
      core.kind === state.kind &&
      core.view === state.view &&
      core.chips === state.chips &&
      core.memo === state.memo &&
      core.chip === state.chip &&
      core.composing === state.composing &&
      core.running === state.running &&
      core.recents === state.recents &&
      frameCurrent === state.frameCurrent &&
      searching === state.searching
    ) {
      return state;
    }

    // A gesture made on an earlier drawing still holds while every row it could be on is where it was: rows that are added after them change none.
    const changed =
      frame.frameQuery !== displayed.frameQuery ||
      core.view !== state.view ||
      core.open !== state.open ||
      pickerLabels !== state.picker ||
      (frame.rows !== displayed.rows &&
        !displayed.rows.every((row, index) => sameRow(row, frame.rows[index])));
    displayed = frame;
    return Object.freeze({
      ...frame,
      version: PALETTE_VERSION,
      open: core.open,
      ...(pickerLabels === undefined ? {} : { picker: pickerLabels }),
      query: core.query,
      kind: core.kind,
      view: core.view,
      chips: core.chips,
      memo: core.memo,
      chip: core.chip,
      composing: core.composing,
      frameRevision: state.frameRevision + Number(changed),
      frameCurrent,
      searching,
      running: core.running,
      recents: core.recents,
    });
  };

  const announce = (text: string): void => {
    guarded(() => options.announce?.(text), undefined, 'announce()');
  };

  /** The sentence is told once, when the results have settled and been still for a moment (S86), and never for an empty input. */
  const armSettle = (): void => {
    scheduler.clearTimeout(settle);
    settle = undefined;
    if (
      state.frameCurrent &&
      !state.searching &&
      state.view === 'results' &&
      state.frameQuery.trim() !== '' &&
      state.sentence !== announced
    ) {
      settle = scheduler.setTimeout(() => {
        settle = undefined;
        if (
          state.frameCurrent &&
          !state.searching &&
          state.view === 'results' &&
          state.frameQuery.trim() !== '' &&
          state.sentence !== announced
        ) {
          announced = state.sentence;
          announce(state.sentence);
        }
      }, TIMING.announce);
    }
  };

  const publish = (): void => {
    const before = state;
    state = build();
    if (state === before) {
      return;
    }

    if (
      state.frameCurrent !== before.frameCurrent ||
      state.searching !== before.searching ||
      state.view !== before.view ||
      state.frameQuery !== before.frameQuery ||
      state.sentence !== before.sentence
    ) {
      armSettle();
    }

    tellPresent(listeners);

    // A kept key is for what was typed: where nothing answers it, the places offered instead are not what Enter was pressed on.
    if (held.length > 0 && state.frameCurrent) {
      if (awaitsRows()) {
        // An Enter waits for the answer. One that followed an arrow has no row to be for.
        held = held.every((input) => input.key === 'Enter')
          ? held.map((input) => ({ ...input, searched: true }))
          : [];
      } else if (state.total > 0) {
        replay();
      } else {
        held = [];
      }
    }
  };

  /** The list shows nothing of what was typed, at most rows of the query before, greyed, and tabs of other connections that nobody chose, and a source is still asked: an Enter pressed now is for its answer. */
  const awaitsRows = (): boolean =>
    state.view === 'results' &&
    state.frameCurrent &&
    state.searching &&
    state.rows.every(
      (row) => row.stale === true || (row.elsewhere === true && row.id !== state.active),
    );

  const rebuild = (): void => {
    if (disposed) {
      return;
    }

    publish();
  };

  const answered = (): void => {
    resultsDirty = true;
    detailsDirty = true;
    if (batching === 0) {
      rebuild();
    }
  };

  const runner: Runner = createRunner({
    scheduler,
    onError,
    onAnswer: () => {
      answered();
    },
    onSettled: () => {
      answered();
    },
  });

  /** One operation, one change: whatever the runner reports while it runs is folded into the one snapshot that ends it. */
  const act = <T>(run: () => T): T => {
    batching += 1;
    let result: T;
    try {
      result = run();
    } finally {
      batching -= 1;
    }

    if (batching === 0) {
      rebuild();
    }

    return result;
  };

  /** The providers that would be asked now, at most eight (S71): none for an empty unscoped query, the Tabs kind or the Settings kind. */
  const wanted = (): Wanted => {
    const query = core.applied.trim();
    if (
      !core.open ||
      picker !== undefined ||
      core.composing ||
      !ASYNC_KINDS.includes(core.kind) ||
      (query === '' && core.chips.length === 0)
    ) {
      return { list: [], overflow: 0 };
    }

    const scope = scopeOf();
    const list: AsyncSource[] = [];
    let left = 0;
    for (const entry of entries.values()) {
      if (
        entry.mode === 'search' &&
        (core.kind === 'all' || entry.ref.kind === core.kind) &&
        participates(entry, scope, onError, query)
      ) {
        if (list.length >= LIMITS.providers) {
          left += 1;
        } else {
          list.push({
            id: entry.provider.id,
            provider: entry.provider,
            owner: entry.owner,
            pluginName: entry.pluginName,
            title: entry.title,
            limit: entry.limit,
          });
        }
      }
    }

    return { list, overflow: left };
  };

  const cancelOpening = (): void => {
    const cancelled = opening;
    if (cancelled !== undefined) {
      opening = undefined;
      core = { ...core, running: '' };
      cancelled.abort();
    }
  };

  /** A boundary cannot retain any of the prior frame, even while the next one is pending. */
  const invalidateFrame = (): void => {
    boundary += 1;
    results = BLANK_FRAME;
    details = BLANK_FRAME;
    resultRunning = '';
    resultsCurrent = false;
    resultsDirty = true;
    detailsDirty = true;
    held = [];
    arrived = [];
    old = new Map();

    if (core.notice !== '' || core.led !== '') {
      core = { ...core, notice: '', led: '' };
    }

    cancelOpening();
  };

  /** The list of a search waits a moment for these sources of the host's own index. */
  const awaitLocal = (ids: readonly string[]): void => {
    release();
    awaited = new Set(ids);
    if (ids.length > 0) {
      waiting = scheduler.setTimeout(() => {
        waiting = undefined;
        rebuild();
      }, TIMING.localWait);
    }
  };

  /** Start a new search without exposing any draft results. */
  const touch = (immediate: boolean, asked?: Wanted): void => {
    staticChanged();
    resultsCurrent = false;
    announced = '';
    held = [];
    release();
    // What the sources searched showed stays in its place, greyed, until they answer. A boundary has left nothing to keep.
    old = new Map(
      results.sections.flatMap((section) =>
        section.below && section.source !== undefined
          ? [[section.source, staleSection(section)] as const]
          : [],
      ),
    );
    whole = new Set();
    core = { ...core, led: '' };
    cancelOpening();

    if (!core.composing) {
      const next = asked ?? wanted();
      overflow = next.overflow;
      runner.begin({ query: core.applied, scope: scopeOf() }, next.list, { immediate });
      awaitLocal(next.list.filter(isLocal).map((source) => source.id));
    }
  };

  /** A provider arrived or left while the palette is open: a source that is new is asked at once. */
  const sync = (): void => {
    if (!core.open || core.composing) {
      return;
    }

    const asked = wanted();
    const have = runner.answers();
    if (
      asked.list.length !== have.length ||
      asked.list.some((source, index) => source.provider !== have[index]?.source.provider)
    ) {
      touch(true, asked);
    } else {
      overflow = asked.overflow;
    }
  };

  const reset = (next: Partial<Core>): void => {
    if (next.active !== undefined) {
      cancelOpening();
    }

    core = {
      ...core,
      ...(next.active === undefined
        ? {}
        : { away: false, guardedFocus: false, guardedDefault: '', led: '' }),
      ...next,
      notice: '',
    };
  };

  // ---- the registry

  const registerProvider = (provider: Provider): Registration => {
    const read = readProvider(provider);
    if (!read.ok) {
      return { ok: false, reason: read.reason, remove: () => undefined };
    }

    const entry: Entry = {
      ...read.entry,
      index: entries.get(read.entry.provider.id)?.index ?? sequence,
    };
    sequence += 1;
    act(() => {
      const old = entries.get(entry.provider.id);
      entries.set(entry.provider.id, entry);
      staticChanged();
      if (old !== undefined) {
        invalidateFrame();
        runner.forget((source) => source.id === entry.provider.id);
      }

      sync();
    });
    return {
      ok: true,
      reason: '',
      remove: () => {
        if (entries.get(entry.provider.id) === entry) {
          act(() => {
            entries.delete(entry.provider.id);
            staticChanged();
            invalidateFrame();
            runner.forget((source) => source.id === entry.provider.id);
            sync();
          });
        }
      },
    };
  };

  const removePlugin = (plugin: string): boolean =>
    act(() => {
      const leaving = [...entries.values()].filter((entry) => entry.provider.plugin === plugin);
      if (leaving.length === 0 && core.chips[0]?.plugin !== plugin) {
        return false;
      }

      for (const entry of leaving) {
        entries.delete(entry.provider.id);
      }

      invalidateFrame();
      if (core.chips[0]?.plugin === plugin) {
        reset({ chips: [], memo: [], chip: -1, active: '', view: 'results' });
      }

      // Host-owned sources may also search across plugins; an old answer can still name the one that left.
      touch(true);

      return true;
    });

  // ---- the lifecycle

  const open = (opening: OpenPalette = {}): boolean =>
    act(() => {
      if (disposed || (core.open && opening.picker === undefined)) {
        return false;
      }

      picker = opening.picker;
      pickerLabels =
        picker === undefined
          ? undefined
          : Object.freeze({ title: picker.title, placeholder: picker.placeholder });
      const query = (opening.query ?? '').slice(0, LIMITS.query);
      const kind = picker === undefined ? (opening.kind ?? 'all') : 'commands';
      const chips =
        picker === undefined
          ? Object.freeze([...(opening.scope ?? [])].slice(0, LIMITS.chips))
          : EMPTY;
      session += 1;
      core = {
        ...fresh(core.recents),
        open: true,
        query,
        applied: query,
        kind,
        chips,
        memo: chips.map(() => ({ query: '', kind, active: '' })),
        current: opening.current,
      };
      invalidateFrame();
      touch(true);
      return true;
    });

  const close = (): boolean =>
    act(() => {
      if (!core.open) {
        return false;
      }

      session += 1;
      invalidateFrame();
      runner.stop();
      release();
      scheduler.clearTimeout(settle);
      settle = undefined;
      memo = undefined;
      core = fresh(core.recents);
      picker = undefined;
      pickerLabels = undefined;
      detailChoice = selectionOf(undefined);
      overflow = 0;
      return true;
    });

  // ---- the input

  /** The text of the input after it was typed (or composed): the first character may name a kind, and everything is asked again. */
  const apply = (raw: string, force: boolean): void => {
    let value = raw.slice(0, LIMITS.query);
    let kind = core.kind;
    const prefix = picker !== undefined || value === '' ? undefined : kindOfPrefix(value.charAt(0));
    if (core.applied === '' && prefix !== undefined && !core.composing) {
      kind = prefix;
      value = value.slice(1);
    }

    if (!force && value === core.query && kind === core.kind && core.view === 'results') {
      return;
    }

    if (kind !== core.kind) {
      invalidateFrame();
    }

    resultsCurrent = false;
    reset({ query: value, applied: value, kind, active: '', chip: -1, view: 'results' });
    touch(false);
  };

  const setQuery = (text: string): void => {
    act(() => {
      if (disposed || !core.open) {
        return;
      }

      if (core.composing) {
        // The input follows the IME. The last complete frame stays until the composed text settles.
        const value = text.slice(0, LIMITS.query);
        if (value !== core.query) {
          reset({ query: value });
        }

        return;
      }

      apply(text, false);
    });
  };

  const setKind = (kind: PaletteKind): boolean =>
    act(() => {
      if (!core.open || picker !== undefined || (kind === core.kind && core.view === 'results')) {
        return false;
      }

      if (kind === core.kind) {
        return showResults();
      }

      invalidateFrame();
      reset({ kind, active: '', chip: -1, view: 'results' });
      touch(true);

      return true;
    });

  const showResults = (): boolean =>
    act(() => {
      if (!core.open || core.view === 'results') {
        return false;
      }

      reset({ view: 'results' });
      return true;
    });

  const showSources = (frameRevision?: number): boolean =>
    act(() => {
      if (
        disposed ||
        !core.open ||
        picker !== undefined ||
        core.composing ||
        core.view === 'sources' ||
        !matchesFrame(frameRevision)
      ) {
        return false;
      }

      detailChoice = selectionOf(undefined);
      detailsDirty = true;
      held = [];
      reset({ view: 'sources' });
      cancelOpening();
      return true;
    });

  // ---- the chips (S69)

  const rowOf = (id: string | undefined): Row | undefined =>
    id === undefined ? state.rows[state.activeIndex] : state.rows.find((row) => row.id === id);

  const matchesFrame = (revision: number | undefined): boolean =>
    revision === undefined || revision === state.frameRevision;
  const canUseRows = (revision: number | undefined): boolean =>
    !disposed &&
    core.open &&
    !core.composing &&
    opening === undefined &&
    core.view === state.view &&
    state.frameCurrent &&
    (core.view === 'sources' ? details === displayed : resultsCurrent && results === displayed) &&
    matchesFrame(revision);

  const choose = (row: Row | undefined): void => {
    const selection = selectionOf(row);
    if (core.view === 'results') {
      reset(selection);
      results = present(results, 'results', resultRunning);
      resultRunning = core.running;
    } else {
      detailChoice = selection;
      reset({});
      details = present(details, 'sources', '');
    }
  };

  const pluginChip = (plugin: string): Chip => {
    const entry = [...entries.values()].find((candidate) => candidate.provider.plugin === plugin);
    return {
      kind: 'plugin',
      id: plugin,
      label: clip(entry?.pluginName ?? sentenceCase(plugin), LIMITS.chipLabel),
      plugin,
      noun: 'plugin',
      icon: entry?.owner.pluginIcon ?? '',
      ...(entry?.owner.pluginBrand === undefined ? {} : { brand: entry.owner.pluginBrand }),
    };
  };

  const enter = (id?: string, frameRevision?: number): boolean =>
    act(() => {
      if (!canUseRows(frameRevision)) {
        return false;
      }

      const row = rowOf(id);
      if (row?.into === undefined || row.inert) {
        return false;
      }

      const was: Memo = { query: core.query, kind: core.kind, active: core.active };
      let chips = [...core.chips];
      let memos = [...core.memo];
      if (chips.length === 0 || chips[0]?.plugin !== row.plugin) {
        chips = [pluginChip(row.plugin)];
        memos = [was];
      }

      if (!chips.some((chip) => chip.kind === row.into?.kind) && chips.length < LIMITS.chips) {
        chips.push(chipOf(row.into, row.plugin));
        memos.push(was);
      }

      if (stable(chips) === stable(core.chips)) {
        return false;
      }

      invalidateFrame();
      reset({ chips, memo: memos, query: '', applied: '', active: '', chip: -1, view: 'results' });
      touch(true);
      return true;
    });

  const removeChip = (index: number): boolean =>
    act(() => {
      if (!core.open || index < 0 || index >= core.chips.length) {
        return false;
      }

      const back = core.memo[index] ?? { query: '', kind: core.kind, active: '' };
      invalidateFrame();
      reset({
        chips: core.chips.slice(0, index),
        memo: core.memo.slice(0, index),
        query: back.query,
        applied: back.query,
        active: back.active,
        chip: -1,
        view: 'results',
      });
      touch(true);
      return true;
    });

  const selectChip = (index: number): boolean =>
    act(() => {
      if (!core.open || index < 0 || index >= core.chips.length || core.chip === index) {
        return false;
      }

      held = [];
      core = { ...core, chip: index };
      return true;
    });

  const clearChips = (): boolean =>
    act(() => {
      if (!core.open || core.chips.length === 0) {
        return false;
      }

      invalidateFrame();
      reset({ chips: [], memo: [], chip: -1, active: '', view: 'results' });
      touch(true);
      return true;
    });

  // ---- the active row

  const move: PaletteStore['move'] = (delta, moving = {}) =>
    act(() => {
      const rows = state.rows.filter((row) => row.stale !== true);
      if (!canUseRows(moving.frameRevision) || rows.length === 0 || delta === 0) {
        return false;
      }

      const at = rows.findIndex((row) => row.id === state.active);
      const from = at < 0 ? (delta > 0 ? -1 : 0) : at;
      const raw = from + delta;
      const index =
        moving.wrap === false
          ? Math.max(0, Math.min(rows.length - 1, raw))
          : ((raw % rows.length) + rows.length) % rows.length;
      const row = rows[index];
      if (row?.id === state.active && state.focused) {
        return false;
      }

      choose(row);
      return true;
    });

  const focus = (id: string, frameRevision?: number): boolean =>
    act(() => {
      if (!canUseRows(frameRevision)) {
        return false;
      }

      const row = rowOf(id);
      if (row === undefined || row.stale === true || (state.active === id && state.focused)) {
        return false;
      }

      choose(row);
      return true;
    });

  // ---- recents

  const remember = (input: RecordInput): boolean => {
    const made = recentOf(input, seam.describe);
    if (made === undefined) {
      return false;
    }

    const next = record(core.recents, made, seam.placeOf);
    if (next === core.recents) {
      return false;
    }

    core = { ...core, recents: next };
    staticChanged();
    return true;
  };

  const rememberRow = (row: Row): void => {
    if (row.route === undefined || row.kind === 'command' || row.kind === 'tool') {
      return;
    }

    const kind = RECENT_KINDS.includes(row.kind) ? (row.kind as Recent['kind']) : 'page';
    remember({
      route: row.route,
      kind,
      ...(row.kind === 'tab' ? {} : { noun: row.noun }),
      title: row.title.text,
      context: row.context.text,
      icon: row.tile?.icon ?? '',
      tone: row.tile?.tone ?? 'neutral',
      subject: row.tile?.subject,
    });
  };

  // ---- what a row does

  const refuse = (
    reason: Extract<ActivateResult, { status: 'refused' }>['reason'],
    message: string,
    say: boolean,
  ): ActivateResult => {
    core = { ...core, notice: message };
    if (say) {
      announce(message);
    }

    return { status: 'refused', reason, message };
  };

  const finishCommand = (
    row: Row,
    ref: CommandRef,
    outcome: CommandOutcome,
    mine: number,
    from: number,
  ): CommandOutcome => {
    if (mine !== session || !core.open) {
      return outcome;
    }

    core = { ...core, running: '' };
    const refused = outcome === false || (isObject(outcome) && outcome.ok === false);
    if (refused && from === boundary) {
      core = {
        ...core,
        notice: `${row.title.text}: ${isObject(outcome) && typeof outcome.reason === 'string' && outcome.reason !== '' ? outcome.reason : 'It could not run.'}`,
      };
      announce(core.notice);
    } else if (!refused && isObject(outcome) && outcome.refresh === true) {
      touch(true);
    }

    if (!refused && ref.keepOpen !== true && !(isObject(outcome) && outcome.keepOpen === true)) {
      close();
    }

    return outcome;
  };

  const run = (row: Row, ref: CommandRef): ActivateResult => {
    if (core.running !== '') {
      return refuse('busy', `${row.title.text}: another command is still running.`, false);
    }

    if (options.run === undefined) {
      return refuse('invalid', `${row.title.text}: there is no way to run commands here.`, true);
    }

    const mine = session;
    const from = boundary;
    const failed = (error: unknown): false => {
      onError(error, `run() of ${ref.id}`);
      if (mine === session && core.open) {
        core = { ...core, running: '' };
        if (from === boundary) {
          const notice = `${row.title.text}: ${messageOf(error, 'It could not run.')}`;
          core = { ...core, notice };
          announce(notice);
        }
      }

      return false;
    };

    core = { ...core, running: row.id, notice: '' };
    let outcome: CommandOutcome | Promise<CommandOutcome>;
    try {
      outcome = options.run(ref, { source: 'palette' });
    } catch (error) {
      failed(error);
      return { status: 'ran', outcome: 'refused', done: undefined };
    }

    if (isThenable(outcome)) {
      const done = Promise.resolve(outcome).then(
        (value) => act(() => finishCommand(row, ref, value, mine, from)),
        (error: unknown) => act(() => failed(error)),
      );
      return { status: 'ran', outcome: 'pending', done };
    }

    const settled = finishCommand(row, ref, outcome, mine, from);
    return {
      status: 'ran',
      outcome:
        settled === false || (isObject(settled) && settled.ok === false) ? 'refused' : 'done',
      done: undefined,
    };
  };

  const openDeferred = (row: Row, ref: string, how: OpenHow): ActivateResult => {
    const resolve = options.openDeferred;
    if (resolve === undefined) {
      return refuse('invalid', `${row.title.text} cannot be opened.`, true);
    }

    if (core.running !== '') {
      return refuse('busy', `${row.title.text}: another action is still running.`, false);
    }

    const pending = new AbortController();
    const mine = session;
    opening = pending;
    // The initiating row remains selected even though it is inert while resolving.
    core = { ...core, ...selectionOf(row), running: row.id, notice: '' };
    const settled = (
      dispatch: (() => OpenResult | undefined) | undefined,
    ): OpenResult | undefined =>
      act(() => {
        if (opening !== pending) {
          return undefined;
        }

        const target = resultsCurrent
          ? results.rows.find((candidate) => candidate.id === row.id)
          : undefined;
        const current =
          target?.action.type === 'resolve' &&
          target.action.ref === ref &&
          target.availability.state !== 'unavailable';
        // Native navigation may synchronously refresh or invalidate the results. Publish only after dispatch and dismissal.
        const result =
          current && dispatch !== undefined
            ? guarded(dispatch, undefined, 'open() of the tab model')
            : undefined;
        const stillOpening = opening === pending;
        if (stillOpening) {
          opening = undefined;
          core = { ...core, running: '' };
        }

        if (result !== undefined && result.status !== 'refused') {
          if (session === mine) {
            close();
          }

          return result;
        }

        if (current && stillOpening) {
          refuse(
            'unavailable',
            result?.message ?? 'This observed resource is no longer available.',
            true,
          );
          return result;
        }

        return undefined;
      });

    const done = (async () => {
      let dispatch: (() => OpenResult | undefined) | undefined;
      try {
        dispatch = await resolve(ref, { how, source: 'search' }, pending.signal);
      } catch (error) {
        if (opening === pending) {
          onError(error, 'openDeferred() of the tab model');
        }
      }

      return settled(dispatch);
    })();
    return { status: 'resolving', done };
  };

  const accept: PaletteStore['accept'] = (id, frameRevision) =>
    act((): ActivateResult => {
      if (!canUseRows(frameRevision)) {
        return {
          status: 'refused',
          reason: core.open && !core.composing ? 'inert' : 'none',
          message: 'There is nothing to accept.',
        };
      }

      const row = rowOf(id);
      const suggestion = row?.suggestion;
      if (
        row === undefined ||
        suggestion === undefined ||
        row.inert ||
        row.availability.state === 'unavailable'
      ) {
        return { status: 'refused', reason: 'invalid', message: 'There is nothing to accept.' };
      }

      return run(row, suggestion.accept);
    });

  const activate: PaletteStore['activate'] = (id, how, frameRevision) =>
    act((): ActivateResult => {
      if (!canUseRows(frameRevision)) {
        return {
          status: 'refused',
          reason: core.open && !core.composing ? 'inert' : 'none',
          message: 'There is nothing to open.',
        };
      }

      const row = rowOf(id);
      if (row === undefined) {
        return { status: 'refused', reason: 'none', message: 'There is nothing to open.' };
      }

      if (row.inert) {
        return refuse('inert', `${row.title.text} is still loading.`, false);
      }

      const { action } = row;
      switch (action.type) {
        case 'kind':
          setKind(action.kind);
          return { status: 'changed' };
        case 'everywhere':
          clearChips();
          return { status: 'changed' };
        case 'retry':
          retry(action.source);
          return { status: 'changed' };
        case 'expand':
          whole = new Set([...whole, action.source]);
          resultsDirty = true;
          // The rows it brings come after the one before it, which is the active one from here.
          choose(state.rows[state.rows.findIndex((each) => each.id === row.id) - 1]);
          return { status: 'changed' };
        case 'none':
          return refuse('invalid', `${row.title.text} cannot be opened.`, false);
        case 'run':
          // A command acts: it ignores the modifiers, and the host revalidates it just before it runs (S64).
          if (row.availability.state === 'unavailable') {
            return refuse(
              'unavailable',
              `${row.title.text}: ${row.availability.reason === '' ? 'Unavailable' : row.availability.reason}`,
              true,
            );
          }

          if (picker !== undefined && core.running === '') {
            choose(row);
          }

          return run(row, action.command);
        case 'resolve':
        case 'open':
        case 'activate':
          break;
      }

      if (row.availability.state === 'unavailable') {
        return refuse(
          'unavailable',
          `${row.title.text}: ${row.availability.reason === '' ? 'Unavailable' : row.availability.reason}`,
          true,
        );
      }

      const disposition: OpenHow = typeof how === 'string' ? how : dispositionOf(how, { platform });
      if (disposition === 'window' && options.windows !== true) {
        return refuse('invalid', 'This window cannot open another one yet.', true);
      }

      if (action.type === 'resolve') {
        return openDeferred(row, action.ref, disposition);
      }

      const result = guarded(
        () => {
          if (action.type === 'activate') {
            // A tab's own row switches to it; another key opens its place, when it has one.
            return disposition === 'smart' || action.destination === undefined
              ? options.activate?.(action.tab)
              : options.open(action.destination, { how: disposition, source: 'search' });
          }

          return options.open(action.destination, { how: disposition, source: 'search' });
        },
        undefined,
        'open() of the tab model',
      );
      if (result === undefined) {
        return refuse('invalid', `${row.title.text} could not be opened.`, true);
      }

      if (result.status === 'refused') {
        if (action.type === 'activate' && result.reason === 'missing') {
          return refuse('closed', `${row.title.text} is closed`, true);
        }

        core = { ...core, notice: result.message };
        return { status: 'opened', result };
      }

      if (options.recordOpens !== false) {
        rememberRow(row);
      }

      close();
      return { status: 'opened', result };
    });

  const retry = (source: string, frameRevision?: number): boolean =>
    act(() => {
      if (!canUseRows(frameRevision)) {
        return false;
      }

      if (runner.answers().some((answer) => answer.id === source) || source === '@live') {
        const started = runner.retry(source);
        if (started) {
          resultsDirty = true;
          detailsDirty = true;
        }

        return started;
      }

      // A synchronous provider that failed answers again on the next composition.
      if (entries.has(source)) {
        staticChanged();
        return true;
      }

      return false;
    });

  const retryAll = (): number =>
    act(() => {
      if (!canUseRows(undefined)) {
        return 0;
      }

      const count = runner.retryAll();
      if (count > 0) {
        resultsDirty = true;
        detailsDirty = true;
      }

      const failed = [...(memo?.fixed.reports.values() ?? [])].filter(
        (report) => report.error !== '',
      ).length;
      if (failed > 0) {
        staticChanged();
      }

      return count + failed;
    });

  // ---- the keys (S66, S69, S70)

  const hands = (target: 'input' | 'chip', index = 0): Focus =>
    target === 'chip' ? { target: 'chip', index } : { target: 'input', caret: 'end' };

  const key = (input: KeyInput): KeyOutcome => {
    if (disposed || !core.open || core.composing || input.isComposing === true) {
      return { handled: false };
    }

    const mod = input.metaKey === true || input.ctrlKey === true;
    const plain = !mod && input.altKey !== true && input.shiftKey !== true;
    if (input.key === 'Escape' && plain) {
      if (core.view === 'sources') {
        showResults();
        return { handled: true, focus: hands('input') };
      }

      close();
      return { handled: true };
    }

    const moves = Object.hasOwn(MOVES, input.key) && !mod && input.altKey !== true;
    if (
      input.target !== 'chip' &&
      core.view === 'results' &&
      ((waiting !== undefined && !resultsCurrent && (input.key === 'Enter' || moves)) ||
        (input.key === 'Enter' && awaitsRows()))
    ) {
      held.push({ ...input, frameRevision: undefined, searched: awaitsRows() });
      return { handled: true };
    }

    // The person moves on, also out of the field: an Enter that waits for rows is no longer wanted.
    if (moves || input.key === 'Tab') {
      held = [];
    }

    if (input.target === 'chip') {
      const index = input.index ?? core.chip;
      const last = core.chips.length - 1;
      switch (input.key) {
        case 'ArrowLeft':
          selectChip(Math.max(0, index - 1));
          return { handled: true, focus: hands('chip', Math.max(0, index - 1)) };
        case 'ArrowRight':
          if (index < last) {
            selectChip(index + 1);
            return { handled: true, focus: hands('chip', index + 1) };
          }

          act(() => {
            core = { ...core, chip: -1 };
          });
          return { handled: true, focus: { target: 'input', caret: 'start' } };
        case 'Home':
          selectChip(0);
          return { handled: true, focus: hands('chip', 0) };
        case 'End':
          selectChip(last);
          return { handled: true, focus: hands('chip', last) };
        case 'Backspace':
        case 'Delete':
          if (plain) {
            removeChip(index);
            return { handled: true, focus: hands('input') };
          }

          return { handled: false };
        default:
          return { handled: false };
      }
    }

    switch (input.key) {
      case 'ArrowDown':
      case 'ArrowUp':
        if (mod || input.altKey === true) {
          return { handled: false };
        }

        move(input.key === 'ArrowDown' ? 1 : -1, { frameRevision: input.frameRevision });
        return { handled: true };
      case 'PageDown':
      case 'PageUp':
        move(input.key === 'PageDown' ? LIMITS.page : -LIMITS.page, {
          wrap: false,
          frameRevision: input.frameRevision,
        });
        return { handled: true };
      case 'Enter':
        if (input.repeat === true) {
          return { handled: true };
        }

        return {
          handled: true,
          result:
            input.altKey === true &&
            (input.metaKey === true || input.ctrlKey === true) &&
            rowOf(undefined)?.suggestion !== undefined
              ? accept(undefined, input.frameRevision)
              : activate(undefined, input, input.frameRevision),
        };
      case 'ArrowRight':
        if (
          plain &&
          input.repeat !== true &&
          input.caret?.atEnd === true &&
          enter(undefined, input.frameRevision)
        ) {
          return { handled: true, focus: hands('input') };
        }

        return { handled: false };
      case 'ArrowLeft':
        if (plain && input.caret?.atStart === true && core.chips.length > 0) {
          const last = core.chips.length - 1;
          selectChip(last);
          return { handled: true, focus: hands('chip', last) };
        }

        return { handled: false };
      case 'Backspace':
        if (plain && core.query === '') {
          if (core.view === 'sources') {
            showResults();
            return { handled: true };
          }

          if (core.chips.length > 0) {
            removeChip(core.chips.length - 1);
            return { handled: true, focus: hands('input') };
          }

          if (core.kind !== 'all') {
            setKind('all');
            return { handled: true };
          }
        }

        return { handled: false };
      default:
        return { handled: false };
    }
  };

  /**
   * Whether an Enter that was kept may be done on the row that is active now, which nobody had seen when it was pressed. A row that opens something may be; a command only where the text begins its name, and never one on the object that is
   * open; and nothing that does more than the plain Enter. It never opens in another connection. One that waited for a searched answer (`searched`) only opens: it may be seconds old, and a command acts.
   */
  const keptEnterMay = (input: KeyInput & { readonly searched?: boolean }): boolean => {
    const row = state.rows[state.activeIndex];
    if (
      row === undefined ||
      row.elsewhere === true ||
      ((input.metaKey === true || input.ctrlKey === true) && input.altKey === true)
    ) {
      return false;
    }

    return (
      row.action.type !== 'run' ||
      (input.searched !== true &&
        !guardsCommand(row) &&
        row.title.text.toLowerCase().startsWith(core.applied.trim().toLowerCase()))
    );
  };

  replay = (): void => {
    const pressed = held;
    held = [];
    let moved = false;
    for (const input of pressed) {
      moved ||= input.key !== 'Enter';
      // After a kept arrow the row is one in a list nobody saw.
      if (input.key !== 'Enter' || (!moved && keptEnterMay(input))) {
        key(input);
      }
    }
  };

  const subscribe = (listener: () => void): (() => void) => addListener(listeners, listener);

  return {
    getSnapshot: () => state,
    subscribe,
    subscribeTo: (select, listener, equals = Object.is) => {
      let previous = select(state);
      return subscribe(() => {
        const next = select(state);
        if (!equals(previous, next)) {
          const before = previous;
          previous = next;
          listener(next, before);
        }
      });
    },

    registerProvider,
    removePlugin,
    invalidate: () => {
      act(() => {
        if (core.open) {
          invalidateFrame();
          touch(true);
        }
      });
    },
    refresh: (moved) => {
      act(() => {
        staticChanged();
        if (moved !== undefined && core.open) {
          invalidateFrame();
          core = { ...core, current: moved.route };
        }
      });
    },
    refreshSource: (id, invalidate) => {
      if (!core.open || (!invalidate && (core.composing || core.view !== 'results'))) {
        return false;
      }

      return act(() => {
        if (core.composing ? !entries.has(id) : !runner.refresh(id, invalidate)) {
          return false;
        }

        const active = results.rows[results.activeIndex];
        if (resultsCurrent && core.active === '' && active?.action.type === 'resolve') {
          // Guard a default choice for this query, not one from a display-only frame.
          core = { ...core, ...selectionOf(active) };
        }

        if (invalidate) {
          invalidateFrame();
          awaitLocal([id]);
        }

        resultsDirty = true;
        detailsDirty = true;
        return true;
      });
    },

    open,
    close,
    toggle: (opening) => {
      if (core.open) {
        close();
        return false;
      }

      return open(opening);
    },

    setQuery,
    compositionStart: () => {
      act(() => {
        if (core.open && !core.composing) {
          resultsCurrent = false;
          core = { ...core, composing: true };
          held = [];
          release();
          cancelOpening();
          runner.stop();
        }
      });
    },
    compositionEnd: (text) => {
      act(() => {
        if (core.open && core.composing) {
          core = { ...core, composing: false };
          apply(text, true);
        }
      });
    },
    setKind,
    showSources,
    showResults,
    setShown: (shown) => {
      onScreen = shown;
      return () => {
        if (onScreen === shown) {
          onScreen = undefined;
        }
      };
    },

    enter,
    accept,
    removeChip,
    selectChip,
    clearChips,

    move,
    focus,
    activate,
    key,

    retry,
    retryAll,

    record: (input) => act(() => remember(input)),
    clearRecents: () =>
      act(() => {
        if (core.recents.length === 0) {
          return false;
        }

        core = { ...core, recents: Object.freeze([]) };
        invalidateFrame();
        staticChanged();
        return true;
      }),
    serialise: () => serialiseRecents(core.recents),
    dispose: () => {
      disposed = true;
      cancelOpening();
      runner.stop();
      release();
      scheduler.clearTimeout(settle);
      settle = undefined;
      listeners.clear();
    },
  };
}
