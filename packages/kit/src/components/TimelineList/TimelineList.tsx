// The list behind `HistoryList` and `ChangeList`: rows in time order, grouped by day under a header that sticks to the top while its day
// scrolls, with the places where nothing was observed kept in line. It is a listbox with one Tab stop: the focus stays on the list and the row
// it is on is the active descendant, so a long list is windowed without the focus ever being lost to a row that is unmounted.
import {
  useEffectEvent,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { heightOf, useMeasure } from '../../shared/useMeasure';
import { resolveZone } from '../TimeAxis/zone';
import { ChangeRow, DayHeader, DayProbe, GapRow, Spacer, StartRow } from './Rows';
import { EmptyBody, FailedBody, Footer, LoadingBody, NothingBody } from './States';
import styles from './TimelineList.module.css';
import {
  buildTimeline,
  estimateSize,
  faceOf,
  nextCompare,
  type Entry,
  type FaceContext,
  type RowEntry,
} from './model';
import type {
  HistoryCompare,
  HistoryListComparing,
  HistoryListDensity,
  HistoryListEmpty,
  HistoryListFailed,
  HistoryListFrame,
  HistoryListLoading,
  HistoryListReady,
  TimelineRow,
} from './types';
import { WINDOW_FROM, useWindowedRows } from './useWindowedRows';
import { LOADING_FOOTER, LOAD_MORE, footerText, type Nouns } from './words';

/** Which list this is: the versions of one thing, or the changes of many. */
export type TimelineVariant = 'versions' | 'changes';

type ReadyProps = HistoryListFrame &
  HistoryListReady<TimelineRow> &
  HistoryListComparing &
  DataAttributes;

/** The props of a list, whole: the part's own wrapper hands them over, so no prop is copied or spread on the way. */
export type TimelineListProps = {
  readonly variant: TimelineVariant;
  readonly list:
    | ReadyProps
    | (HistoryListFrame & HistoryListLoading & DataAttributes)
    | (HistoryListFrame & HistoryListEmpty & DataAttributes)
    | (HistoryListFrame & HistoryListFailed & DataAttributes);
};

const NOUNS: Readonly<Record<TimelineVariant, Nouns>> = {
  versions: { noun: 'version', plural: 'versions' },
  changes: { noun: 'change', plural: 'changes' },
};

const DENSITY: Readonly<Record<TimelineVariant, HistoryListDensity>> = {
  versions: 'dense',
  changes: 'comfortable',
};

/** The height of a day header until it has been measured, in px. */
const HEADER_FALLBACK = 28;

const NO_ENDS: HistoryCompare = [undefined, undefined];

function nounsOf(variant: TimelineVariant, { noun, plural }: HistoryListFrame): Nouns {
  return { noun: noun ?? NOUNS[variant].noun, plural: plural ?? NOUNS[variant].plural };
}

/** The box every state sits in: one column that fills the room it is given, whose list is the part that scrolls. */
function Frame({
  variant,
  list,
  dense,
  marks,
  children,
}: {
  readonly variant: TimelineVariant;
  readonly list: DataAttributes;
  readonly dense: boolean;
  readonly marks: boolean;
  readonly children: ReactNode;
}) {
  return (
    <div
      {...dataAttributes(list)}
      className={styles.root}
      data-ov-part="timeline"
      data-ov-variant={variant}
      data-ov-density={dense ? 'dense' : 'comfortable'}
      data-ov-marks={marks ? '' : undefined}
    >
      {children}
    </div>
  );
}

export function TimelineList({ variant, list }: TimelineListProps) {
  const nouns = nounsOf(variant, list);
  const dense = (list.density ?? DENSITY[variant]) === 'dense';
  switch (list.state) {
    case 'loading':
      return (
        <Frame variant={variant} list={list} dense={dense} marks={false}>
          <LoadingBody nouns={nouns} />
          <Footer text={LOADING_FOOTER} partial={false} gaps={0} note={undefined} actions={null} />
        </Frame>
      );
    case 'empty':
      return (
        <Frame variant={variant} list={list} dense={dense} marks={false}>
          <EmptyBody why={list.why} title={list.title} text={list.text} action={list.action} />
        </Frame>
      );
    case 'failed':
      return (
        <Frame variant={variant} list={list} dense={dense} marks={false}>
          <FailedBody nouns={nouns} message={list.message} onRetry={list.onRetry} />
        </Frame>
      );
    case 'ready':
      return list.rows.length === 0 ? (
        <Frame variant={variant} list={list} dense={dense} marks={false}>
          <NothingBody />
        </Frame>
      ) : (
        <ReadyList variant={variant} list={list} nouns={nouns} dense={dense} />
      );
  }
}

type ReadyListProps = {
  readonly variant: TimelineVariant;
  readonly list: ReadyProps;
  readonly nouns: Nouns;
  readonly dense: boolean;
};

function ReadyList({ variant, list, nouns, dense }: ReadyListProps) {
  const uid = useId();
  const scroller = useRef<HTMLDivElement>(null);
  const probe = useRef<HTMLDivElement>(null);
  const zone = resolveZone(list.zone ?? 'local', list.timeZone);
  const timeline = buildTimeline(list.rows, { zone, nouns });
  const { entries, options } = timeline;
  const context: FaceContext = { zone, referenceYear: timeline.referenceYear, dense };
  const windowed = entries.length > WINDOW_FROM;
  const headerHeight = useMeasure(probe, heightOf, HEADER_FALLBACK);
  const virtual = useWindowedRows({
    count: entries.length,
    enabled: windowed,
    getScrollElement: () => scroller.current,
    estimateSize: (index) => estimateSize(entries[index], dense),
    getItemKey: (index) => entries[index]?.key ?? String(index),
    headerOf: timeline.headerOf,
    headerHeight,
  });

  // What can be chosen: a version, or any row when the caller can say what to do with one; the marks of a comparison only on versions.
  const compareOn = variant === 'versions' && list.onCompareChange !== undefined;
  const ends = variant === 'versions' ? (list.compare ?? NO_ENDS) : NO_ENDS;
  const choosable = list.onSelect !== undefined || compareOn || ends !== NO_ENDS;
  const selectedOption =
    list.selectedId === undefined ? -1 : (timeline.optionOf.get(list.selectedId) ?? -1);

  // The active row is the one the focus is on, kept by its id: a list that is read again keeps it, and when the read drops the row the one
  // that is where it was becomes active. Before the person has moved it is the selected row, or the first.
  const [at, setAt] = useState<{ readonly key: string; readonly index: number } | undefined>(
    undefined,
  );
  const count = options.length;
  const found = at === undefined ? -1 : (timeline.optionOf.get(at.key) ?? -1);
  const active =
    count === 0
      ? -1
      : at === undefined
        ? Math.max(selectedOption, 0)
        : found >= 0
          ? found
          : Math.min(at.index, count - 1);

  const entryOfOption = (option: number): RowEntry | undefined => {
    const entry = entries[options[option] ?? -1];
    return entry?.type === 'row' ? entry : undefined;
  };

  const settle = (option: number) => {
    const entry = entryOfOption(option);
    if (entry !== undefined) {
      setAt({ key: entry.row.id, index: option });
    }
  };

  /** Brings the row at `option` into view by the least that does it, below the header that sticks to the top. */
  const reveal = (option: number) => {
    const node = scroller.current;
    const entryIndex = options[option];
    if (node === null || entryIndex === undefined) {
      return;
    }

    if (windowed) {
      virtual.scrollToIndex(entryIndex, { align: 'auto' });
      return;
    }

    const row = node.querySelector<HTMLElement>(`[data-ov-option="${String(option)}"]`);
    if (row === null) {
      return;
    }

    const view = node.getBoundingClientRect();
    const box = row.getBoundingClientRect();
    const top = view.top + headerHeight;
    if (box.top < top) {
      node.scrollTop -= top - box.top;
    } else if (box.bottom > view.bottom) {
      node.scrollTop += box.bottom - view.bottom;
    }
  };

  const go = (next: number) => {
    const to = Math.min(Math.max(next, 0), count - 1);
    if (to >= 0) {
      settle(to);
      reveal(to);
    }
  };

  /** The option a page away from `from`: as many rows as fit the room under the header, by the size each row is thought to have. */
  const pageFrom = (from: number, direction: 1 | -1): number => {
    const room = Math.max(1, (scroller.current?.clientHeight ?? 0) - headerHeight);
    const first = (options[from] ?? 0) + direction;
    let target = from;
    let used = 0;
    for (let index = first; index >= 0 && index < entries.length; index += direction) {
      const entry = entries[index];
      used += estimateSize(entry, dense);
      if (used > room) {
        break;
      }

      if (entry?.type === 'row') {
        target = entry.option;
      }
    }

    return target === from ? from + direction : target;
  };

  const choose = (option: number) => {
    const row = entryOfOption(option)?.row;
    if (row?.kind === 'change') {
      list.onSelect?.(row.id);
    } else if (row?.kind === 'gap') {
      list.onGapActivate?.(row.span);
    }
  };

  const mark = (option: number) => {
    const row = entryOfOption(option)?.row;
    if (row?.kind === 'change') {
      list.onCompareChange?.(nextCompare(ends, row.id));
    }
  };

  const truncated = list.truncated;
  const loadMore = () => {
    if (truncated?.onLoadMore !== undefined && truncated.loadingMore !== true) {
      truncated.onLoadMore();
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // The keys of a control inside the list are the control's, and a chord and a composition are not the list's.
    if (
      event.target !== event.currentTarget ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey
    ) {
      return;
    }

    switch (event.key) {
      case 'ArrowDown':
        go(active + 1);
        break;
      case 'ArrowUp':
        go(active - 1);
        break;
      case 'Home':
        go(0);
        break;
      case 'End':
        go(count - 1);
        loadMore();
        break;
      case 'PageDown':
        go(pageFrom(active, 1));
        break;
      case 'PageUp':
        go(pageFrom(active, -1));
        break;
      case 'Enter':
        if (!event.repeat) {
          choose(active);
        }

        break;
      case ' ':
        if (!event.repeat) {
          if (compareOn) {
            mark(active);
          } else {
            const row = entryOfOption(active)?.row;
            if (row?.kind === 'change') {
              list.onSelect?.(row.id);
            }
          }
        }

        break;
      case 'Escape':
        // Escape is the list's only while there are marks to clear: otherwise it belongs to whatever holds the list.
        if (!compareOn || (ends[0] === undefined && ends[1] === undefined)) {
          return;
        }

        list.onCompareChange?.(NO_ENDS);
        break;
      default:
        return;
    }

    event.preventDefault();
  };

  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    const node = event.target instanceof Element ? event.target.closest('[data-ov-option]') : null;
    const option = node === null ? Number.NaN : Number(node.getAttribute('data-ov-option'));
    if (!Number.isInteger(option) || entryOfOption(option) === undefined) {
      return;
    }

    settle(option);
    if (compareOn && (event.metaKey || event.ctrlKey)) {
      mark(option);
    } else {
      choose(option);
    }
  };

  // Tab lands on the selected row, or on the first.
  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    if (event.target === event.currentTarget) {
      settle(Math.max(selectedOption, 0));
    }
  };

  // A copy carries the active row as one line of plain text: its time, its words and its chips.
  const onCopy = (event: ClipboardEvent<HTMLDivElement>) => {
    const row = entryOfOption(active)?.row;
    if (row !== undefined) {
      event.clipboardData.setData('text/plain', faceOf(row, context).copy);
      event.preventDefault();
    }
  };

  // The selected row is brought into view when the caller moves the selection, and when the list first has one.
  const showSelected = useEffectEvent(() => {
    if (selectedOption >= 0) {
      reveal(selectedOption);
    }
  });
  const selectedId = list.selectedId;
  useLayoutEffect(() => {
    showSelected();
  }, [selectedId]);

  const size = truncated === undefined ? count : -1;
  const [first, second] = ends;
  const renderEntry = (
    entry: Entry,
    index: number,
    measure: ((element: Element | null) => void) | undefined,
  ) => {
    if (entry.type === 'day') {
      return <DayHeader key={entry.key} entry={entry} index={index} measure={measure} />;
    }

    const row = entry.row;
    const id = `${uid}-${String(entry.option)}`;
    const isActive = entry.option === active;
    if (row.kind === 'gap') {
      return (
        <GapRow
          key={entry.key}
          id={id}
          entry={entry}
          face={faceOf(row, context)}
          index={index}
          size={size}
          active={isActive}
          measure={measure}
        />
      );
    }

    if (row.kind === 'start') {
      return (
        <StartRow
          key={entry.key}
          id={id}
          entry={entry}
          face={faceOf(row, context)}
          index={index}
          size={size}
          active={isActive}
          measure={measure}
        />
      );
    }

    const letter = row.id === first ? 'A' : row.id === second ? 'B' : undefined;
    const selected = choosable ? row.id === list.selectedId || letter !== undefined : undefined;
    return (
      <ChangeRow
        key={entry.key}
        id={id}
        entry={entry}
        row={row}
        face={faceOf(row, context)}
        index={index}
        size={size}
        selected={selected}
        active={isActive}
        mark={letter}
        dense={dense}
        measure={measure}
      />
    );
  };

  // Only the entries in the window are mounted, in the normal flow; the room above, below and between them (between a header that is
  // pinned and the window it governs) is empty space of the height the entries there are known to have.
  const windowedNodes = () => {
    const mounted: ReactNode[] = [];
    let edge = 0;
    for (const item of virtual.items) {
      const entry = entries[item.index];
      if (entry === undefined) {
        continue;
      }

      if (item.start > edge) {
        mounted.push(<Spacer key={`before-${String(item.index)}`} height={item.start - edge} />);
      }

      mounted.push(renderEntry(entry, item.index, virtual.measure));
      edge = item.start + item.size;
    }

    mounted.push(<Spacer key="after" height={Math.max(0, virtual.totalSize - edge)} />);
    return mounted;
  };

  const nodes = windowed
    ? windowedNodes()
    : entries.map((entry, index) => renderEntry(entry, index, undefined));

  const activeEntry = active < 0 ? -1 : (options[active] ?? -1);
  const activeMounted = !windowed || virtual.items.some((item) => item.index === activeEntry);

  const actions =
    truncated === undefined ? null : (
      <>
        {truncated.onLoadMore === undefined ? null : (
          <Button
            variant="ghost"
            size="compact"
            busy={truncated.loadingMore === true}
            onClick={loadMore}
          >
            {LOAD_MORE}
          </Button>
        )}
        {truncated.advice === undefined ? null : (
          <Button variant="ghost" size="compact" onClick={truncated.advice.onSelect}>
            {truncated.advice.label}
          </Button>
        )}
      </>
    );

  return (
    <Frame variant={variant} list={list} dense={dense} marks={choosable && variant === 'versions'}>
      <div
        ref={scroller}
        className={styles.scroller}
        role="listbox"
        data-ov-chooser=""
        aria-label={list['aria-label']}
        aria-multiselectable={compareOn ? true : undefined}
        aria-activedescendant={
          active < 0 || !activeMounted ? undefined : `${uid}-${String(active)}`
        }
        tabIndex={0}
        data-ov-scroll-region=""
        data-ov-part="scroller"
        onKeyDown={onKeyDown}
        onClick={onClick}
        onFocus={onFocus}
        onCopy={onCopy}
      >
        <div className={styles.window} data-ov-part="window">
          {nodes}
        </div>
        <DayProbe probe={probe} />
      </div>
      <Footer
        text={footerText(timeline.changes, truncated?.atLeast, nouns)}
        partial={truncated !== undefined}
        gaps={timeline.spansDays ? 0 : timeline.gaps}
        note={list.note}
        actions={actions}
      />
    </Frame>
  );
}
