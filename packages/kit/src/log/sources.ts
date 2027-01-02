// The sources a log view has heard of (L2). A log that follows several sources (a service's instances, an application's processes) shows which one wrote each line, as the mock does (shell-panel.js
// `chipOf`, `badgesOn`): a name that is text, and a hue from a series of seven that makes sources tell apart at a glance. A source is heard of from a line that names it or from the feed's own list of what it
// follows, whichever comes first, except that a source the feed lists as `available` (in its catalog and not selected: nothing of it is streamed) is not heard of until its state moves on or a line names it; a feed that
// says nothing of states follows what it lists. The view shows the column when it has heard of more than one, and never takes it back, so the shape of the log does not change under a reader who is scrolled somewhere in it.
//
// What the column says and which hue a source has (LOGS-MS 4.4, owner decision D9). A feed says which keys its sources vary by (`LogFeedSnapshot.dimensions`, in order; else the key order of the first source's `labels`)
// and gives each source its values. The DIMENSIONS THAT VARY are those with two different values among the sources heard of. The column says a source's values of them, in order, joined with ' · ', and the full name
// (the label, else the id) is for the tip and the copy. Of each value the column leaves out what every known value of its dimension starts with (the first real run, evidence 24: the names of the instances of one set share
// their start, `web-7b56c9d8f4-abcde` and `web-7b56c9d8f4-fghij`, a cell cut in the middle kept that start and lost the only word that told them apart, and every row read `web-7b56… · sidecar`): the longest prefix they all
// share, cut back to just after its last separator (`-`, `_`, `.`, `/` or `:`) so that a word is never split, and further back, one separator at a time, until every value keeps four characters at least (`worker-1` and `worker-2` stay whole,
// `api-server-1` and `api-server-2` say `server-1` and `server-2`); when no cut does that, or fewer than two values are known, nothing is left out. The prefix is worked out when
// the set of values changes and for no row, so a value has the same words until another value comes or goes; the sources whose words change then have a new tag, and no other source has. The HUE goes by the first dimension that varies, one hue to each of its values: a value takes the hue least used among the values
// that have one (the first of the series when several are) when its first source DELIVERS A LINE, and keeps it for the life of the view, so from two to seven values all differ and a value keeps its hue while others
// come and go (a value the feed stops listing still counts: its lines are in the log, and it may come back). A source that is selected and has said nothing yet takes no hue, so sources that wait for a slot leave the
// series to the ones that stream. A source with no value for that dimension, and every source when no dimension varies, has a hue of its own, given the same way. A feed that says nothing of a source's state follows it: it has its hue when it is listed.
// When the first dimension that varies is another after hues were given (a second group appears in a log that had one), the hues are given again by the new dimension, in the order the sources were heard of: a value
// takes the hue its first source showed unless a value before it took that hue, and any other value takes the least used. So the source shown first in each value keeps its hue.
//
// A log that is read again is the same log to the reader: the view of the new feed is told what the view of the one before knew (`remember`), and it knows those sources by their values although it has not heard of them yet
// (they are not counted, and take no hue and no place: only a source heard of is). A source the reader turned off before the log was read again, which the new feed lists as `available`, and one the new feed has not listed yet,
// so stay known values of their dimensions: the sources that are heard of say the same words as before, whether a sibling is on or off. The words of a source that is known and not heard of (`words`) are what its chip says,
// as the words of a source that was heard of and had said them are. A source that was never heard of by any view of the log has no say, as before.
//
// A source is also a NUMBER: the order the view heard of it in, from 0, which never changes. The entries of the log carry it, so that a filter by source and the per-source counters are arrays indexed by it and
// no row is compared by the text of an id. Its SLOT is one more: slot 0 is the lines that name no source.
import type { SourceMask } from './lineView';
import type { LogFeedDimension, LogFeedSource, LogHue } from './types';

/**
 * The hues of the series, in the order a new value takes them. Owner decision D9: the hues that double as status roles (green for success, amber for a warning, red for an error, gray for the absence of one) come last,
 * so a log of a few sources draws none of them. The mock's own order (`SRC_COLORS`, shell-panel.js 332: blue, green, amber, purple, cyan, red, gray) put three of them second, third and sixth: a mock erratum.
 */
export const SOURCE_HUES: readonly LogHue[] = [
  'blue',
  'purple',
  'cyan',
  'green',
  'amber',
  'red',
  'gray',
];

