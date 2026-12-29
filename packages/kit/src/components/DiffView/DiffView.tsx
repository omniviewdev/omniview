import { useId, useState, type ClipboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Badge } from '../Badge';
import { Button } from '../Button';
import { Disclosure } from '../Disclosure';
import { EmptyState } from '../EmptyState';
import { Icon } from '../Icon';
import { MissingValue } from '../MissingValue';
import { momentText, yearAt } from '../TimeAxis/format';
import { max } from '../TimeAxis/instant';
import { resolveZone, type TimeZoneMode } from '../TimeAxis/zone';
import { countOf } from '../TimelineList/model';
import { UNDATED_CLOCK, foundAfterGapName, foundAfterGapTip } from '../TimelineList/words';
import { tip } from '../TooltipHost';
import reveal from '../../shared/reveal.module.css';
import styles from './DiffView.module.css';
import {
  SIGNS,
  WORDS,
  cellText,
  clip,
  countRows,
  groupsText,
  rowSentence,
  textOf,
  unchangedText,
} from './format';
import type {
  DiffCell,
  DiffCounts,
  DiffEnd,
  DiffGroup,
  DiffRow,
  DiffRows,
  DiffUnchanged,
} from './types';

/** What every state takes. */
type DiffViewFrame = {
  /** Which wall clock the two ends are written in: the viewer's own (`local`, the default) or `utc`. It is the choice the time axis takes. */
  readonly zone?: TimeZoneMode | undefined;
  /** The IANA name of the zone `local` means (`America/Chicago`); the viewer's own when left out. */
  readonly timeZone?: string | undefined;
};

/** Both versions are being read. The ends stay, because they are already known; static bars stand in for the rest. */
export type DiffViewLoading = {
  readonly state: 'loading';
  readonly before: DiffEnd;
  readonly after: DiffEnd;
};

/** One of the versions could not be read. Nothing is shown of the other: half a comparison would mislead. */
export type DiffViewFailed = {
  readonly state: 'failed';
  /** What went wrong, in a sentence: `Version B could not be read.` Optional: a surface that carries no prose leaves it out, and the glyph, the title and the way to try again are all there is. */
  readonly message?: string | undefined;
  readonly onRetry: () => void;
};

/** Both versions were read in full. */
export type DiffViewReady = {
  readonly state: 'ready';
  /** Names the comparison: `Compare versions of checkout-api`. */
  readonly 'aria-label': string;
  readonly before: DiffEnd;
  readonly after: DiffEnd;
  /** The groups, in the order drawn. A group with no changes still has its heading and its count of what is unchanged. */
  readonly groups: readonly DiffGroup[];
  /**
   * `stacked` draws the old value above the new one; `inline` draws them on one line, `before → after`. `auto` (the default) is inline while the part is at
   * least 480 px wide, whatever the window is.
   */
  readonly arrangement?: 'auto' | 'stacked' | 'inline' | undefined;
  /** Whether the facts that did not change are listed, and not only counted. The caller's when given, with `onShowUnchangedChange`; the part's own while absent. */
  readonly showUnchanged?: boolean | undefined;
  readonly onShowUnchangedChange?: ((show: boolean) => void) | undefined;
  /** The person asks for the rows of a group that were left out (its `omitted`). */
  readonly onShowOmitted?: ((groupId: string) => void) | undefined;
};

export type DiffViewProps = DiffViewFrame &
  DataAttributes &
  (DiffViewReady | DiffViewLoading | DiffViewFailed);

const BARS = [60, 44, 52] as const;

/** The mark that stands in place of a value that is not recorded when the caller names none: an eye that is shut. */
const NOT_RECORDED = 'eye-off';

/**
 * One side of a row: the value drawn in a tint that says which side it is (its word is read, and the sign and the word of the row say it in sight), or the mark that says it is not recorded: a glyph named by the caller's reason, which is its
 * tip and what a screen reader says. A value that did not change (`same`) has no tint.
 */
