import {
  byNeed,
  foldsOf,
  pilesOf,
  type Folds,
  type Muted,
  type Needs,
  type RecordView,
} from '../core/notices';

// The list of the notification centre, from the model's history (ch16 S80; the mock's `centerModel`, `listHtml` and `sourcesOf`, shell-feedback.js): the records the source filter leaves, the first fifty of them
// until the person asks for the rest (`SHOW`, so that a history of hundreds is not drawn to be looked at for a second), and the headings between them: the open questions, what is unread, then Recent with a heading for each day.
// The order (`byNeed`) is made when the list is opened, and holds while it is open: what comes later stands above, under New. Pure: it reads no clock. A day is the viewer's LOCAL day, and the words of a day's
// heading (Today, Yesterday, the date) depend on what time it is, so the list holds the day and not the words: they are made when they are drawn (`dayLabel`) and kept current by the age clock (`dayAge`).

/** The records drawn before "Show N older" (the mock's `SHOW`). */
export const SHOWN = 50;

/**
 * A heading of the list (`label`: Needs an answer, New, Unread or Recent), the heading of a day (`day`: the first instant of that local day, whose words are the age of the day) or one of its rows. A heading is an item of the list that takes no row
 * from the keyboard.
 */
export type Item =
  | { readonly kind: 'label'; readonly key: string; readonly text: string }
  | { readonly kind: 'day'; readonly key: string; readonly day: number }
  | { readonly kind: 'row'; readonly record: RecordView }
  /** The line of many messages of one kind, the newest first. Its rows follow it while it is open. */
  | {
      readonly kind: 'pile';
      readonly id: string;
      readonly records: readonly [RecordView, ...RecordView[]];
      readonly isOpen: boolean;
    };

export type CentreList = {
  /** What the source filter leaves, in the order of the list. */
  readonly matched: readonly RecordView[];
  /** What has a row of it: the first `SHOWN` and whatever else is unread or was when it opened, or all of it once asked. */
  readonly shown: readonly RecordView[];
  /** How many matched records are not drawn, and in no line either. */
  readonly older: number;
  /** The headings and the rows of `shown`, in order. */
  readonly items: readonly Item[];
};

export type ListOptions = {
  /** The source whose records are listed; empty lists every source. */
  readonly source: string;
  /** Draw every matched record, not the first `SHOWN`. */
  readonly more: boolean;
  /** Where the records stood when the list was opened. Absent: it is opened now. */
  readonly opened?: Opened;
  /** Which records take one line. Absent: as when the list is opened now. */
  readonly folds?: Folds;
  /** The piles that are open. */
  readonly open?: ReadonlySet<string>;
};

export type SourceChoice = { readonly id: string; readonly label: string };

const dayKey = (time: number): string => {
  const date = new Date(time);
  return `${String(date.getFullYear())}-${String(date.getMonth())}-${String(date.getDate())}`;
};

/**
 * The first instant of the local day `time` is in: its midnight, or the first moment after it where a clock change took the midnight away (Havana, Beirut and Cairo put the clocks forward at 00:00). A day is the date of the
 * viewer's calendar and not 24 hours: it is 23 hours long when the clocks go forward and 25 when they go back.
 */
export function startOfDay(time: number): number {
  const date = new Date(time);
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime();
}

/** The first instant of the local day after the one `time` is in: the instant at which a heading that said Today says Yesterday. */
export function startOfNextDay(time: number): number {
  const date = new Date(time);
  return new Date(date.getFullYear(), date.getMonth(), date.getDate() + 1).getTime();
}

/** Today, Yesterday, or the weekday, month and day in the viewer's locale: by the date, not by 24 hours (the mock's `dayLabel`). */
export function dayLabel(time: number, now: number): string {
  const date = new Date(time);
  const today = new Date(now);
  const before = new Date(now);
  before.setDate(today.getDate() - 1);
  if (date.toDateString() === today.toDateString()) {
    return 'Today';
  }

  return date.toDateString() === before.toDateString()
    ? 'Yesterday'
    : date.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' });
}

/**
 * The words of a day's heading as a label rule for the page's age clock (it has the shape of the kit's `AgeFormatter`, which the kit does not export, as `tipAge`'s has): `dayLabel` of the day at `now`, and the next local
 * midnight as the instant they may change. A heading is the age of its day, so it is right at midnight without anything redrawing the list: the mock reads the clock when it draws the list (shell-feedback.js:657-660) and has
 * no timer for midnight, so a centre left open across it shows the old words until something else draws it.
 */
export function dayAge(
  date: Date,
  now: number,
): { readonly text: string; readonly changesAt: number } {
  return { text: dayLabel(date.getTime(), now), changesAt: startOfNextDay(now) };
}

/** The time a record is listed under, and shows: when it ended, else when it was posted. */
export const timeOf = (record: Pick<RecordView, 'finishedAt' | 'createdAt'>): number =>
  record.finishedAt ?? record.createdAt;

const SECTIONS = ['asks', 'new', 'unread', 'recent'] as const;
type Section = (typeof SECTIONS)[number];
const TITLES: Readonly<Record<Section, string>> = {
  asks: 'Needs an answer',
  new: 'New',
  unread: 'Unread',
  recent: 'Recent',
};