/** What stands between the values of the dimensions in what a column says. */
const JOINER = ' · ';

/** What a prefix of a value is cut back to: the characters that stand between the words of a name. */
const SEPARATORS = '-_./:';

/** The fewest characters a value keeps when the column leaves a start out of it: a rest that is shorter (`1`, `02`) tells nothing without the words before it. */
const LEAST_KEPT = 4;

/** The longest end that a row keeps of a source's words: a longer one fills the cell, and leaves nothing of the start (`primary-0` and `replica-0` would both say `0`). */
const MOST_KEPT = 16;

/**
 * How many characters at the end of a source's words stay whole when a row cuts them: from the last word of its first value on. Two instances of one set differ there and nowhere before it. Undefined for the words of one value, or of a
 * first value that is one word, and for an end that is too long to keep: the end that any name keeps does.
 */
export function wholeEnd(text: string): number | undefined {
  const first = text.indexOf(JOINER);
  let from = first;
  while (from > 0 && !SEPARATORS.includes(text.charAt(from - 1))) {
    from -= 1;
  }

  const kept = Array.from(text.slice(from)).length;
  return from > 0 && kept <= MOST_KEPT ? kept : undefined;
}

/** A source as a row draws it. The same object for a source until what a row says of it changes: a row compares it by identity, so a flush that appends lines changes no row that was there (HLT-2). */
export type SourceTag = {
  readonly id: string;
  /** The full name: the label the feed gave, else the id. The tip of the name, a copy and the marker of a source that joined late say it. */
  readonly label: string;
  /** What the Source column says: the values the source has of the dimensions that vary, in order, joined with ' · '; the full name when it has none of them. */
  readonly text: string;
  /** The hue of the source's value of the first dimension that varies (of the source itself when it has none), which it keeps for the life of the view. */
  readonly hue: LogHue;
};

/** What the view knows of a source: its full name, the values the feed last gave it, and the tag a row draws. */
type Known = {
  readonly id: string;
  /** The place of the source in the order it was heard of, one more than its index. */
  readonly slot: number;
  label: string;
  labels: Readonly<Record<string, string>> | undefined;
  /** The source has its place in the series and a tag: a line has named it, or the feed lists it and says nothing of its state. */
  hued: boolean;
  tag: SourceTag | undefined;
  /** The chip says the words of the source (`words`): it has a tag, or an earlier view of the log heard it, and had said them. A source that is listed and has not spoken says its name. */
  says: boolean;
  /** What the column says of the source when `says` is set; '' until it is worked out. */
  text: string;
};

/** What an export says of a source: its full name and the values the feed last gave it. */
export type SourceInfo = {
  readonly label: string;
  readonly labels: Readonly<Record<string, string>>;
};

/** What a view of a log knows of a source that is not heard of by the view of the feed it has now: its name and values, and whether its chip said its words. The next view of the same log is told it (`LogSources.remember`). */
export type SourceMemory = {
  readonly label: string;
  readonly labels: Readonly<Record<string, string>>;
  readonly says: boolean;
};

/** A source that an earlier view heard of and this one has not: its values are known, and so are its words. */
type Earlier = {
  readonly label: string;
  readonly labels: Readonly<Record<string, string>> | undefined;
  readonly says: boolean;
  text: string;
};

/** The values of a source that has none: one object, so that a row of such a source does not make one. */
export const NO_VALUES: Readonly<Record<string, string>> = Object.freeze({});

/** The value a source has for a key: undefined when it has none or an empty one. */
function valueOf(
  labels: Readonly<Record<string, string>> | undefined,
  key: string,
): string | undefined {
  if (labels === undefined || !Object.hasOwn(labels, key)) {
    return undefined;
  }

  const value = labels[key];
  return typeof value === 'string' && value !== '' ? value : undefined;
}

/** The full name of a source the feed lists: the label it gives, else the id. */
function nameOf(source: LogFeedSource): string {
  return source.label === undefined || source.label === '' ? source.id : source.label;
}

/** The values a source the feed lists has for the dimensions: its labels when they are a record, and nothing otherwise (a Go nil map reaches a view as null). */
function labelsOf(source: LogFeedSource): Readonly<Record<string, string>> | undefined {
  const labels: unknown = source.labels;
  return typeof labels === 'object' && labels !== null && !Array.isArray(labels)
    ? (labels as Readonly<Record<string, string>>)
    : undefined;
}