function CellView({
  cell,
  side,
  code,
  prefix,
}: {
  readonly cell: DiffCell;
  readonly side: 'before' | 'after' | 'same';
  readonly code: boolean;
  readonly prefix: string | undefined;
}) {
  if (cell.kind === 'unknown') {
    return (
      <span className={styles.unknown} data-ov-part="unknown">
        <Badge icon={cell.glyph ?? NOT_RECORDED} label={cell.reason} focusable={false} />
      </span>
    );
  }

  const empty = cell.value === '';
  const { shown, rest } = clip(textOf(cell.value));
  return (
    <span
      className={styles.val}
      data-ov-part="value"
      data-ov-side={side}
      data-ov-code={code ? '' : undefined}
      data-ov-selectable
    >
      {prefix === undefined ? null : <span className={styles.hidden}>{prefix}</span>}
      {empty ? <MissingValue name="Empty text" /> : shown}
      {rest > 0 ? (
        <span className={styles.rest} {...dataAttributes(tip(`${String(rest)} more characters`))}>
          {`\u2026 +${String(rest)}`}
        </span>
      ) : null}
    </span>
  );
}

/** A count of what was left out, or of the facts that are not listed: a plus and a number, named by its tip. */
function More({ count, words }: { readonly count: number; readonly words: string }) {
  return (
    <span className={styles.rest} role="img" aria-label={words} {...dataAttributes(tip(words))}>
      {`+${String(count)}`}
    </span>
  );
}

/**
 * The facts that did not change: a count that stands for them (`= 3`), named by its tip with the names it has. When it has the facts it is a button, and pressing it lists them with their values in muted rows, and pressing it again puts them away.
 * Without the facts it is a count and nothing more.
 */
