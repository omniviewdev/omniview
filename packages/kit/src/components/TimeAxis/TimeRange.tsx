import { useMemo, useState, type KeyboardEvent } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { ChangeDensity } from './ChangeDensity';
import { CoverageTrack } from './CoverageTrack';
import { valueText, windowLabel, windowWords } from './describe';
import { zoneNameAt } from './format';
import { clamp, instantOf, max, min, parseInstant, roundTo } from './instant';
import type { TimeInstant, TimeSpan } from './instant';
import { buildDataModel, type DataModel } from './model';
import { moveOfKey, settle, targetOf, type MoveContext } from './motion';
import { usePointerDrag } from './pointer';
import { instantAt, pointerQuantum, xOf, type TimeScale } from './scale';
import { GEOMETRY } from './stripContext';
import type { TimeAxisProps } from './TimeAxis';
import styles from './TimeAxis.module.css';
import {
  TimeFrame,
  useElementWidth,
  useFrameIds,
  type FrameIds,
  type WidthObserver,
} from './TimeFrame';
import { TimeStrip } from './TimeStrip';
import { TimeTicks } from './TimeTicks';
import type { TimeSize } from './types';
import { useScrub, type Positions } from './useScrub';
import { useShared } from './useShared';
import { WindowHandles, type WindowEnd, type WindowEndName } from './WindowHandles';
import { WORDS } from './words';

export type TimeRangeProps = Omit<
  TimeAxisProps,
  'value' | 'compareWith' | 'onCommit' | 'onPreview' | 'followLive' | 'liveDetail'
> & {
  /** The chosen window: from the first grip to the second. Instants are decimal microseconds since the Unix epoch, as text. */
  readonly window: TimeSpan;
  /**
   * The window to read. Called on release of the pointer, and after a short idle (300 ms) while a grip or the window is held or between key presses;
   * never on every movement. Set `window` to it at once.
   */
  readonly onWindowCommit: (window: TimeSpan) => void;
  /** While the window is moved and not yet read: the window shown; `undefined` when the preview ended without a read. The caller must not read here. */
  readonly onWindowPreview?: ((window: TimeSpan | undefined) => void) | undefined;
  /** The bold word of the readout. `Window` when left out: `Whole life` and the like are the caller's. */
  readonly title?: string | undefined;
};

const ENDS: readonly WindowEndName[] = ['from', 'to'];

/**
 * A window of time on a bounded range, brushed on the same strip as `TimeAxis` and with the same coverage, change bars, ticks, readout, zone
 * toggle and range presets. It has two grips, each its own Tab stop, and a press between them takes the whole window. Time outside the window
 * is dimmed. The keys are the axis's (arrows, Page, Home and End move the focused grip), and Alt with Up widens the window by one step each
 * side while Alt with Down narrows it; a window is never narrower than one step. It is read on release of the pointer and after a short idle,
 * never on every movement. Instants are decimal microseconds since the Unix epoch, as text, and the part never reads a clock. Props are
 * closed: no `className`, no `style`; `data-*` passes through.
 */
export function TimeRange(props: TimeRangeProps) {
  const {
    label,
    range,
    bands,
    density,
    bucketMinutes,
    size = 'standard',
    collapsed = false,
    onCollapsedChange,
    ...rest
  } = props;
  const { from, to } = range;
  const data = useMemo(
    () => buildDataModel({ range: { from, to }, bands, density, bucketMinutes }),
    [from, to, bands, density, bucketMinutes],
  );
  const ids = useFrameIds();
  const [rootRef, width] = useElementWidth();
  if (data === undefined) {
    return (
      <TimeFrame
        part="time-range"
        label={label}
        size={size}
        narrow={false}
        state="unavailable"
        rootRef={rootRef}
        ids={ids}
        collapsed={collapsed}
        onCollapsedChange={onCollapsedChange}
        start={null}
        readout={{ title: WORDS.unavailable, detail: '', busy: false }}
        end={null}
        details={undefined}
        strip={null}
        list={null}
        description=""
        announcement=""
        rest={dataAttributes(rest)}
      />
    );
  }

  return (
    <ReadyRange
      props={props}
      data={data}
      ids={ids}
      rootRef={rootRef}
      width={width}
      size={size}
      collapsed={collapsed}
    />
  );
}

type ReadyProps = {
  readonly props: TimeRangeProps;
  readonly data: DataModel;
  readonly ids: FrameIds;
  readonly rootRef: WidthObserver;
  readonly width: number;
  readonly size: TimeSize;
  readonly collapsed: boolean;
};