/** Whether two sources have the same values of the dimensions. */
function sameValues(
  a: Readonly<Record<string, string>> | undefined,
  b: Readonly<Record<string, string>> | undefined,
): boolean {
  if (a === b) {
    return true;
  }

  const left = Object.entries(a ?? {});
  const right = b ?? {};
  return (
    left.length === Object.keys(right).length && left.every(([key, value]) => right[key] === value)
  );
}

/** The longest start that two texts have in common. */
function commonStart(a: string, b: string): string {
  const most = Math.min(a.length, b.length);
  let end = 0;
  while (end < most && a.charCodeAt(end) === b.charCodeAt(end)) {
    end += 1;
  }

  return a.slice(0, end);
}

/**
 * What the column leaves out of every value of a dimension: the longest start they all have, cut back to just after a separator so that a word is never split, and cut back further, one separator at a time, until every value keeps at
 * least `LEAST_KEPT` characters (`worker-1` and `worker-2` would say `1` and `2`: they stay whole; `api-server-1` and `api-server-2` say `server-1` and `server-2`). `values` holds the distinct values the sources heard of have for the
 * dimension (the keys; the counts are the set's). Nothing ('') when fewer than two values are known (the start of one value is the value), when they share no whole word, and when no cut leaves every value that many characters (a value
 * that is that start and no more is one of them): the column would say too little of them, so none of the values loses a start and each says what it is.
 */
function sharedPrefix(values: ReadonlyMap<string, number>): string {
  if (values.size < 2) {
    return '';
  }

  const keys = values.keys();
  let start = keys.next().value ?? '';
  let shortest = start.length;
  for (const value of keys) {
    start = commonStart(start, value);
    shortest = Math.min(shortest, value.length);
  }

  // The last cut that leaves the shortest value its least and does not go past the start they share: the first separator, going back, is the cut that splits no word.
  for (let cut = Math.min(start.length, shortest - LEAST_KEPT); cut > 0; cut -= 1) {
    if (SEPARATORS.includes(start.charAt(cut - 1))) {
      return start.slice(0, cut);
    }
  }

  return '';
}

/**
 * The values the sources heard of have for one key, and what the column leaves out of them. A value is counted once for each source that has it, so that a value that a source gives up while another still has it is
 * still in the set; the prefix is worked out again only after a value came or went, and not when a source says what it said, and never for a row.
 */
class ValueSet {
  private readonly counts = new Map<string, number>();
  private shared = '';
  private stale = false;

  /** Two values or more are known: the key tells sources apart. */
  get varies(): boolean {
    return this.counts.size > 1;
  }

  /** What the column leaves out of every value of the key (see `sharedPrefix`). */
  get prefix(): string {
    if (this.stale) {
      this.shared = sharedPrefix(this.counts);
      this.stale = false;
    }

    return this.shared;
  }

  add(value: string): void {
    const count = this.counts.get(value);
    this.counts.set(value, (count ?? 0) + 1);
    if (count === undefined) {
      this.stale = true;
    }
  }

  remove(value: string): void {
    const count = this.counts.get(value) ?? 0;
    if (count > 1) {
      this.counts.set(value, count - 1);
    } else if (count === 1) {
      this.counts.delete(value);
      this.stale = true;
    }
  }
}

/** The sources the reader hides, as the view asks about them: by interned index. A flat array of flags, so that asking is an index and no lookup. */
export class HiddenSources implements SourceMask {
  /** How many sources are hidden: the ids the host named, whether the view has heard of them or not. */
  count = 0;
  private bits = new Uint8Array(32);

  /** Whether the source at `index` is hidden. */
  readonly has = (index: number): boolean => this.bits[index] === 1;

  /** Starts over with `count` ids named and none of them marked. */
  assign(count: number): void {
    this.count = count;
    this.bits.fill(0);
  }

  /** Marks the source at `index` as hidden. */
  mark(index: number): void {
    if (index >= this.bits.length) {
      const grown = new Uint8Array(Math.max(index + 1, this.bits.length * 2));
      grown.set(this.bits);
      this.bits = grown;
    }

    this.bits[index] = 1;
  }
}

export class LogSources {
  /** What the view asks about the sources the reader hides: by interned index. */
  readonly hidden = new HiddenSources();

