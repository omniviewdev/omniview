// The rows of the two lists: a day header, a change, a gap and the start of the history. Each is plain markup over values worked out by the
// list (`model.ts`); none holds a handler, because the list has one of each kind for all of its rows (delegated), so a row that is not
// mounted costs nothing and a row that is draws from its values alone.
import type { RefObject } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { fallbackOf } from '../../shared/visualRef';
import { Chip, type ChipTone } from '../Chip';
import { Icon } from '../Icon';
import { ResourceGlyph } from '../ResourceGlyph';
import { tip } from '../TooltipHost';
import type { ChangeFace, DayEntry, GapFace, RowEntry, StartFace } from './model';
import { Sign } from './signs';
import styles from './TimelineList.module.css';
import type { HistoryChip, HistoryChipTone, TimelineChange } from './types';
import { KINDS, visibleChips } from './words';

/** The ref a windowed list puts on every entry it mounts, so that the entry reports its height. */
type Measure = ((element: Element | null) => void) | undefined;

const CHIP_TONES: Readonly<Record<HistoryChipTone, ChipTone>> = {
  added: 'success',
  removed: 'error',
  changed: 'warning',
  info: 'info',
  muted: 'muted',
};

type Place = {
  /** The id the list's `aria-activedescendant` names. */
  readonly id: string;
  /** The entry's place among all entries: what the windowing measures it by. */
  readonly index: number;
  /** How many options the list has, or -1 when it holds part of a longer list and does not know. */
  readonly size: number;
  readonly active: boolean;
  readonly measure: Measure;
};

/** The header of a calendar day. It is decorative for assistive technology: every row of the day names its own date. */
export function DayHeader({
  entry,
  index,
  measure,
}: {
  readonly entry: DayEntry;
  readonly index: number;
  readonly measure: Measure;
}) {
  return (
    <div
      ref={measure}
      className={styles.day}
      data-ov-part="day"
      data-index={index}
      aria-hidden="true"
    >
      <span className={styles.dayLabel}>{entry.label}</span>
      {entry.summary === '' ? null : <span className={styles.daySummary}>{entry.summary}</span>}
    </div>
  );
}

/** A box as tall as a day header, which the list measures to know what the sticky header covers. It is never seen or heard. */
export function DayProbe({ probe }: { readonly probe: RefObject<HTMLDivElement | null> }) {
  return (
    <div ref={probe} className={styles.probe} data-ov-part="probe" aria-hidden="true">
      <span className={styles.dayLabel}>Monday</span>
    </div>
  );
}

/** Empty room for the entries that are not mounted. */
export function Spacer({ height }: { readonly height: number }) {
  return (
    <div
      className={styles.spacer}
      data-ov-part="spacer"
      aria-hidden="true"
      style={{ '--_height': `${String(height)}px` }}
    />
  );
}

function Chips({ chips }: { readonly chips: readonly HistoryChip[] | undefined }) {
  const { shown, rest } = visibleChips(chips);
  if (shown.length === 0) {
    return null;
  }

  return (
    <div className={styles.chips} data-ov-part="chips">
      {shown.map((chip, position) => (
        <Chip key={position} tone={chip.tone === undefined ? undefined : CHIP_TONES[chip.tone]}>
          {chip.text}
        </Chip>
      ))}
      {rest === 0 ? null : <Chip tone="muted">{`+${String(rest)}`}</Chip>}
    </div>
  );
}

type ChangeProps = Place & {
  readonly entry: RowEntry;
  readonly row: TimelineChange;
  readonly face: ChangeFace;
  /** `true`, `false`, or `undefined` when the rows cannot be chosen at all. */
  readonly selected: boolean | undefined;
  /** The end of a comparison the row is marked as. */
  readonly mark: 'A' | 'B' | undefined;
  readonly dense: boolean;
};

/**
 * A change, or a version: its time (a question mark when it is not known), the sign of what happened on the rail, then the headline, the
 * second lines and the chips. A change of unknown time has a dashed sign and says in a line of its own that it was found after a gap. A
 * version whose `showTitle` is `false` and that has chips draws the chips as its content and no headline: its rail sign and its chips say
 * what the headline would, and the headline stays in the row's name.
 */