function ReadyRange({ props, data, ids, rootRef, width, size, collapsed }: ReadyProps) {
  const {
    label,
    range,
    bands,
    density,
    bucketMinutes,
    now,
    zone,
    timeZone,
    busy,
    loading,
    onCollapsedChange,
    restIn,
    changeAt,
    title,
    window: given,
    ...rest
  } = props;
  const shared = useShared({
    props,
    data,
    ids,
    width,
    size,
    zoneFor: given.from,
    summaryPrefix: '',
  });
  const { text, highest, coverageOf, off, narrow } = shared;

  const place = (at: TimeInstant) => clamp(parseInstant(at) ?? highest, data.from, highest);
  const placedFrom = place(given.from);
  const placedTo = place(given.to);
  const committed: Positions<WindowEndName> = {
    from: min(placedFrom, placedTo),
    to: max(placedFrom, placedTo),
  };

  const changeLookup = useMemo<MoveContext['changeAt']>(
    () =>
      changeAt === undefined
        ? undefined
        : (from, direction) => {
            const found = changeAt(instantOf(from), direction);
            return found === undefined ? undefined : parseInstant(found);
          },
    [changeAt],
  );
  const context = useMemo<MoveContext>(
    () => ({
      lowest: data.from,
      highest,
      step: data.step,
      start: data.start,
      bands: data.bands,
      allowGaps: restIn?.gaps !== false,
      allowBeforeStart: restIn?.beforeStart !== false,
      changeAt: changeLookup,
    }),
    [data, highest, restIn?.gaps, restIn?.beforeStart, changeLookup],
  );

  const scrub = useScrub<WindowEndName>({
    committed,
    onPreview: (positions) => {
      props.onWindowPreview?.(
        positions === undefined
          ? undefined
          : { from: instantOf(positions.from), to: instantOf(positions.to) },
      );
    },
    onCommit: (positions) => {
      props.onWindowCommit({ from: instantOf(positions.from), to: instantOf(positions.to) });
    },
  });
  const shown = scrub.shown;
  const previewing = shown.from !== committed.from || shown.to !== committed.to;

  /** Where a grip may go: not past the other grip by less than one step, not into a place the caller forbade. `undefined` when there is no such place. */
  const constrain = (
    end: WindowEndName,
    target: bigint,
    direction: -1 | 0 | 1,
    at: Positions<WindowEndName>,
  ): bigint | undefined => {
    const ordered =
      end === 'from' ? min(target, at.to - data.step) : max(target, at.from + data.step);
    const placed = settle(ordered, direction, context);
    if (placed === undefined) {
      return undefined;
    }

    return end === 'from'
      ? placed <= at.to - data.step
        ? placed
        : undefined
      : placed >= at.from + data.step
        ? placed
        : undefined;
  };

  const moveGrip = (end: WindowEndName, px: number, wide: number) => {
    const live: TimeScale = { from: data.from, to: data.to, width: wide };
    const at = scrub.read();
    const next = constrain(end, roundTo(instantAt(live, px), pointerQuantum(live)), 0, at);
    if (next !== undefined && next !== at[end]) {
      scrub.preview({ [end]: next }, 'pointer');
    }
  };

  const geometry = GEOMETRY[size] ?? GEOMETRY.standard;
  const pointer = usePointerDrag({
    disabled: off,
    begin: ({ x, y, width: across, target, element }) => {
      if (y < geometry.lineTop || y > geometry.bottom + 8) {
        return undefined;
      }

      const scale: TimeScale = { from: data.from, to: data.to, width: across };
      const at = scrub.read();
      const left = xOf(scale, at.from);
      const right = xOf(scale, at.to);
      const grabbed = target?.closest('[data-ov-end]')?.getAttribute('data-ov-end');
      const focus = (end: WindowEndName) => {
        element
          .querySelector<HTMLElement>(`[role="slider"][data-ov-end="${end}"]`)
          ?.focus({ preventScroll: true });
      };

      scrub.hold();
      if (grabbed === 'from' || grabbed === 'to') {
        const offset = (grabbed === 'from' ? left : right) - x;
        focus(grabbed);
        return (px, wide) => {
          moveGrip(grabbed, px + offset, wide);
        };
      }

      if (x > left && x < right) {
        // A press between the grips takes the whole window, and keeps its length.
        const startFrom = at.from;
        const startTo = at.to;
        const startPoint = instantAt(scale, x);
        focus('from');
        return (px, wide) => {
          const live: TimeScale = { from: data.from, to: data.to, width: wide };
          const length = startTo - startFrom;
          const from = max(
            data.from,
            min(startFrom + (instantAt(live, px) - startPoint), highest - length),
          );
          const first = settle(roundTo(from, pointerQuantum(live)), 0, context);
          const last = settle(roundTo(from, pointerQuantum(live)) + length, 0, context);
          const now = scrub.read();
          if (
            first !== undefined &&
            last !== undefined &&
            last - first >= data.step &&
            (first !== now.from || last !== now.to)
          ) {
            scrub.preview({ from: first, to: last }, 'pointer');
          }
        };
      }

      // A press outside the window brings the nearer grip to the pointer.
      const end: WindowEndName = Math.abs(left - x) <= Math.abs(right - x) ? 'from' : 'to';
      focus(end);
      return (px, wide) => {
        moveGrip(end, px, wide);
      };
    },
    end: () => {
      scrub.commit();
    },
    cancel: () => {
      scrub.cancel();
    },
  });

  const onKeyDown = (end: WindowEndName, event: KeyboardEvent<HTMLElement>) => {
    if (off) {
      return;
    }

    if (event.key === 'Escape') {
      if (scrub.previewing()) {
        event.preventDefault();
        event.stopPropagation();
        pointer.abort();
        scrub.cancel();
      }

      return;
    }

    if (event.key === 'Enter') {
      if (scrub.previewing()) {
        event.preventDefault();
        scrub.commit();
      }

      return;
    }

    if (
      event.altKey &&
      !event.ctrlKey &&
      !event.metaKey &&
      (event.key === 'ArrowUp' || event.key === 'ArrowDown')
    ) {
      // Alt with Up widens the window by one step each side; with Down it narrows it.
      event.preventDefault();
      const at = scrub.read();
      const by = event.key === 'ArrowUp' ? data.step : -data.step;
      const from = max(data.from, at.from - by);
      const to = min(highest, at.to + by);
      if (to - from >= data.step && (from !== at.from || to !== at.to)) {
        scrub.preview({ from, to }, 'key');
      }

      return;
    }

    const move = moveOfKey(event);
    if (move === undefined) {
      return;
    }

    event.preventDefault();
    const at = scrub.read();
    const target = targetOf(move, at[end], context);
    if (target === undefined || target === at[end]) {
      return;
    }

    const next = constrain(end, target, target < at[end] ? -1 : 1, at);
    if (next !== undefined && next !== at[end]) {
      scrub.preview({ [end]: next }, 'key');
    }
  };

  // The readout: the window in words, then the zone; while it is moved, what is shown and what will be read.
  const wordsOf = (from: bigint, to: bigint) => windowWords(text, from, to);
  const zoneLabel = zoneNameAt(committed.from, shared.zoneName);
  const readDetail = scrub.via === 'pointer' ? WORDS.releaseToRead : WORDS.enterToRead;
  const detail =
    props.disabled !== undefined
      ? ''
      : loading === true
        ? WORDS.readingCoverage
        : previewing
          ? `${wordsOf(shown.from, shown.to)} \u00b7 ${readDetail}`
          : `${wordsOf(committed.from, committed.to)} \u00b7 ${zoneLabel}`;
  const readoutView = {
    title: title ?? WORDS.window,
    detail,
    busy: busy === true && !off && !previewing,
  };

  const lastIndex = Number((highest - data.from) / data.step);
  const handles: readonly WindowEnd[] = ENDS.map((end) => ({
    end,
    name: end === 'from' ? WORDS.windowStart : WORDS.windowEnd,
    shown: shown[end],
    valueText: valueText(text, shown[end], coverageOf(shown[end]), false),
    index: Number((shown[end] - data.from) / data.step),
    lastIndex,
  }));

  // The live region speaks the window after a commit, whoever made it, and nothing while it is moved.
  const heldKey = `${given.from}|${given.to}`;
  const [seenKey, setSeenKey] = useState(heldKey);
  const [said, setSaid] = useState('');
  if (seenKey !== heldKey) {
    setSeenKey(heldKey);
    setSaid(`Window ${windowLabel(text, committed.from, committed.to)}.`);
  }

  const stripNode = off ? (
    <div className={styles.off} data-ov-part="off" />
  ) : (
    <div
      className={styles.scrub}
      data-ov-part="scrub"
      data-ov-holding={scrub.holding ? 'true' : undefined}
      onPointerDown={pointer.handlers.onPointerDown}
      onPointerMove={pointer.handlers.onPointerMove}
      onPointerUp={pointer.handlers.onPointerUp}
      onPointerCancel={pointer.handlers.onPointerCancel}
      onLostPointerCapture={pointer.handlers.onLostPointerCapture}
    >
      <TimeStrip
        range={range}
        size={size}
        now={now}
        overlay={
          <WindowHandles
            ends={handles}
            labelText={windowLabel(text, shown.from, shown.to)}
            note={
              previewing
                ? scrub.via === 'pointer'
                  ? WORDS.releaseToRead
                  : WORDS.enterToRead
                : undefined
            }
            previewing={previewing}
            describedBy={ids.description}
            onKeyDown={onKeyDown}
          />
        }
      >
        <CoverageTrack bands={bands} zone={zone} timeZone={timeZone} loading={loading} />
        {density === undefined || bands === undefined || loading === true ? null : (
          <ChangeDensity buckets={density} bucketMinutes={bucketMinutes} />
        )}
        <TimeTicks zone={zone} timeZone={timeZone} />
      </TimeStrip>
    </div>
  );

  return (
    <TimeFrame
      part="time-range"
      label={label}
      size={size}
      narrow={narrow}
      state={shared.state}
      rootRef={rootRef}
      ids={ids}
      collapsed={collapsed}
      onCollapsedChange={onCollapsedChange}
      start={null}
      readout={readoutView}
      end={shared.end(null)}
      details={shared.details}
      strip={stripNode}
      list={shared.list}
      description={`Window ${windowLabel(text, committed.from, committed.to)}. ${shared.description}`}
      announcement={said}
      rest={dataAttributes(rest)}
    />
  );
}