  /** The sources heard of, by id, and by the order they were heard of in. */
  private readonly known = new Map<string, Known>();
  private readonly order: Known[] = [];
  /** The id the last line named, and its slot: lines of one source come in runs, so most lines are answered by a comparison and not by a lookup. `''` names none. */
  private lastId = '';
  private lastSlot = 0;
  private listed: readonly LogFeedSource[] | undefined;
  /** The tags of all the sources that have one, as `tags()` gives them; made again when a tag changes. */
  private tagMap: ReadonlyMap<string, SourceTag> | undefined;
  /** What the feed declared of its dimensions with the latest listing, and the keys of the declaration; undefined when it declared none. */
  private declared: readonly LogFeedDimension[] | undefined;
  private declaredKeys: readonly string[] | undefined;
  /** What the latest listing says of each source it lists. */
  private readonly listing_ = new Map<string, LogFeedSource>();
  /** The sources an earlier view of the log heard of that this view has not, by id: their values count among the values of the dimensions and their words are known. */
  private readonly earlier = new Map<string, Earlier>();
  /** The words of every source that has some, as `words()` gives them; made again when one changes. */
  private wordMap: ReadonlyMap<string, string> | undefined;
  /** The ids the reader hides, as the host named them. */
  private hiddenIds: ReadonlySet<string> = new Set();
  /** The keys that vary across the sources heard of, in the order of the dimensions: what a column says. */
  private varying: readonly string[] = [];
  /** The values the sources heard of have for each key, by key: which keys vary and what the column leaves out of their values. */
  private readonly valueSets = new Map<string, ValueSet>();
  /** How much of the start of a value the column leaves out, for each of the keys in `varying`. */
  private lefts: readonly number[] = [];
  /** The dimension the hues are given by: the first that varies. Undefined while none does. */
  private hueBy: string | undefined;
  /** The hue of each value of `hueBy` and of each source that has no value for it: never forgotten, so that a value or a source that comes back has the hue it had. */
  private readonly valueHues = new Map<string, LogHue>();
  private readonly sourceHues = new Map<string, LogHue>();
  /** How many values and sources hold each hue of the series. */
  private readonly uses: number[] = SOURCE_HUES.map(() => 0);

  /** How many sources the view has heard of: a source the feed lists as `available` is not one until its state moves on or a line names it. */
  get count(): number {
    return this.order.length;
  }

  /** A line named `id`. A line that names none (`''`) is no source. */
  note(id: string): void {
    this.slotOf(id);
  }

  /** The slot of a source, which is one more than its index; 0 for a line that names none. A source the view had not heard of is heard of now, and one that had no hue yet has it. */
  slotOf(id: string): number {
    if (id === this.lastId) {
      return this.lastSlot;
    }

    if (id === '') {
      return 0;
    }

    const known = this.known.get(id) ?? this.hear(id);
    if (!known.hued) {
      known.hued = true;
      known.says = true;
      this.refresh();
    }

    this.lastId = id;
    this.lastSlot = known.slot;
    return known.slot;
  }

  /** The id of the source in a slot; '' for slot 0, the lines that name none. */
  idOfSlot(slot: number): string {
    return this.order[slot - 1]?.id ?? '';
  }

  /** What the latest listing says of a source, when it lists it. */
  listing(id: string): LogFeedSource | undefined {
    return this.listing_.get(id);
  }

  /** The slot of a source the view has heard of; undefined for one it has not (and for '', which names none: it is slot 0 and is never unknown). */
  slotIfKnown(id: string): number | undefined {
    return id === '' ? 0 : this.known.get(id)?.slot;
  }

  /**
   * Names the sources the reader hides, by id, as the host says them: the mask the view asks by interned index answers for those the view has heard of and for any it hears of later. Returns whether it changed
   * anything; the same ids again change nothing.
   */
  setHidden(ids: ReadonlySet<string>): boolean {
    const next = new Set<string>();
    for (const id of ids) {
      if (id !== '') {
        next.add(id);
      }
    }

    if (next.size === this.hiddenIds.size && [...next].every((id) => this.hiddenIds.has(id))) {
      return false;
    }

    this.hiddenIds = next;
    this.hidden.assign(next.size);
    for (const id of next) {
      const slot = this.known.get(id)?.slot;
      if (slot !== undefined) {
        this.hidden.mark(slot - 1);
      }
    }

    return true;
  }

  /** The tag of a source the view has heard of. */
  tag(id: string): SourceTag | undefined {
    return this.known.get(id)?.tag;
  }

