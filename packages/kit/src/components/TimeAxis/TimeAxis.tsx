import { useMemo, useState, type KeyboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { tip } from '../TooltipHost';
import { AxisHandles, type AxisEnd } from './AxisHandles';
import { ChangeDensity } from './ChangeDensity';
import { ChangeStepper } from './ChangeStepper';
import { CoverageTrack } from './CoverageTrack';
import {
  announcement,
  compareReadout,
  instantText,
  liveReadout,
  namedInstantText,
  pastReadout,
  valueText,
  type Readout,
} from './describe';
import { FollowLive } from './FollowLive';
import { clamp, instantOf, parseInstant, roundTo } from './instant';
import type { TimeInstant, TimeSpan } from './instant';
import { buildDataModel, type DataModel } from './model';
import { moveOfKey, settle, targetOf, type MoveContext } from './motion';
import { usePointerDrag } from './pointer';
import type { RangePresetOption } from './RangePresets';
import { instantAt, pointerQuantum, xOf, type TimeScale } from './scale';
import { GEOMETRY } from './stripContext';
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
import type { TimeBand, TimeBucket, TimeCoverage, TimeEnd, TimeRestRules, TimeSize } from './types';
import { useScrub, type Positions } from './useScrub';
import { useShared } from './useShared';
import { WORDS } from './words';
import type { TimeZoneMode } from './zone';

/** The strip is off: nothing to move and nothing to read, and the one thing a person can do is the action, if there is one. */
export type TimeDisabled = {
  /** Why the strip is off, in the caller's words: `History is off for this connection`. */
  readonly reason: string;
  /** The way to turn it on. Drawn as the one primary button of the row. */
  readonly action?: { readonly label: string; readonly onPress: () => void } | undefined;
};

export type TimeAxisProps = {
  /** Names the whole control for assistive technology: what it picks (`Time axis`, `History range`). */
  readonly label: string;
  /** The time the strip stands for. Instants are decimal microseconds since the Unix epoch, as text; see `TimeInstant`. */
  readonly range: TimeSpan;
  /** What was observed. `undefined` is "not known": the strip is drawn as a placeholder that says so and no answer claims coverage. */
  readonly bands?: readonly TimeBand[] | undefined;
  /** The change bars: how many changes fall in each bucket. */
  readonly density?: readonly TimeBucket[] | undefined;
  /** How long one density bucket is, in minutes. It is also what one arrow key moves (a step is one bucket). */
  readonly bucketMinutes?: number | undefined;
  /** The chosen time, or `live` while the view follows now. */
  readonly value: TimeInstant | 'live';
  /** Set: a comparison. The chosen time is A and this is B, two handles with the time between them tinted. */
  readonly compareWith?: TimeInstant | 'live' | undefined;
  /** The caller's clock. The part never reads one, so it behaves the same in a test and in the app. */
  readonly now: TimeInstant;
  /** Which wall clock the strip speaks. */
  readonly zone: TimeZoneMode;
  /** The IANA name of the zone `local` means (`America/Chicago`); the viewer's own when left out. */
  readonly timeZone?: string | undefined;
  readonly size?: TimeSize | undefined;
  /** A read for the chosen time is in flight: the readout says so. Set `value` in `onCommit` at once and set this while the read lasts. */
  readonly busy?: boolean | undefined;
  /** The coverage and the density are being read: the strip is a placeholder that says so. The handle still works. */
  readonly loading?: boolean | undefined;
  /** The strip is off. No handle, no bars; the readout gives the reason and the action turns it on. */
  readonly disabled?: TimeDisabled | undefined;
  /** Show only the readout (the current time) and the button that shows the strip again. */
  readonly collapsed?: boolean | undefined;
  /** Called with the state the person asked for when they press the show-and-hide button. Without it the button is not drawn: the caller owns hiding. */
  readonly onCollapsedChange?: ((collapsed: boolean) => void) | undefined;
  /** Where a handle may rest. Both places are allowed by default; the part reports where the handle is in `onCommit`. */
  readonly restIn?: TimeRestRules | undefined;
  /** One sentence for the tip of the live dot while following now: the moment what is shown is as of (`Updated Dec 4, 14:20:07.`). The readout draws the dot and the word and no sentence. */
  readonly liveDetail?: string | undefined;
  /** The exact instant of the change before or after an instant, from what the caller already holds. Without it there are no step-by-change buttons and no Alt+arrow jumps. */
  readonly changeAt?:
    | ((from: TimeInstant, direction: 'previous' | 'next') => TimeInstant | undefined)
    | undefined;
  /** Offer Follow live. On by default; turn it off where there is no live, such as the record of something that is gone. */
  readonly followLive?: boolean | undefined;
  /**
   * Draw the mark after the readout that says what is known about the chosen time when it is not the common case (not observed, partly observed, before the record begins, unknown). On by default; turn it off where the page already says it with its own mark beside the time, so
   * that it is said once. The handle's value for assistive technology says it either way. A comparison's mark (the gaps between its two times) is not this one and stays.
   */
  readonly coverageMark?: boolean | undefined;
  /** The value of the range preset in force. */
  readonly rangePreset?: string | undefined;
  /** The presets; `24 h`, `7 d` and `All` when left out. */
  readonly rangePresets?: readonly RangePresetOption[] | undefined;
  /** While a handle is moved and not yet read: its instant, which handle, and what is known there; `undefined` when the preview ended without a read. The caller must not read here. */
  readonly onPreview?:
    | ((at: TimeInstant | undefined, end: TimeEnd, where: TimeCoverage | undefined) => void)
    | undefined;
  /**
   * The time to read. Called on release of the pointer, and after a short idle (300 ms) while the pointer is held or between key presses; never on
   * every movement. `at` is `live` only from the Follow live button. `where` says what is known at `at`, so a caller can show the last known state for a gap.
   */
  readonly onCommit: (end: TimeEnd, at: TimeInstant | 'live', where: TimeCoverage) => void;
  readonly onZoneChange?: ((zone: TimeZoneMode) => void) | undefined;
  /** Called with the preset the person chose. Without it the presets are not drawn. */
  readonly onRangeChange?: ((preset: string) => void) | undefined;
  /** Called when the person asks to read the coverage again after it could not be read. */
  readonly onRetry?: (() => void) | undefined;
} & DataAttributes;

const ENDS_SINGLE: readonly TimeEnd[] = ['value'];
const ENDS_PAIR: readonly TimeEnd[] = ['value', 'compareWith'];

/**
 * One instant on a bounded range, chosen on a strip that always shows what was observed and where the changes are, so a time is never chosen
 * blind. The strip has a handle to drag or to move by keys, ticks that adapt to the range, a readout that says the time in words with its zone
 * and age, step buttons for the previous and next change, range presets, a time zone toggle and Follow live. With `compareWith` it has two
 * handles, A and B. A scrub is read on release of the pointer and after a short idle, while held or between key presses, never on every
 * movement, and Escape drops it. A time inside a gap, or before the record begins, is a real place to stand: the handle may rest there and the
 * part reports where it is. Every fact the strip draws is also text: a summary the handle is described by, a value in words, a live region after
 * a commit, and, on request, the coverage and the busiest times as a list. Instants are decimal microseconds since the Unix epoch, as text, and
 * the part never reads a clock. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Pickers
 * @icon calendar-clock
 */
export function TimeAxis(props: TimeAxisProps) {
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
        part="time-axis"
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
    <ReadyAxis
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
  readonly props: TimeAxisProps;
  readonly data: DataModel;
  readonly ids: FrameIds;
  readonly rootRef: WidthObserver;
  readonly width: number;
  readonly size: TimeSize;
  readonly collapsed: boolean;
};

function ReadyAxis({ props, data, ids, rootRef, width, size, collapsed }: ReadyProps) {
  const {
    label,
    range,
    bands,
    density,
    bucketMinutes,
    value,
    compareWith,
    now,
    zone,
    timeZone,
    busy,
    loading,
    onCollapsedChange,
    restIn,
    liveDetail,
    changeAt,
    followLive = true,
    coverageMark = true,
    ...rest
  } = props;
  const compare = compareWith !== undefined;
  const ends = compare ? ENDS_PAIR : ENDS_SINGLE;
  const shared = useShared({ props, data, ids, width, size, zoneFor: value, summaryPrefix: '' });
  const { text, highest, coverageOf, off, narrow } = shared;

  /** Where an end is drawn when the caller holds `given`, and whether that is outside the range shown. */
  const place = (
    given: TimeInstant | 'live',
  ): { readonly at: bigint; readonly outside: boolean } => {
    const parsed = given === 'live' ? undefined : parseInstant(given);
    return parsed === undefined
      ? { at: highest, outside: false }
      : { at: clamp(parsed, data.from, highest), outside: parsed < data.from || parsed > highest };
  };

  const first = place(value);
  const second = place(compareWith ?? 'live');
  const committed: Positions<TimeEnd> = { value: first.at, compareWith: second.at };
  const outside: Readonly<Record<TimeEnd, boolean>> = {
    value: first.outside,
    compareWith: second.outside,
  };
  const held: Readonly<Record<TimeEnd, TimeInstant | 'live' | undefined>> = { value, compareWith };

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

  const scrub = useScrub<TimeEnd>({
    committed,
    onPreview: (positions) => {
      if (props.onPreview === undefined) {
        return;
      }

      for (const end of ends) {
        const at = positions?.[end];
        if (positions === undefined || (at !== undefined && at !== committed[end])) {
          props.onPreview(
            at === undefined ? undefined : instantOf(at),
            end,
            at === undefined ? undefined : coverageOf(at),
          );
        }
      }
    },
    onCommit: (positions, changed) => {
      for (const end of changed) {
        props.onCommit(end, instantOf(positions[end]), coverageOf(positions[end]));
      }
    },
  });
  const shown = scrub.shown;
  const previewing = ends.some((end) => shown[end] !== committed[end]);

  const geometry = GEOMETRY[size] ?? GEOMETRY.standard;
  const nearest = (x: number, scale: TimeScale): TimeEnd => {
    const at = scrub.read();
    let best: TimeEnd = 'value';
    let distance = Number.POSITIVE_INFINITY;
    for (const end of ends) {
      const away = Math.abs(xOf(scale, at[end]) - x);
      if (away < distance) {
        best = end;
        distance = away;
      }
    }

    return best;
  };

  const pointer = usePointerDrag({
    disabled: off,
    begin: ({ x, y, width: across, target, element }) => {
      if (y < geometry.lineTop || y > geometry.bottom + 8) {
        return undefined;
      }

      const scale: TimeScale = { from: data.from, to: data.to, width: across };
      const grabbed = target?.closest('[data-ov-end]')?.getAttribute('data-ov-end');
      const end: TimeEnd =
        grabbed === 'value' || grabbed === 'compareWith' ? grabbed : nearest(x, scale);
      // A press on the thumb holds it where it is; a press on the track brings the handle to the pointer.
      const offset =
        grabbed === 'value' || grabbed === 'compareWith' ? xOf(scale, scrub.read()[end]) - x : 0;
      scrub.hold();
      element
        .querySelector<HTMLElement>(`[role="slider"][data-ov-end="${end}"]`)
        ?.focus({ preventScroll: true });
      return (px, wide) => {
        const live: TimeScale = { from: data.from, to: data.to, width: wide };
        const at = settle(roundTo(instantAt(live, px + offset), pointerQuantum(live)), 0, context);
        if (at !== undefined && at !== scrub.read()[end]) {
          scrub.preview({ [end]: at }, 'pointer');
        }
      };
    },
    end: () => {
      scrub.commit();
    },
    cancel: () => {
      scrub.cancel();
    },
  });

  const onKeyDown = (end: TimeEnd, event: KeyboardEvent<HTMLElement>) => {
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

    const move = moveOfKey(event);
    if (move === undefined) {
      return;
    }

    event.preventDefault();
    const current = scrub.read()[end];
    const target = targetOf(move, current, context);
    if (target !== undefined && target !== current) {
      scrub.preview({ [end]: target }, 'key');
    }
  };

  const followEnd: TimeEnd = compare ? 'compareWith' : 'value';
  const setFollowing = (next: boolean) => {
    pointer.abort();
    scrub.cancel();
    props.onCommit(followEnd, next ? 'live' : instantOf(highest), coverageOf(highest));
  };

  // The previous and next change from where the chosen time is. A press previews the change and reads it once it has settled, like a key.
  const liveNow = value === 'live';
  const previousChange = changeLookup?.(committed.value, 'previous');
  const nextChange = liveNow ? undefined : changeLookup?.(committed.value, 'next');
  const stepTo = (target: bigint | undefined) => {
    if (target !== undefined) {
      scrub.preview({ value: settle(target, 0, context) ?? target }, 'key');
    }
  };

  // The readout: what is chosen, then what is known about it. While a handle is moved it keeps saying what is shown.
  let readout: Readout;
  if (compare) {
    readout = compareReadout(text, data, shown.value, shown.compareWith);
  } else if (previewing) {
    readout = {
      title: liveNow ? WORDS.live : namedInstantText(text, first.at),
      detail: `${instantText(text, shown.value)} \u00b7 ${scrub.via === 'pointer' ? WORDS.releaseToRead : WORDS.enterToRead}`,
    };
  } else if (liveNow) {
    readout = liveReadout(liveDetail);
  } else {
    readout = pastReadout(text, first.at, coverageOf(first.at));
    if (!coverageMark) {
      readout = { ...readout, marks: [] };
    }

    if (first.outside) {
      readout = { ...readout, detail: `${readout.detail} \u00b7 ${WORDS.outsideShort}` };
    }
  }

  // Off, the strip says why in its tip and its name and the readout says nothing; while the coverage is read the readout says so in a word. The live dot pulses only while the axis follows now.
  const detail =
    props.disabled !== undefined ? '' : loading === true ? WORDS.readingCoverage : readout.detail;
  const readoutView = {
    title: readout.title,
    detail,
    busy: busy === true && !off && !previewing,
    live: readout.live === true && !off && loading !== true,
    liveDetail: readout.liveDetail,
    marks: off ? [] : readout.marks,
  };

  const lastIndex = Number((highest - data.from) / data.step);
  const labelOf = (instant: bigint, live: boolean) =>
    live
      ? `${WORDS.live} · ${WORDS.now.toLowerCase()}`
      : instant === highest
        ? WORDS.now
        : instantText(text, instant);
  const handles: readonly AxisEnd[] = ends.map((end) => {
    const at = shown[end];
    const atRest = at === committed[end];
    const isLive = held[end] === 'live';
    return {
      end,
      tone: compare ? (end === 'value' ? 'a' : 'b') : 'neutral',
      marker: compare ? (end === 'value' ? 'A' : 'B') : undefined,
      name: compare ? (end === 'value' ? WORDS.timeA : WORDS.timeB) : WORDS.time,
      shown: at,
      committed: committed[end],
      // The pill over a handle at rest says the time the readout says: it is drawn while the handle is moved (a preview to read) and in a comparison, whose readout says no time.
      labelled: compare || !atRest,
      labelText: labelOf(at, isLive && atRest),
      ghostText: labelOf(committed[end], isLive),
      note: atRest ? undefined : scrub.via === 'pointer' ? WORDS.releaseToRead : WORDS.enterToRead,
      valueText:
        isLive && atRest
          ? `${WORDS.now}. ${WORDS.followingNow}.`
          : valueText(text, at, coverageOf(at), atRest && outside[end]),
      index: Number((at - data.from) / data.step),
      lastIndex,
    };
  });

  // What the live region says after a commit. It is built from what the caller holds, so a change the caller makes itself is spoken too, and nothing is spoken while a handle is moved.
  const heldKey = `${value}|${compareWith ?? ''}`;
  const [seenKey, setSeenKey] = useState(heldKey);
  const [said, setSaid] = useState('');
  if (seenKey !== heldKey) {
    setSeenKey(heldKey);
    setSaid(
      compare
        ? `Comparing ${held.value === 'live' ? WORDS.now : instantText(text, first.at)} with ${held.compareWith === 'live' ? WORDS.now : instantText(text, second.at)}.`
        : liveNow
          ? `${WORDS.followingNow}.`
          : announcement(text, first.at, coverageOf(first.at)),
    );
  }

  const atBeforeStart =
    !compare && coverageOf(first.at).state === 'before-start' && data.start > data.from;
  const followNode = !followLive ? null : atBeforeStart ? (
    <Button
      size="compact"
      onClick={() => {
        stepTo(data.start);
      }}
    >
      {WORDS.goToStart}
    </Button>
  ) : (
    <FollowLive
      following={(compare ? compareWith : value) === 'live'}
      onFollowingChange={setFollowing}
      iconOnly={narrow}
    />
  );
  const stepperNode =
    changeLookup === undefined || off ? null : (
      <ChangeStepper
        onPrevious={() => {
          stepTo(previousChange);
        }}
        onNext={() => {
          stepTo(nextChange);
        }}
        previousDisabledReason={previousChange === undefined ? WORDS.noEarlierChange : undefined}
        nextDisabledReason={
          nextChange === undefined
            ? liveNow
              ? WORDS.followingNoLater
              : WORDS.noLaterChange
            : undefined
        }
      />
    );

  const stripNode = off ? (
    <div
      className={styles.off}
      data-ov-part="off"
      role="img"
      aria-label={props.disabled?.reason}
      {...dataAttributes(tip(props.disabled?.reason))}
    />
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
        overlay={<AxisHandles ends={handles} describedBy={ids.description} onKeyDown={onKeyDown} />}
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
      part="time-axis"
      label={label}
      size={size}
      narrow={narrow}
      state={shared.state}
      rootRef={rootRef}
      ids={ids}
      collapsed={collapsed}
      onCollapsedChange={onCollapsedChange}
      start={stepperNode}
      readout={readoutView}
      end={shared.end(followNode)}
      details={shared.details}
      strip={stripNode}
      list={shared.list}
      description={shared.description}
      announcement={said}
      rest={dataAttributes(rest)}
    />
  );
}