/** Where each record stood when the list was opened, which it keeps while the list is open. */
export type Opened = ReadonlyMap<
  string,
  { readonly section: Section; readonly at: number; readonly time: number }
>;

/** A question of a run, which goes with its answer. One of the window's own is a record like any other. */
const isOpenQuestion = (record: RecordView): boolean =>
  record.run !== undefined && record.asks === true;
const needsOf = (record: RecordView): Needs => ({
  asks: isOpenQuestion(record),
  unread: record.unread,
  rank: record.rank,
  time: timeOf(record),
});

const NONE: ReadonlySet<string> = new Set();

export function openingOf(recent: readonly RecordView[]): Opened {
  const sectionOf = ({ asks, unread }: Needs): Section =>
    asks ? 'asks' : unread ? 'unread' : 'recent';
  return new Map(
    recent
      .map((record) => ({ record, needs: needsOf(record) }))
      .sort((a, b) => byNeed(a.needs, b.needs))
      .map(({ record, needs }, at) => [
        record.id,
        { section: sectionOf(needs), at, time: needs.time },
      ]),
  );
}

export function listOf(
  recent: readonly RecordView[],
  { source, more, opened = openingOf(recent), folds = foldsOf(recent), open = NONE }: ListOptions,
): CentreList {
  const placed = (source === '' ? recent : recent.filter((record) => record.source === source))
    .map((record) => {
      const needs = needsOf(record);
      const held = opened.get(record.id);
      // What was answered while the list is open is news: it does not stay among the questions.
      const section: Section = needs.asks
        ? 'asks'
        : held === undefined || held.section === 'asks'
          ? 'new'
          : held.section;
      return {
        record,
        needs,
        section,
        at: section === 'asks' || section === 'new' ? -1 : (held?.at ?? -1),
        time: held?.time ?? needs.time,
        pile: folds.get(record.id)?.line,
      };
    })
    .sort(
      (a, b) =>
        SECTIONS.indexOf(a.section) - SECTIONS.indexOf(b.section) ||
        a.at - b.at ||
        byNeed(a.needs, b.needs),
    );
  const drawn = placed.filter(
    ({ record, section, pile }, index) =>
      more || index < SHOWN || section !== 'recent' || record.unread || pile !== undefined,
  );
  const piles = pilesOf(placed, ({ pile }) => pile);
  const items: Item[] = [];
  const shown: RecordView[] = [];
  let section: Section | undefined;
  let day: number | undefined;
  for (const one of drawn) {
    const [newest, ...rest] = one.pile === undefined ? [] : (piles.get(one.pile) ?? []);
    if (newest !== undefined && newest !== one) {
      continue;
    }

    if (one.section !== section) {
      section = one.section;
      items.push({ kind: 'label', key: `label:${section}`, text: TITLES[section] });
    }

    const start = section === 'recent' ? startOfDay(one.time) : undefined;
    if (start !== undefined && start !== day) {
      items.push({ kind: 'day', key: `label:day:${dayKey(start)}`, day: start });
      day = start;
    }

    const records = [one.record, ...rest.map(({ record }) => record)] as const;
    const isOpen = one.pile !== undefined && open.has(one.pile);
    if (one.pile !== undefined) {
      items.push({ kind: 'pile', id: one.pile, records, isOpen });
    }

    if (one.pile === undefined || isOpen) {
      items.push(...records.map((record) => ({ kind: 'row', record }) as const));
      shown.push(...records);
    }
  }

  return {
    matched: placed.map(({ record }) => record),
    shown,
    older: placed.length - drawn.length,
    items,
  };
}

/**
 * The choices of the Filter menu's Source group (the mock's `sourcesOf`): every source that has a record, by name, with how many; the chosen one stays in the list with none when its records are gone, so the filter can
 * still be read and cleared. A source with no record to name it is listed by its id.
 */
export function sourcesOf(
  recent: readonly RecordView[],
  selected: string,
): readonly SourceChoice[] {
  const found = new Map<string, { name: string; count: number }>();
  for (const record of recent) {
    const entry = found.get(record.source);
    if (entry === undefined) {
      found.set(record.source, { name: record.sourceName, count: 1 });
    } else {
      entry.count += 1;
    }
  }

  if (selected !== '' && !found.has(selected)) {
    found.set(selected, { name: selected, count: 0 });
  }

  const sources = [...found.entries()]
    .sort((a, b) => a[1].name.localeCompare(b[1].name))
    .map(([id, { name, count }]) => ({ id, label: `${name} (${String(count)})` }));
  return [{ id: '', label: 'All sources' }, ...sources];
}

/** What a source is called: the name its records carry, else the name its mute carries, else its id (a source that has neither a record nor a mute is a filter that nothing is left to name). */
export function nameOfSource(
  recent: readonly RecordView[],
  muted: readonly Muted[],
  id: string,
): string {
  return (
    recent.find((record) => record.source === id)?.sourceName ??
    muted.find((entry) => entry.source === id)?.name ??
    id
  );
}