  /** The full name and the values of a source the view has heard of, as the feed last gave them. */
  infoOf(id: string): SourceInfo | undefined {
    const known = this.known.get(id);
    return known === undefined
      ? undefined
      : { label: known.label, labels: known.labels ?? NO_VALUES };
  }

  /**
   * What the view knows of each source it has heard of, by id, as it is now: the full name and the values the feed last gave it. For a file that says the source of each of its rows: worked out once for all of them, and the
   * same objects the sources hold, which are replaced and never changed, so a snapshot of it stays what it was.
   */
  describe(): ReadonlyMap<string, SourceInfo> {
    const info = new Map<string, SourceInfo>();
    for (const known of this.order) {
      info.set(known.id, { label: known.label, labels: known.labels ?? NO_VALUES });
    }

    return info;
  }

  /**
   * What the view knows of every source it has heard of and every one an earlier view told it of, by id: what the view of the next feed of the same log is told (`remember`), so that a log that is read again again does not lose
   * the sources that were off in the reading before. A source that is heard of and has not spoken says whether it said its words.
   */
  memory(): ReadonlyMap<string, SourceMemory> {
    const memory = new Map<string, SourceMemory>();
    for (const known of this.order) {
      memory.set(known.id, {
        label: known.label,
        labels: known.labels ?? NO_VALUES,
        says: known.says,
      });
    }

    for (const [id, was] of this.earlier) {
      memory.set(id, { label: was.label, labels: was.labels ?? NO_VALUES, says: was.says });
    }

    return memory;
  }

  /**
   * Tells the view what the view of the feed before knew (`memory`): the sources it has not heard of are known by their values from now on, so that the words of the sources it hears of are those they had, and its chips say the
   * words a source said. A source this view has heard of or knows is left as it is. Meant for a view that has just been made, before it learns its feed's listing; it may come later and changes the words of the sources.
   */
  remember(memory: ReadonlyMap<string, SourceMemory>): void {
    for (const [id, was] of memory) {
      if (id === '' || this.known.has(id) || this.earlier.has(id)) {
        continue;
      }

      const labels = Object.keys(was.labels).length === 0 ? undefined : was.labels;
      this.earlier.set(id, { label: was.label, labels, says: was.says, text: '' });
      this.countValues(labels, 'add');
    }

    this.wordMap = undefined;
    this.refresh();
  }

  /**
   * The tags of every source that has one, by id, in the order the sources were heard of: what the strip of sources reads, so that a chip and a row say the same of one source. The same map until a tag changes (a source
   * is heard of, a name or its words or its hue change), so a reader of it is drawn again for a change and not for a line.
   */
  tags(): ReadonlyMap<string, SourceTag> {
    if (this.tagMap === undefined) {
      const tags = new Map<string, SourceTag>();
      for (const known of this.order) {
        if (known.tag !== undefined) {
          tags.set(known.id, known.tag);
        }
      }

      this.tagMap = tags;
    }

    return this.tagMap;
  }

  /**
   * What the column says of each source that has words to say, by id: the sources that have a tag, those that an earlier view of the log heard of and said the words of (heard of by this view or not), so that a chip says what the
   * row of its source says, or what it said before the log was read again. A source that is listed and has not spoken has none: its chip says its name. The same map until a text changes.
   */
  words(): ReadonlyMap<string, string> {
    if (this.wordMap === undefined) {
      const words = new Map<string, string>();
      for (const known of this.order) {
        if (known.says) {
          words.set(known.id, known.text);
        }
      }

      for (const [id, was] of this.earlier) {
        if (was.says) {
          words.set(id, was.text);
        }
      }

      this.wordMap = words;
    }

    return this.wordMap;
  }