export function ChangeRow({
  id,
  entry,
  row,
  face,
  index,
  size,
  selected,
  active,
  mark,
  dense,
  measure,
}: ChangeProps) {
  const kind = KINDS[row.change];
  const titled =
    row.subject !== undefined ||
    row.showTitle !== false ||
    visibleChips(row.chips).shown.length === 0;
  return (
    <div
      ref={measure}
      id={id}
      role="option"
      className={styles.item}
      aria-selected={selected}
      aria-label={mark === undefined ? face.name : `${face.name} Compared as ${mark}.`}
      aria-posinset={entry.option + 1}
      aria-setsize={size}
      data-index={index}
      data-ov-part="item"
      data-ov-option={entry.option}
      data-ov-kind={row.change}
      data-ov-dated={face.dated ? undefined : 'false'}
      data-ov-chosen={selected ? (active ? '' : 'quiet') : undefined}
      data-ov-active={active ? '' : undefined}
      data-ov-first={entry.first ? '' : undefined}
      data-ov-last={entry.last ? '' : undefined}
    >
      <span {...dataAttributes(tip(face.timeTip))} className={styles.time} data-ov-part="time">
        {face.clock}
      </span>
      <span className={styles.rail} aria-hidden="true">
        <span {...dataAttributes(tip(kind.word))} className={styles.mark} data-ov-part="mark">
          <Sign name={kind.sign} />
        </span>
      </span>
      <div
        className={styles.body}
        data-ov-part="body"
        data-ov-titled={titled ? undefined : 'false'}
      >
        {titled ? (
          <div className={styles.head}>
            {dense || row.visual === undefined ? null : (
              <span className={styles.glyph} data-ov-part="glyph" aria-hidden="true">
                <ResourceGlyph
                  visual={row.visual.visual}
                  type={row.visual.type}
                  fallback={fallbackOf(row.visual)}
                  marked={row.visual.marked}
                  size={16}
                />
              </span>
            )}
            <span className={styles.what} data-ov-part="headline" data-ov-clip="">
              {row.subject === undefined ? (
                <b>{row.title}</b>
              ) : (
                <>
                  <b>{row.subject.type}</b> {row.subject.name}
                </>
              )}
            </span>
          </div>
        ) : null}
        {dense || row.detail === undefined || row.detail === '' ? null : (
          <div className={styles.sub} data-ov-part="detail">
            {row.detail}
          </div>
        )}
        <Chips chips={row.chips} />
      </div>
      {mark === undefined ? null : (
        <span className={styles.meta} data-ov-part="meta">
          <span
            {...dataAttributes(tip(`Compared as ${mark}`))}
            className={styles.badge}
            data-ov-ab={mark}
          >
            {mark}
          </span>
        </span>
      )}
    </div>
  );
}

type GapProps = Place & {
  readonly entry: RowEntry;
  readonly face: GapFace;
  readonly active: boolean;
};

/**
 * A stretch of time in which nobody observed: a hatched divider with how long it lasted, and nothing else on the page. Its tip says from when to when, why, and what it means (changes in it are unknown, not absent), and its accessible name says the
 * same whole, so that it is never mistaken for a quiet time. It can take the focus. It is an option that cannot be chosen: pressing Enter on it asks the caller to move its time to the start of the gap.
 */
export function GapRow({ id, entry, face, index, size, active, measure }: GapProps) {
  return (
    <div
      {...dataAttributes(tip(face.tip))}
      ref={measure}
      id={id}
      role="option"
      className={styles.gap}
      aria-label={face.name}
      aria-posinset={entry.option + 1}
      aria-setsize={size}
      data-index={index}
      data-ov-part="gap"
      data-ov-option={entry.option}
      data-ov-active={active ? '' : undefined}
      data-ov-first={entry.first ? '' : undefined}
      data-ov-last={entry.last ? '' : undefined}
    >
      <span className={styles.time} data-ov-part="time">
        {face.clock}
      </span>
      <span className={styles.rail} aria-hidden="true">
        <span className={styles.mark} data-ov-part="mark">
          <Icon name="eye-off" size={12} />
        </span>
      </span>
      <div className={styles.body} data-ov-part="body">
        <div className={styles.gapTitle}>{face.title}</div>
      </div>
    </div>
  );
}

type StartProps = Place & { readonly entry: RowEntry; readonly face: StartFace };

/** The point where the history begins, at the oldest end: a start tick with its time, and nothing else on the page. Its tip says why it begins there and that nothing earlier was recorded, and so does its accessible name. It is an option that cannot be chosen. */
export function StartRow({ id, entry, face, index, size, active, measure }: StartProps) {
  return (
    <div
      {...dataAttributes(tip(face.tip))}
      ref={measure}
      id={id}
      role="option"
      className={styles.start}
      aria-label={face.name}
      aria-posinset={entry.option + 1}
      aria-setsize={size}
      data-index={index}
      data-ov-part="start"
      data-ov-option={entry.option}
      data-ov-active={active ? '' : undefined}
      data-ov-first={entry.first ? '' : undefined}
      data-ov-last={entry.last ? '' : undefined}
    >
      <span className={styles.time} data-ov-part="time">
        {face.clock}
      </span>
      <span className={styles.rail} aria-hidden="true">
        <span className={styles.mark} data-ov-part="mark">
          <Icon name="history" size={12} />
        </span>
      </span>
      <div className={styles.body} data-ov-part="body">
        <div className={styles.gapTitle}>{face.title}</div>
      </div>
    </div>
  );
}
