// The sources a log view has heard of (L2). A log that follows several sources (a service's instances, an application's processes) shows which one wrote each line, as the mock does (shell-panel.js
// `chipOf`, `badgesOn`): a name that is text, and a hue from a series of seven that makes two sources tell apart at a glance. A source is heard of from a line that names it or from the
// feed's own list of what it follows, whichever comes first; the view shows the column when it has heard of more than one, and never takes it back, so the shape of the log does not change under
// a reader who is scrolled somewhere in it.
//
// A source is also a NUMBER: the order the view heard of it in, from 0, which never changes. The entries of the log carry it, so that a filter by source and the per-source counters are arrays indexed by it and
// no row is compared by the text of an id. Its SLOT is one more: slot 0 is the lines that name no source.
import type { SourceMask } from './lineView';
import type { LogFeedSource, LogHue } from './types';

/** The hues of the series, in the mock's order (`SRC_COLORS`, shell-panel.js 332). The eighth source takes the first again, as the mock's `i % 7` does: the name is what tells them apart. */
export const SOURCE_HUES: readonly LogHue[] = ['blue', 'green', 'amber', 'purple', 'cyan', 'red', 'gray'];

/** A source as a row draws it. The same object for a source until its label changes: a row compares it by identity, so a flush that appends lines changes no row that was there (HLT-2). */
export type SourceTag = {
  readonly id: string;
  /** What the row says: the label the feed gave, else the id. */
  readonly label: string;
  /** The hue of the source's place in the series: its order of first being heard of, which never changes. */
  readonly hue: LogHue;
};

function makeTag(id: string, label: string, place: number): SourceTag {
  return { id, label, hue: SOURCE_HUES[place % SOURCE_HUES.length] ?? 'gray' };
}

/** The sources a reader hides, as the view asks about them: by interned index. A flat array of flags, so that asking is an index and no lookup. */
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

  private readonly tags = new Map<string, SourceTag>();
  /** The slot of each source, by id. */
  private readonly slots = new Map<string, number>();
  /** The id of each source, by index. */
  private readonly ids: string[] = [];
  /** The id the last line named, and its slot: lines of one source come in runs, so most lines are answered by a comparison and not by a lookup. `''` names none. */
  private lastId = '';
  private lastSlot = 0;
  private listed: readonly LogFeedSource[] | undefined;
  /** What the latest listing says of each source it lists. */
  private readonly listing_ = new Map<string, LogFeedSource>();
  /** The ids the reader hides, as the host named them. */
  private hiddenIds: ReadonlySet<string> = new Set();

  /** How many sources the view has heard of. */
  get count(): number {
    return this.tags.size;
  }

  /** A line named `id`. A line that names none (`''`) is no source. */
  note(id: string): void {
    this.slotOf(id);
  }

  /** The slot of a source, which is one more than its index; 0 for a line that names none. A source the view had not heard of is heard of now. */
  slotOf(id: string): number {
    if (id === this.lastId) {
      return this.lastSlot;
    }

    if (id === '') {
      return 0;
    }

    const slot = this.slots.get(id) ?? this.add(id, id);
    this.lastId = id;
    this.lastSlot = slot;
    return slot;
  }

  /** The id of the source in a slot; '' for slot 0, the lines that name none. */
  idOfSlot(slot: number): string {
    return this.ids[slot - 1] ?? '';
  }

  /** What the latest listing says of a source, when it lists it. */
  listing(id: string): LogFeedSource | undefined {
    return this.listing_.get(id);
  }

  /** The slot of a source the view has heard of; undefined for one it has not (and for '', which names none: it is slot 0 and is never unknown). */
  slotIfKnown(id: string): number | undefined {
    return id === '' ? 0 : this.slots.get(id);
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
      const slot = this.slots.get(id);
      if (slot !== undefined) {
        this.hidden.mark(slot - 1);
      }
    }

    return true;
  }

  /** The tag of a source the view has heard of. */
  tag(id: string): SourceTag | undefined {
    return this.tags.get(id);
  }

  /**
   * What the feed lists: sources it follows that may not have spoken yet, in the order it lists them, and the names it gives them. A listing is the feed's word as it stands: the name of a source is the label
   * the latest listing gives it, else its id, so a label that goes away is the id again, which is what the host's card says from the same listing (the rows and the card never disagree). A source already
   * heard of keeps its place in the series, and one the feed no longer lists keeps its last name (its lines are still in the log). The same list read again changes nothing. Returns whether anything a row draws changed.
   */
  learn(list: readonly LogFeedSource[] | undefined): boolean {
    if (list === this.listed || list === undefined) {
      return false;
    }

    this.listed = list;
    this.listing_.clear();
    let changed = false;
    for (const source of list) {
      if (source.id === '') {
        continue;
      }

      this.listing_.set(source.id, source);
      const label = source.label === undefined || source.label === '' ? source.id : source.label;
      const known = this.tags.get(source.id);
      if (known === undefined) {
        this.add(source.id, label);
        changed = true;
      } else if (label !== known.label) {
        this.tags.set(source.id, { ...known, label });
        changed = true;
      }
    }

    return changed;
  }

  /** Hears of a source: its place in the series is the number of sources heard of before it. Returns its slot. */
  private add(id: string, label: string): number {
    this.tags.set(id, makeTag(id, label, this.ids.length));
    this.ids.push(id);
    const slot = this.ids.length;
    this.slots.set(id, slot);
    if (this.hiddenIds.has(id)) {
      this.hidden.mark(slot - 1);
    }

    return slot;
  }
}