  /**
   * What the feed lists: sources it follows that may not have spoken yet, in the order it lists them, the names it gives them, the values it gives them of its dimensions, and the dimensions it declares. A listing is the
   * feed's word as it stands: the name of a source is the label the latest listing gives it, else its id, so a label that goes away is the id again, which is what the host's card says from the same listing (the rows
   * and the card never disagree); its values are the latest listing's too. A source already heard of keeps its place in the series, and one the feed no longer lists keeps its last name and values (its lines are still
   * in the log). A source listed as `available` is in the catalog and not selected: it is not heard of until its state moves on or a line names it (and then it has the name and values this listing gave it). The same
   * list and declaration read again change nothing. Returns whether anything a row draws changed.
   */
  learn(
    list: readonly LogFeedSource[] | undefined,
    dimensions?: readonly LogFeedDimension[],
  ): boolean {
    if (list === undefined || (list === this.listed && dimensions === this.declared)) {
      return false;
    }

    this.listed = list;
    this.declared = dimensions;
    this.declaredKeys =
      dimensions === undefined || dimensions.length === 0
        ? undefined
        : dimensions.map((dimension) => dimension.key);
    this.listing_.clear();
    for (const source of list) {
      if (source.id === '') {
        continue;
      }

      this.listing_.set(source.id, source);
      const known = this.known.get(source.id);
      if (known !== undefined) {
        known.label = nameOf(source);
        this.setLabels(known, labelsOf(source));
      } else if (source.state !== 'available') {
        // A feed that says nothing of the state of a source follows it, and the source has its hue now; one it says is selected has it when its first line comes.
        this.register(source.id, nameOf(source), labelsOf(source), source.state === undefined);
      } else {
        this.update(source);
      }
    }

    return this.refresh();
  }

  /** Hears of a source from a line: its place in the series is the number of sources heard of before it. It has the name and values the listing gave it, if it listed it as available, else those an earlier view knew of it. */
  private hear(id: string): Known {
    const listed = this.listing_.get(id);
    const was = this.earlier.get(id);
    const known = this.register(
      id,
      listed === undefined ? (was?.label ?? id) : nameOf(listed),
      listed === undefined ? was?.labels : labelsOf(listed),
      true,
    );
    this.refresh();
    return known;
  }

  /** A source that an earlier view heard of and this one has not has the name and values the listing gives it now. */
  private update(source: LogFeedSource): void {
    const was = this.earlier.get(source.id);
    if (was === undefined) {
      return;
    }

    const label = nameOf(source);
    const labels = labelsOf(source);
    if (label !== was.label || !sameValues(labels, was.labels)) {
      this.countValues(labels, 'add');
      this.countValues(was.labels, 'remove');
      this.earlier.set(source.id, { label, labels, says: was.says, text: was.text });
      this.wordMap = undefined;
    }
  }

  private register(
    id: string,
    label: string,
    labels: Readonly<Record<string, string>> | undefined,
    hued: boolean,
  ): Known {
    const slot = this.order.length + 1;
    const was = this.earlier.get(id);
    const known: Known = {
      id,
      slot,
      label,
      labels,
      hued,
      tag: undefined,
      says: hued || was?.says === true,
      text: was?.says === true ? was.text : '',
    };
    this.known.set(id, known);
    this.order.push(known);
    // The values it has now are counted before the ones an earlier view knew of it are let go, so that a value it keeps is never out of the set.
    this.countValues(labels, 'add');
    if (was !== undefined) {
      this.earlier.delete(id);
      this.countValues(was.labels, 'remove');
    }

    if (this.hiddenIds.has(id)) {
      this.hidden.mark(slot - 1);
    }

    return known;
  }

  /**
   * A source has the values the feed last gave it. The new values are counted before the old are let go, so that a value the source keeps is never out of the set: the set changes (and the prefix of the column is worked out
   * again) only when a value came or went.
   */
  private setLabels(known: Known, labels: Readonly<Record<string, string>> | undefined): void {
    if (labels !== known.labels) {
      this.countValues(labels, 'add');
      this.countValues(known.labels, 'remove');
      known.labels = labels;
    }
  }

  /** Counts the values of a source's labels into the sets of their keys, or takes them out. */
  private countValues(
    labels: Readonly<Record<string, string>> | undefined,
    how: 'add' | 'remove',
  ): void {
    if (labels === undefined) {
      return;
    }

    for (const key of Object.keys(labels)) {
      const value = valueOf(labels, key);
      if (value === undefined) {
        continue;
      }

      let set = this.valueSets.get(key);
      if (set === undefined) {
        set = new ValueSet();
        this.valueSets.set(key, set);
      }

      if (how === 'add') {
        set.add(value);
      } else {
        set.remove(value);
      }
    }
  }

