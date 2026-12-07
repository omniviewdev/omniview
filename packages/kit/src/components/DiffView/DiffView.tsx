import { useState, type ClipboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { Checkbox } from '../Checkbox';
import { Disclosure } from '../Disclosure';
import { EmptyState } from '../EmptyState';
import { Icon } from '../Icon';
import { MissingValue } from '../MissingValue';
import { Notice } from '../Notice';
import { momentText, yearAt } from '../TimeAxis/format';
import { max } from '../TimeAxis/instant';
import { resolveZone, type TimeZoneMode } from '../TimeAxis/zone';
import { countOf } from '../TimelineList/model';
import styles from './DiffView.module.css';
import { SIGNS, WORDS, cellText, clip, countRows, countsText, groupsText, rowSentence, textOf, unchangedText } from './format';
import type { DiffCell, DiffEnd, DiffGroup, DiffRow, DiffRows, DiffUnchanged } from './types';

/** What every state takes. */
type DiffViewFrame = {
  /** Which wall clock the two ends are written in: the viewer's own (`local`, the default) or `utc`. It is the choice the time axis takes. */
  readonly zone?: TimeZoneMode | undefined;
  /** The IANA name of the zone `local` means (`America/Chicago`); the viewer's own when left out. */
  readonly timeZone?: string | undefined;
};

/** Both versions are being read. The ends stay, because they are already known; static bars stand in for the rest. */
export type DiffViewLoading = { readonly state: 'loading'; readonly before: DiffEnd; readonly after: DiffEnd };

/** One of the versions could not be read. Nothing is shown of the other: half a comparison would mislead. */
export type DiffViewFailed = {
  readonly state: 'failed';
  /** What went wrong, in a sentence: `Version B could not be read.` The part adds the heading and says that nothing is shown. */
  readonly message: string;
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

export type DiffViewProps = DiffViewFrame & DataAttributes & (DiffViewReady | DiffViewLoading | DiffViewFailed);

const BARS = [60, 44, 52] as const;

/**
 * One side of a row: the value drawn in a tint that says which side it is (its word is read, and the sign and the word of the row say it in sight), or the statement
 * that it is not recorded. A value that did not change (`same`) has no tint.
 */
function CellView({ cell, side, code, prefix }: { readonly cell: DiffCell; readonly side: 'before' | 'after' | 'same'; readonly code: boolean; readonly prefix: string | undefined }) {
  if (cell.kind === 'unknown') {
    return (
      <span className={styles.unknown} data-ov-part="unknown">
        <Icon name="eye-off" size={12} />
        {cell.reason}
      </span>
    );
  }

  const empty = cell.value === '';
  const { shown, rest } = clip(textOf(cell.value));
  return (
    <span className={styles.val} data-ov-part="value" data-ov-side={side} data-ov-code={code ? '' : undefined} data-ov-selectable>
      {prefix === undefined ? null : <span className={styles.hidden}>{prefix}</span>}
      {empty ? <MissingValue name="Empty text" /> : shown}
      {rest > 0 ? <span className={styles.rest}>{`\u2026 ${String(rest)} more characters`}</span> : null}
    </span>
  );
}

/** The facts that did not change: counted and named, or, when the person asks, listed with their values in muted rows. */
function Unchanged({ unchanged, show }: { readonly unchanged: DiffUnchanged; readonly show: boolean }) {
  if (unchanged.count === 0) {
    return null;
  }

  const items = unchanged.items ?? [];
  if (!show || items.length === 0) {
    return (
      <div className={styles.caption} data-ov-part="unchanged">
        {unchangedText(unchanged)}
      </div>
    );
  }

  return (
    <div className={styles.kept} data-ov-part="unchanged">
      <div className={styles.caption}>{`${String(unchanged.count)} unchanged`}</div>
      {items.map((item) => (
        <div key={item.key} className={styles.keptRow} role="group" aria-label={`Unchanged: ${item.key}${item.value === undefined ? '' : `, ${cellText(item.value)}`}`} data-ov-part="kept">
          <span className={styles.key} data-ov-code={item.code === true ? '' : undefined}>
            {item.key}
          </span>
          {item.value === undefined ? null : <CellView cell={item.value} side="same" code={item.code === true} prefix={undefined} />}
        </div>
      ))}
      {unchanged.count > items.length ? <div className={styles.caption}>{`and ${String(unchanged.count - items.length)} more`}</div> : null}
    </div>
  );
}

/** A block of rows: a group's, or the rows inside a changed list or object. */
function Block({ block, show, nested }: { readonly block: DiffRows; readonly show: boolean; readonly nested: boolean }) {
  return (
    <>
      {block.rows.length === 0 ? null : (
        <div className={nested ? styles.nested : styles.rows} data-ov-part={nested ? 'nested' : 'rows'}>
          {block.rows.map((row) => (
            <RowView key={row.id} row={row} show={show} />
          ))}
          {nested ? <Unchanged unchanged={block.unchanged} show={show} /> : null}
          {nested && (block.omitted ?? 0) > 0 ? <div className={styles.caption}>{`${String(block.omitted)} more not shown`}</div> : null}
        </div>
      )}
    </>
  );
}

/**
 * One fact that changed: its sign (a mark and a word, never a tint alone), its key and word, and the values of its two sides, or the rows of what differs
 * inside it. It is read as one sentence. A note says what the caller knows of when: a change that happened while nothing was observed carries the span, and is
 * never given a time.
 */
function RowView({ row, show }: { readonly row: DiffRow; readonly show: boolean }) {
  const code = row.code === true;
  const both = row.before !== undefined && row.after !== undefined;
  return (
    <div className={styles.row} role="group" aria-label={rowSentence(row)} data-ov-part="row" data-ov-status={row.status}>
      <span className={styles.mark} data-ov-status={row.status} aria-hidden="true">
        {SIGNS[row.status]}
      </span>
      <div className={styles.main}>
        <div className={styles.keyline}>
          <span className={styles.key} data-ov-code={code ? '' : undefined}>
            {row.key}
          </span>
          <span className={styles.word}>{WORDS[row.status]}</span>
        </div>
        {row.nested === undefined ? (
          <div className={styles.values} data-ov-part="values">
            {row.before === undefined ? null : <CellView cell={row.before} side="before" code={code} prefix={both ? 'Before: ' : undefined} />}
            {both ? (
              <span className={styles.arrow} role="img" aria-label="to">
                {'\u2192'}
              </span>
            ) : null}
            {row.after === undefined ? null : <CellView cell={row.after} side="after" code={code} prefix={both ? 'After: ' : undefined} />}
          </div>
        ) : (
          <Block block={row.nested} show={show} nested />
        )}
        {row.note === undefined || row.note === '' ? null : (
          <div className={styles.note} data-ov-part="note">
            <Icon name="clock" size={12} />
            <span>{row.note}</span>
          </div>
        )}
      </div>
    </div>
  );
}

function GroupView({ group, show, onShowOmitted }: { readonly group: DiffGroup; readonly show: boolean; readonly onShowOmitted: ((groupId: string) => void) | undefined }) {
  const counts = group.counts ?? countRows(group.rows);
  const omitted = group.omitted ?? 0;
  const total = counts.added + counts.removed + counts.changed;
  return (
    <Disclosure title={group.title} meta={countsText(counts, omitted)} defaultOpen data-ov-part="group" data-ov-group={group.id}>
      <Block block={group} show={show} nested={false} />
      <Unchanged unchanged={group.unchanged} show={show} />
      {omitted === 0 ? null : onShowOmitted === undefined ? (
        <div className={styles.caption} data-ov-part="omitted">{`${String(omitted)} more changed not shown`}</div>
      ) : (
        <div data-ov-part="omitted">
          <Button
            variant="ghost"
            size="compact"
            onClick={() => {
              onShowOmitted(group.id);
            }}
          >
            {`Show all ${String(total)} changed ${group.title.toLowerCase()}`}
          </Button>
        </div>
      )}
    </Disclosure>
  );
}

/** One end of the comparison: which it is, when, and whether it is a version at all. A time that is not known is a dash. */
function End({ end, zone, referenceYear }: { readonly end: DiffEnd; readonly zone: string; readonly referenceYear: number | undefined }) {
  const count = end.at === undefined ? undefined : countOf(end.at);
  const word = end.state === 'present' ? undefined : end.state === 'removed' ? 'Removed' : 'Not observed';
  return (
    <div className={styles.end} data-ov-part="end" data-ov-state={end.state}>
      <small>{end.label}</small>
      <b>{count === undefined ? <MissingValue name="No time" /> : momentText(count, zone, referenceYear, true)}</b>
      {word === undefined || end.label.toLowerCase().includes(word.toLowerCase()) ? null : <span className={styles.endState}>{word}</span>}
    </div>
  );
}

/** The two ends, in a header that stays in view: read first, as a group named `Versions compared`. The earlier end says its year when it is not the later one's. */
function Ends({ before, after, mode, timeZone }: { readonly before: DiffEnd; readonly after: DiffEnd; readonly mode: TimeZoneMode | undefined; readonly timeZone: string | undefined }) {
  const zone = resolveZone(mode ?? 'local', timeZone);
  const first = before.at === undefined ? undefined : countOf(before.at);
  const second = after.at === undefined ? undefined : countOf(after.at);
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
  const hasUnchanged = view.groups.some((group) => group.unchanged.count > 0);
  const unobserved = view.before.state === 'not-observed' || view.after.state === 'not-observed';
  const onCopy = (event: ClipboardEvent<HTMLDivElement>) => {
    // A copy of a group's heading carries that group; anywhere else it carries the whole comparison.
    const owner = event.target instanceof Element ? event.target.closest('[data-ov-group]') : null;
    const id = owner?.getAttribute('data-ov-group');
    const groups = id === null || id === undefined ? view.groups : view.groups.filter((group) => group.id === id);
    event.clipboardData.setData('text/plain', groupsText(groups));
    event.preventDefault();
  };

  return (
    <div {...dataAttributes(view)} className={styles.root} role="group" aria-label={view['aria-label']} data-ov-part="diff-view" data-ov-arrangement={view.arrangement ?? 'auto'} onCopy={onCopy}>
      <Ends before={view.before} after={view.after} mode={view.zone} timeZone={view.timeZone} />
      <div className={styles.groups}>
        {!changed && !show ? (
          unobserved ? (
            <Notice tone="info" live="status" title="No differences were recorded.">
              One end of this comparison is a time that was not observed, so changes in between are unknown, not absent.
            </Notice>
          ) : (
            <div className={styles.state} role="status" data-ov-part="no-differences">
              <EmptyState icon="circle-check" title="No differences between these versions" hint="Everything recorded is the same. Unchanged items are listed on request." compact />
            </div>
          )
        ) : (
          view.groups.map((group) => <GroupView key={group.id} group={group} show={show} onShowOmitted={view.onShowOmitted} />)
        )}
      </div>
      {hasUnchanged ? (
        <div className={styles.toggle}>
          <Checkbox
            checked={show}
            label="Show unchanged"
            onCheckedChange={(next) => {
              if (view.showUnchanged === undefined) {
                setOwn(next);
              }

              view.onShowUnchangedChange?.(next);
            }}
          />
        </div>
      ) : null}
    </div>
  );
}

/**
 * What differs between two versions of one thing, in groups (its details, its labels, its relationships): facts added, removed and changed, each with a sign
 * and a word, its old value above or before its new one, and what did not change counted and named, listed on request. A change that happened while nothing
 * was observed carries a note with the span and says that when is unknown. A value that is not recorded says so, and why: it is never drawn as equal, empty or removed.
 * A value may be a string, a number, a boolean, a list or an object; `diffRecords` compares two versions' records and defines how lists and objects are compared
 * and shown (nested rows). The part reads nothing: the caller reads both versions and gives it the result, and when either failed the part fails as a whole, since half
 * a comparison would mislead. It never says "no differences" unless both versions were read in full and neither end is time that was not observed.
 *
 * The two ends stay in view at the top while the groups scroll. Each group is a heading that collapses and expands (a Tab stop, Enter or Space), over rows that are
 * content, not stops; each row is one sentence for a screen reader (`Changed: Restarts, from 1 to 2.`), and the sign is not read, the word is. Command-C copies the
 * group under the focus, or the whole comparison, as plain text. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function DiffView(props: DiffViewProps) {
  if (props.state === 'ready') {
    return <ReadyDiff view={props} />;
  }

  if (props.state === 'failed') {
    return (
      <div {...dataAttributes(props)} className={styles.root} data-ov-part="diff-view" data-ov-state="failed">
        <Notice
          tone="error"
          live="alert"
          title="These versions couldn’t be compared."
          actions={
            <Button variant="secondary" size="compact" icon="refresh" onClick={props.onRetry}>
              Try again
            </Button>
          }
        >
          {`${props.message} Nothing is shown, because half a comparison would mislead.`}
        </Notice>
      </div>
    );
  }

  return (
    <div {...dataAttributes(props)} className={styles.root} data-ov-part="diff-view" data-ov-state="loading">
      <Ends before={props.before} after={props.after} mode={props.zone} timeZone={props.timeZone} />
      <div className={styles.skeleton} role="status" aria-busy="true" aria-label="Loading comparison">
        {BARS.map((width) => (
          <span key={width} className={styles.bar} style={{ '--_w': `${String(width)}%` }} />
        ))}
      </div>
    </div>
  );
}