function Unchanged({
  unchanged,
  show,
  onToggle,
}: {
  readonly unchanged: DiffUnchanged;
  readonly show: boolean;
  readonly onToggle: () => void;
}) {
  const listId = useId();
  if (unchanged.count === 0) {
    return null;
  }

  const items = unchanged.items ?? [];
  const listed = show && items.length > 0;
  const name = `${String(unchanged.count)} unchanged`;
  const chip = (
    <>
      <span aria-hidden="true">{SIGNS.same}</span>
      <b>{unchanged.count}</b>
    </>
  );
  return (
    <div className={styles.kept} data-ov-part="unchanged">
      {items.length === 0 ? (
        <span
          className={styles.same}
          role="img"
          aria-label={name}
          data-ov-part="same"
          {...dataAttributes(tip(unchangedText(unchanged)))}
        >
          {chip}
        </span>
      ) : (
        <button
          type="button"
          tabIndex={0}
          className={styles.same}
          aria-label={name}
          aria-expanded={show}
          aria-controls={listed ? listId : undefined}
          data-ov-part="same"
          {...dataAttributes(tip(unchangedText(unchanged)))}
          onClick={onToggle}
        >
          {chip}
        </button>
      )}
      {listed ? (
        <div id={listId} className={styles.keptList}>
          {items.map((item) => (
            <div
              key={item.key}
              className={styles.keptRow}
              role="group"
              aria-label={`Unchanged: ${item.key}${item.value === undefined ? '' : `, ${cellText(item.value)}`}`}
              data-ov-part="kept"
            >
              <span className={styles.key} data-ov-code={item.code === true ? '' : undefined}>
                {item.key}
              </span>
              {item.value === undefined ? null : (
                <CellView
                  cell={item.value}
                  side="same"
                  code={item.code === true}
                  prefix={undefined}
                />
              )}
            </div>
          ))}
          {unchanged.count > items.length ? (
            <More
              count={unchanged.count - items.length}
              words={`${String(unchanged.count - items.length)} more`}
            />
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

/** A block of rows: a group's, or the rows inside a changed list or object. */
function Block({
  block,
  show,
  onToggle,
  nested,
}: {
  readonly block: DiffRows;
  readonly show: boolean;
  readonly onToggle: () => void;
  readonly nested: boolean;
}) {
  return (
    <>
      {block.rows.length === 0 ? null : (
        <div
          className={nested ? styles.nested : styles.rows}
          data-ov-part={nested ? 'nested' : 'rows'}
        >
          {block.rows.map((row) => (
            <RowView key={row.id} row={row} show={show} onToggle={onToggle} />
          ))}
          {nested ? (
            <Unchanged unchanged={block.unchanged} show={show} onToggle={onToggle} />
          ) : null}
          {nested && (block.omitted ?? 0) > 0 ? (
            <More count={block.omitted ?? 0} words={`${String(block.omitted)} more not shown`} />
          ) : null}
        </div>
      )}
    </>
  );
}

/**
 * One fact that changed: its sign (+, − or ≠), its key and the values of its two sides, or the rows of what differs inside it. The word of the sign is its tip and the name of the row, which is read as one sentence, and is not written beside it.
 * A note says what the caller knows of when: a change that happened while nothing was observed carries the span as the tip of a `~` after the key, and is never given a time.
 */
function RowView({
  row,
  show,
  onToggle,
}: {
  readonly row: DiffRow;
  readonly show: boolean;
  readonly onToggle: () => void;
}) {
  const code = row.code === true;
  const both = row.before !== undefined && row.after !== undefined;
  const note = row.note?.trim() ?? '';
  return (
    <div
      className={styles.row}
      role="group"
      aria-label={rowSentence(row)}
      data-ov-part="row"
      data-ov-status={row.status}
    >
      <span
        className={styles.mark}
        data-ov-status={row.status}
        aria-hidden="true"
        {...dataAttributes(tip(WORDS[row.status]))}
      >
        {SIGNS[row.status]}
      </span>
      <div className={styles.main}>
        <div className={styles.keyline}>
          <span className={styles.key} data-ov-code={code ? '' : undefined}>
            {row.key}
          </span>
          {note === '' ? null : (
            <span
              className={styles.range}
              aria-hidden="true"
              data-ov-part="note"
              {...dataAttributes(tip(note))}
            >
              {UNDATED_CLOCK}
            </span>
          )}
        </div>
        {row.nested === undefined ? (
          <div className={styles.values} data-ov-part="values">
            {row.before === undefined ? null : (
              <CellView
                cell={row.before}
                side="before"
                code={code}
                prefix={both ? 'Before: ' : undefined}
              />
            )}
            {both ? (
              <span className={styles.arrow} role="img" aria-label="to">
                {'\u2192'}
              </span>
            ) : null}
            {row.after === undefined ? null : (
              <CellView
                cell={row.after}
                side="after"
                code={code}
                prefix={both ? 'After: ' : undefined}
              />
            )}
          </div>
        ) : (
          <Block block={row.nested} show={show} onToggle={onToggle} nested />
        )}
      </div>
    </div>
  );
}

/** What changed in a group, as a sign and a number each, added first: `+2`, `−1`, `≠1`. The words are the tip and the name. */
function Counts({ counts }: { readonly counts: DiffCounts }) {
  const kinds = (['added', 'removed', 'changed'] as const).filter((status) => counts[status] > 0);
  if (kinds.length === 0) {
    return null;
  }

  return (
    <span className={styles.counts} data-ov-part="counts">
      {kinds.map((status) => {
        const words = `${String(counts[status])} ${status}`;
        return (
          <span
            key={status}
            className={styles.count}
            data-ov-status={status}
            role="img"
            aria-label={words}
            {...dataAttributes(tip(words))}
          >
            {`${SIGNS[status]}${String(counts[status])}`}
          </span>
        );
      })}
    </span>
  );
}

function GroupView({
  group,
  show,
  onToggle,
  onShowOmitted,
}: {
  readonly group: DiffGroup;
  readonly show: boolean;
  readonly onToggle: () => void;
  readonly onShowOmitted: ((groupId: string) => void) | undefined;
}) {
  const counts = group.counts ?? countRows(group.rows);
  const omitted = group.omitted ?? 0;
  const total = counts.added + counts.removed + counts.changed;
  return (
    <Disclosure
      title={group.title}
      aside={<Counts counts={counts} />}
      defaultOpen
      data-ov-part="group"
      data-ov-group={group.id}
    >
      <Block block={group} show={show} onToggle={onToggle} nested={false} />
      <Unchanged unchanged={group.unchanged} show={show} onToggle={onToggle} />
      {omitted === 0 ? null : onShowOmitted === undefined ? (
        <div data-ov-part="omitted">
          <More count={omitted} words={`${String(omitted)} more changed not shown`} />
        </div>
      ) : (
        <div data-ov-part="omitted">
          <Button
            variant="ghost"
            size="compact"
            description={`Show all ${String(total)} changed ${group.title.toLowerCase()}`}
            onClick={() => {
              onShowOmitted(group.id);
            }}
          >
            {`Show all ${String(total)}`}
          </Button>
        </div>
      )}
    </Disclosure>
  );
}

/** A time that is known only as a stretch (a version found after a gap): a tilde and the latest instant it can be, with both ends of the stretch as its name and its tip. It is never drawn as a time it does not have. */
function Range({
  between,
  zone,
  referenceYear,
}: {
  readonly between: NonNullable<DiffEnd['between']>;
  readonly zone: string;
  readonly referenceYear: number | undefined;
}) {
  const from = countOf(between.from);
  const to = countOf(between.to);
  const ends = {
    from: from === undefined ? between.from : momentText(from, zone, referenceYear, true),
    to: to === undefined ? between.to : momentText(to, zone, referenceYear, true),
  };
  return (
    <span
      role="img"
      aria-label={foundAfterGapName(ends)}
      data-ov-part="range"
      {...dataAttributes(tip(foundAfterGapTip(ends)))}
    >
      {`${UNDATED_CLOCK} ${ends.to}`}
    </span>
  );
}

/** One end of the comparison: which it is, when, and whether it is a version at all. A time that is not known is a dash, or, when the stretch it lies in is known, a `~` and the end of that stretch. */
function End({
  end,
  zone,
  referenceYear,
}: {
  readonly end: DiffEnd;
  readonly zone: string;
  readonly referenceYear: number | undefined;
}) {
  const count = end.at === undefined ? undefined : countOf(end.at);
  const word =
    end.state === 'present' ? undefined : end.state === 'removed' ? 'Removed' : 'Not observed';
  return (
    <div className={styles.end} data-ov-part="end" data-ov-state={end.state}>
      <small>{end.label}</small>
      <b>
        {count !== undefined ? (
          momentText(count, zone, referenceYear, true)
        ) : end.between === undefined ? (
          <MissingValue name="No time" />
        ) : (
          <Range between={end.between} zone={zone} referenceYear={referenceYear} />
        )}
      </b>
      {word === undefined || end.label.toLowerCase().includes(word.toLowerCase()) ? null : (
        <span className={styles.endState}>{word}</span>
      )}
    </div>
  );
}

/** The latest instant an end can be: its time, or the end of the stretch it lies in. */
const latestOf = (end: DiffEnd): bigint | undefined => countOf(end.at ?? end.between?.to ?? '');

/** The two ends, in a header that stays in view, read first as a group named `Versions compared`. The earlier end says its year when it is not the later one's. */
function Ends({
  before,
  after,
  mode,
  timeZone,
}: {
  readonly before: DiffEnd;
  readonly after: DiffEnd;
  readonly mode: TimeZoneMode | undefined;
  readonly timeZone: string | undefined;
}) {
  const zone = resolveZone(mode ?? 'local', timeZone);
  const first = latestOf(before);
  const second = latestOf(after);
  const newest = first === undefined ? second : second === undefined ? first : max(first, second);
  const referenceYear = newest === undefined ? undefined : yearAt(newest, zone);
  return (
    <div className={styles.ends} role="group" aria-label="Versions compared" data-ov-part="ends">
      <End end={before} zone={zone} referenceYear={referenceYear} />
      <span className={styles.to} aria-hidden="true">
        <Icon name="arrow-right" />
      </span>
      <End end={after} zone={zone} referenceYear={referenceYear} />
    </div>
  );
}

function ReadyDiff({ view }: { readonly view: DiffViewReady & DiffViewFrame & DataAttributes }) {
  const [own, setOwn] = useState(false);
  const show = view.showUnchanged ?? own;
  const changed = view.groups.some((group) => group.rows.length > 0 || (group.omitted ?? 0) > 0);
  const unobserved = view.before.state === 'not-observed' || view.after.state === 'not-observed';
  const toggle = (): void => {
    if (view.showUnchanged === undefined) {
      setOwn(!show);
    }

    view.onShowUnchangedChange?.(!show);
  };

  const onCopy = (event: ClipboardEvent<HTMLDivElement>) => {
    // A copy of a group's heading carries that group; anywhere else it carries the whole comparison.
    const owner = event.target instanceof Element ? event.target.closest('[data-ov-group]') : null;
    const id = owner?.getAttribute('data-ov-group');
    const groups =
      id === null || id === undefined
        ? view.groups
        : view.groups.filter((group) => group.id === id);
    event.clipboardData.setData('text/plain', groupsText(groups));
    event.preventDefault();
  };

  return (
    <div
      {...dataAttributes(view)}
      className={styles.root}
      role="group"
      aria-label={view['aria-label']}
      data-ov-part="diff-view"
      data-ov-arrangement={view.arrangement ?? 'auto'}
      onCopy={onCopy}
    >
      <Ends before={view.before} after={view.after} mode={view.zone} timeZone={view.timeZone} />
      <div className={styles.groups}>
        {changed ? null : (
          <div
            className={styles.state}
            role="status"
            data-ov-part="no-differences"
            data-ov-why={unobserved ? 'not-observed' : 'same'}
          >
            {unobserved ? (
              <EmptyState icon="eye-off" title="Changes unknown" compact />
            ) : (
              <EmptyState icon="circle-check" title="No differences" compact />
            )}
          </div>
        )}
        {view.groups.map((group) => (
          <GroupView
            key={group.id}
            group={group}
            show={show}
            onToggle={toggle}
            onShowOmitted={view.onShowOmitted}
          />
        ))}
      </div>
    </div>
  );
}

/**
 * What differs between two versions of one thing, in groups (its details, its labels, its relationships): facts added, removed and changed, each with a sign
 * and a word, its old value above or before its new one, and what did not change counted (`= 3`), a count that lists them when it is pressed. Nothing on the part is a sentence:
 * a group's counts are signs and numbers (`+2 −1 ≠1`), a change that happened while nothing was observed carries a `~` whose tip gives the span and says that
 * when is unknown, a value that is not recorded is a glyph (an eye that is shut, a lock for a label kept by name only) named by the caller's reason, and a version found after
 * a gap has a `~` and the end of the stretch it lies in for a time. The words are the tips and the accessible names. A value may be a string, a number, a boolean, a list or an object; `diffRecords` compares two versions' records and defines how lists and
 * objects are compared and shown (nested rows). The part reads nothing: the caller reads both versions and gives it the result, and when either failed the part fails as a whole, since half
 * a comparison would mislead. It never says "no differences" unless both versions were read in full and neither end is time that was not observed: then it says "changes unknown" and draws an eye that is shut.
 *
 * The two ends stay in view at the top while the groups scroll. Each group is a heading that collapses and expands (a Tab stop, Enter or Space), over rows that are
 * content, not stops; each row is one sentence for a screen reader (`Changed: Restarts, from 1 to 2.`), and the sign is not read, the word is. Command-C copies the
 * group under the focus, or the whole comparison, as plain text. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Logs & history
 * @icon file-diff
 */
export function DiffView(props: DiffViewProps) {
  if (props.state === 'ready') {
    return <ReadyDiff view={props} />;
  }

  if (props.state === 'failed') {
    return (
      <div
        {...dataAttributes(props)}
        className={styles.root}
        data-ov-part="diff-view"
        data-ov-state="failed"
      >
        <div className={styles.state} role="alert">
          <EmptyState
            icon="triangle-alert"
            title="Couldn’t compare versions"
            hint={props.message}
            action={{ label: 'Try again', icon: 'refresh', onSelect: props.onRetry }}
            compact
          />
        </div>
      </div>
    );
  }

  return (
    <div
      {...dataAttributes(props)}
      className={styles.root}
      data-ov-part="diff-view"
      data-ov-state="loading"
    >
      <Ends before={props.before} after={props.after} mode={props.zone} timeZone={props.timeZone} />
      <div
        className={`${styles.skeleton} ${reveal.reveal}`}
        role="status"
        aria-busy="true"
        aria-label="Loading comparison"
      >
        {BARS.map((width) => (
          <span key={width} className={styles.bar} style={{ '--_w': `${String(width)}%` }} />
        ))}
      </div>
    </div>
  );
}