  /**
   * Works out the dimensions that vary from the sources heard of (the keys, in order, that have two different values among the sources that have one), the hue each source that has its place in the series has and what its
   * column says, and gives a new tag to each of those whose name, words or hue is not what its tag says. Returns whether any did (a source that is new has none, and does).
   */
  private refresh(): boolean {
    this.varying = (this.declaredKeys ?? this.keysOfLabels()).filter(
      (key) => this.valueSets.get(key)?.varies === true,
    );
    this.lefts = this.varying.map((key) => this.valueSets.get(key)?.prefix.length ?? 0);
    const hueBy = this.varying[0];
    if (hueBy !== this.hueBy) {
      this.regive(hueBy);
    }

    let changed = false;
    for (const known of this.order) {
      if (!known.says) {
        continue;
      }

      const text = this.textOf(known.label, known.labels);
      if (known.text !== text) {
        known.text = text;
        this.wordMap = undefined;
      }

      if (!known.hued) {
        continue;
      }

      const hue = this.hueOf(known);
      const tag = known.tag;
      if (tag?.label !== known.label || tag.text !== text || tag.hue !== hue) {
        known.tag = { id: known.id, label: known.label, text, hue };
        this.tagMap = undefined;
        changed = true;
      }
    }

    for (const was of this.earlier.values()) {
      const text = this.textOf(was.label, was.labels);
      if (was.text !== text) {
        was.text = text;
        this.wordMap = undefined;
      }
    }

    return changed;
  }

  /** The keys of the labels of the sources heard of and of those an earlier view knew of, in the order the dimensions go when the feed declares none: the keys of the first source that has labels, then the new keys of the sources after it. */
  private keysOfLabels(): readonly string[] {
    const keys: string[] = [];
    const seen = new Set<string>();
    for (const labels of [
      ...this.order.map((known) => known.labels),
      ...[...this.earlier.values()].map((was) => was.labels),
    ]) {
      for (const key of labels === undefined ? [] : Object.keys(labels)) {
        if (!seen.has(key)) {
          seen.add(key);
          keys.push(key);
        }
      }
    }

    return keys;
  }

  /** What the column says of a source: its values of the dimensions that vary, each without the start that every known value of its dimension has (see `sharedPrefix`), joined; its full name when it has none. */
  private textOf(label: string, labels: Readonly<Record<string, string>> | undefined): string {
    let text = '';
    for (const [index, key] of this.varying.entries()) {
      const value = valueOf(labels, key);
      if (value !== undefined) {
        const said = value.slice(this.lefts[index] ?? 0);
        text = text === '' ? said : `${text}${JOINER}${said}`;
      }
    }

    return text === '' ? label : text;
  }

  /** The hue of a source: that of its value of the dimension the hues go by, or its own when it has none. A value or a source with no hue yet takes one. */
  private hueOf(known: Known): LogHue {
    const value = this.hueBy === undefined ? undefined : valueOf(known.labels, this.hueBy);
    const hues = value === undefined ? this.sourceHues : this.valueHues;
    const key = value ?? known.id;
    let hue = hues.get(key);
    if (hue === undefined) {
      hue = this.leastUsed();
      hues.set(key, hue);
    }

    return hue;
  }

  /** Takes the hue least used by the values and sources that have one, the first of the series when several are. */
  private leastUsed(): LogHue {
    let least = 0;
    for (let index = 1; index < this.uses.length; index += 1) {
      if ((this.uses[index] ?? 0) < (this.uses[least] ?? 0)) {
        least = index;
      }
    }

    this.uses[least] = (this.uses[least] ?? 0) + 1;
    return SOURCE_HUES[least] ?? 'gray';
  }

  /**
   * The first dimension that varies is another (or the first has come, or none does any more): the hues are given again by it, in the order the sources were heard of. A value takes the hue its first source showed,
   * unless a value before it took that hue; any other value takes the hue least used. So the source shown first in each value keeps its hue where it can.
   */
  private regive(hueBy: string | undefined): void {
    this.hueBy = hueBy;
    this.valueHues.clear();
    this.sourceHues.clear();
    this.uses.fill(0);
    for (const known of this.order) {
      if (!known.hued) {
        continue;
      }

      const value = hueBy === undefined ? undefined : valueOf(known.labels, hueBy);
      const hues = value === undefined ? this.sourceHues : this.valueHues;
      const key = value ?? known.id;
      if (hues.has(key)) {
        continue;
      }

      const shown = known.tag?.hue;
      const index = shown === undefined ? -1 : SOURCE_HUES.indexOf(shown);
      if (shown !== undefined && index >= 0 && this.uses[index] === 0) {
        this.uses[index] = 1;
        hues.set(key, shown);
      } else {
        hues.set(key, this.leastUsed());
      }
    }
  }
}
