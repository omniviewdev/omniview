import {
  ChangeDensity,
  ChangeStepper,
  CoverageLegend,
  CoverageTrack,
  FollowLive,
  HandleLabel,
  RangePresets,
  TimeAxis,
  TimeRange,
  TimeStrip,
  TimeTicks,
  ZoneToggle,
  type TimeAxisProps,
  type TimeInstant,
  type TimeRangeProps,
  type TimeSpan,
  type TimeZoneMode,
} from '@omniviewdev/kit';
import { useState } from 'react';
import {
  ALL,
  BANDS,
  NOW_INSTANT,
  PARTLY_BANDS,
  ZONE,
  changeAt,
  denseScenario,
  densityOf,
  local,
  presetOf,
} from './scenario';
import styles from './TimeAxis.examples.module.css';

type WiredAxisProps = {
  /** Where the chosen time starts: a time, or `live`. */
  readonly start: TimeInstant | 'live';
  readonly compareStart?: TimeInstant | 'live' | undefined;
  readonly preset?: string | undefined;
  readonly zone?: TimeZoneMode | undefined;
  /** The caller can hide the strip: it starts hidden. */
  readonly collapsible?: boolean | undefined;
  /** Draw it in a box 360 px wide. */
  readonly narrow?: boolean | undefined;
  /** Properties the example sets itself, over the wiring. */
  readonly set?: Partial<TimeAxisProps> | undefined;
};

/**
 * A strip wired the way a page wires it: the chosen time, the comparison, the zone and the preset are state, a commit sets the time at once,
 * and the preset decides the range, the bucket and the bars. The data is a made-up fortnight (a gap or two, a burst of changes on Dec 4).
 */
function WiredAxis({
  start,
  compareStart,
  preset: first = 'all',
  zone: firstZone = 'local',
  collapsible,
  narrow,
  set,
}: WiredAxisProps) {
  const [value, setValue] = useState(start);
  const [compareWith, setCompareWith] = useState(compareStart);
  const [zone, setZone] = useState<TimeZoneMode>(firstZone);
  const [preset, setPreset] = useState(first);
  const [collapsed, setCollapsed] = useState(true);
  const shown = presetOf(preset);
  const over = <K extends keyof TimeAxisProps>(
    key: K,
    fallback: TimeAxisProps[K],
  ): TimeAxisProps[K] =>
    set !== undefined && key in set ? (set[key] as TimeAxisProps[K]) : fallback;
  return (
    <div className={narrow === true ? styles.narrow : styles.stage}>
      <TimeAxis
        label="Time axis"
        range={shown.range}
        bands={over('bands', BANDS)}
        density={over('density', densityOf(shown.range, shown.bucketMinutes))}
        bucketMinutes={shown.bucketMinutes}
        value={value}
        compareWith={compareWith}
        now={NOW_INSTANT}
        zone={zone}
        timeZone={ZONE}
        size={over('size', undefined)}
        busy={over('busy', undefined)}
        loading={over('loading', undefined)}
        disabled={over('disabled', undefined)}
        collapsed={collapsible === true ? collapsed : undefined}
        onCollapsedChange={collapsible === true ? setCollapsed : undefined}
        restIn={over('restIn', undefined)}
        liveDetail={over('liveDetail', undefined)}
        changeAt={changeAt}
        followLive={over('followLive', undefined)}
        rangePreset={preset}
        onRetry={over('onRetry', undefined)}
        onZoneChange={setZone}
        onRangeChange={setPreset}
        onCommit={(end, at) => {
          if (end === 'value') {
            setValue(at);
          } else {
            setCompareWith(at);
          }
        }}
      />
    </div>
  );
}

/** The handle sits on now and moves with it. The readout is the pulsing dot and the word Live; the dot's tip says the moment what is shown is as of. Follow live is pressed, and a click lets go. */
export const FollowingNow = () => (
  <WiredAxis start="live" set={{ liveDetail: 'Updated Dec 4, 14:20:07.' }} />
);

/** A past instant, committed. Drag the handle, press on the track, or use the keys: it is read when the pointer is released and after a short rest, never on every movement. */
export const PastInstant = () => <WiredAxis start={local(12, 2, 14, 20, 7)} />;

/** A read for the chosen time is in flight. The handle stays where it was dropped and the readout says it is reading; a later choice replaces the read. */
export const Reading = () => <WiredAxis start={local(12, 3, 16, 5, 30)} set={{ busy: true }} />;

/** A comparison: A and B are two handles, and the time between them is tinted and counted (how long, how many gaps). */
export const Compare = () => (
  <WiredAxis start={local(12, 2, 14, 20, 7)} compareStart={NOW_INSTANT} />
);

/** A time inside a gap is a real place to stand: the readout says it was not observed and when it was last known, and the commit reports the same. */
export const HandleInGap = () => <WiredAxis start={local(12, 2, 22, 30)} />;

/** The handle may go before history starts. The hatched part says nothing is known there, and the way back is one click. */
export const BeforeHistoryStarts = () => <WiredAxis start={local(11, 21, 14)} />;

/** Some of what could change was not watched for a stretch of the fortnight: that stretch is hatched over the observed fill and the readout says so. */
export const PartlyObserved = () => (
  <WiredAxis start={local(12, 3, 12)} set={{ bands: PARTLY_BANDS }} />
);

/** Which times were observed could not be read. The strip is not drawn as fully observed, the handle still works, and every answer says its coverage is unknown. */
export const CoverageUnknown = () => (
  <WiredAxis
    start={local(12, 2, 14, 20, 7)}
    set={{ bands: undefined, density: undefined, onRetry: () => undefined }}
  />
);

/** The coverage and the density are being read. The strip says so; the handle still works. */
export const Loading = () => (
  <WiredAxis start="live" set={{ loading: true, bands: undefined, density: undefined }} />
);

/** History is off. No handle to move and no bars to read: the one control is the one that turns it on. */
export const HistoryIsOff = () => (
  <WiredAxis
    start="live"
    set={{
      disabled: {
        reason: 'History is off for this connection',
        action: { label: 'Turn on history', onPress: () => undefined },
      },
    }}
  />
);

/** One controls row and a short strip, for a tab: no key and no zone on the row, both behind the key button. */
export const Compact = () => (
  <WiredAxis start="live" set={{ size: 'compact', liveDetail: 'Updated Dec 4, 14:20:07.' }} />
);

/** Under 480 px the presets become a select and the key a button; the strip never drops below 240 px. */
export const Narrow = () => <WiredAxis start={local(12, 2, 14, 20, 7)} narrow />;

/** The range is the last 24 hours. The range changes how much is drawn; it never moves the chosen time. */
export const ZoomedIn = () => <WiredAxis start={local(12, 7, 6, 40)} preset="24h" />;

/** A chosen time outside the range shown is kept at the edge of the strip and the readout says so. */
export const OutsideTheRange = () => <WiredAxis start={local(12, 2, 14, 20, 7)} preset="24h" />;

/** The caller decided that a handle may not rest in a gap or before history starts: it goes to the nearest edge that is allowed. */
export const NotInGap = () => (
  <WiredAxis start={local(12, 2, 10)} set={{ restIn: { gaps: false, beforeStart: false } }} />
);

/** The caller hides the strip: only the current time is left, and the button shows the strip again. */
export const Collapsible = () => <WiredAxis start={local(12, 2, 14, 20, 7)} collapsible />;

/** A strip in UTC, the zone named in the toggle and the readout. */
export const InUtc = () => <WiredAxis start={local(12, 2, 14, 20, 7)} zone="utc" />;

/** The stress: some 4,900 buckets over 17 days and some 450 stretches of coverage. It draws as two paths and a few hundred rects and follows a drag at once. */
export const Dense = () => {
  const dense = denseScenario();
  const [value, setValue] = useState<TimeInstant | 'live'>(local(12, 2, 14, 20, 7));
  const [zone, setZone] = useState<TimeZoneMode>('local');
  return (
    <div className={styles.stage}>
      <TimeAxis
        label="Time axis"
        range={ALL}
        bands={dense.bands}
        density={dense.density}
        bucketMinutes={dense.bucketMinutes}
        value={value}
        now={NOW_INSTANT}
        zone={zone}
        timeZone={ZONE}
        changeAt={changeAt}
        onZoneChange={setZone}
        onCommit={(_end, at) => {
          setValue(at);
        }}
      />
    </div>
  );
};

type WiredRangeProps = {
  readonly window: TimeSpan;
  readonly preset?: string | undefined;
  /** Show the presets and the zone toggle. */
  readonly controls?: boolean | undefined;
  readonly narrow?: boolean | undefined;
  /** The part of the range to draw: the whole fortnight when left out. */
  readonly range?: TimeSpan | undefined;
  readonly set?: Partial<TimeRangeProps> | undefined;
};

/** A window wired the way a page wires it: the window, the zone and the preset are state, and a commit sets the window at once. */
function WiredRange({
  window: start,
  preset: first = 'all',
  controls = true,
  narrow,
  range,
  set,
}: WiredRangeProps) {
  const [chosen, setChosen] = useState(start);
  const [zone, setZone] = useState<TimeZoneMode>('local');
  const [preset, setPreset] = useState(first);
  const shown = presetOf(preset);
  const drawn = range ?? shown.range;
  const over = <K extends keyof TimeRangeProps>(
    key: K,
    fallback: TimeRangeProps[K],
  ): TimeRangeProps[K] =>
    set !== undefined && key in set ? (set[key] as TimeRangeProps[K]) : fallback;
  return (
    <div className={narrow === true ? styles.narrow : styles.stage}>
      <TimeRange
        label="History range"
        range={drawn}
        bands={BANDS}
        density={densityOf(drawn, shown.bucketMinutes)}
        bucketMinutes={shown.bucketMinutes}
        window={chosen}
        now={NOW_INSTANT}
        zone={zone}
        timeZone={ZONE}
        size={over('size', undefined)}
        busy={over('busy', undefined)}
        title={over('title', undefined)}
        changeAt={changeAt}
        rangePreset={controls ? preset : undefined}
        onZoneChange={controls ? setZone : undefined}
        onRangeChange={controls ? setPreset : undefined}
        onWindowCommit={setChosen}
      />
    </div>
  );
}

/** TimeRange: a day brushed on the week. Two grips and a brush: time outside it is dimmed, and the brush can be dragged as a whole. */
export const TimeRangeOneDay = () => (
  <WiredRange window={{ from: local(12, 4), to: local(12, 5) }} preset="7d" />
);

/** TimeRange: the whole life of a resource on a compact strip with no controls. The grips start at the ends and narrow the window from there. */
export const TimeRangeWholeLife = () => (
  <WiredRange
    window={{ from: local(12, 4, 14, 19), to: NOW_INSTANT }}
    range={{ from: local(12, 4, 14, 19), to: NOW_INSTANT }}
    controls={false}
    set={{ size: 'compact', title: 'Whole life' }}
  />
);

/** TimeRange: a read for the window is in flight, and the readout says so. */
export const TimeRangeReading = () => (
  <WiredRange window={{ from: local(12, 1), to: local(12, 3) }} set={{ busy: true }} />
);

/** TimeRange: under 480 px the presets become a select and the key a button. */
export const TimeRangeNarrow = () => (
  <WiredRange window={{ from: local(12, 4), to: local(12, 5) }} preset="7d" narrow />
);

/**
 * TimeStrip: the surface the time parts draw on. A strip of a range carries layers, which share its scale. This one has all three, the coverage
 * band, the change bars and the ticks, with a label so that it is a picture for a screen reader.
 */
export const TimeStripAllLayers = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage and changes, Nov 20 to Dec 7">
      <CoverageTrack bands={BANDS} timeZone={ZONE} />
      <ChangeDensity buckets={densityOf(ALL, 240)} bucketMinutes={240} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** TimeStrip: the strip is not only for a time to choose. With only the bars and the ticks it is a picture of when things happened. */
export const TimeStripActivityOnly = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} size="compact" label="Activity, Nov 20 to Dec 7">
      <ChangeDensity buckets={densityOf(ALL, 240)} bucketMinutes={240} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** CoverageTrack: observed is solid, a gap is a dashed outline, the time before history starts is hatched, and where it ends a dashed line crosses the strip. Rest the pointer on a band for its tip. */
export const CoverageTrackBands = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage, Nov 20 to Dec 7">
      <CoverageTrack bands={BANDS} timeZone={ZONE} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** CoverageTrack: time observed in part is hatched over the observed fill. */
export const CoverageTrackPartlyObserved = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage, with a stretch observed in part">
      <CoverageTrack bands={PARTLY_BANDS} timeZone={ZONE} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** CoverageTrack: the coverage could not be read. The track says so and is not drawn as observed. */
export const CoverageTrackUnknown = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage could not be read">
      <CoverageTrack bands={undefined} />
    </TimeStrip>
  </div>
);

/** CoverageTrack: the coverage is being read. */
export const CoverageTrackLoading = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage is being read">
      <CoverageTrack bands={undefined} loading />
    </TimeStrip>
  </div>
);

/** ChangeDensity: one bar for each bucket of four hours; the height is the count. The hatched, hollow bars are changes found after a gap, which happened at a time that is unknown. */
export const ChangeDensityBars = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Changes, Nov 20 to Dec 7">
      <ChangeDensity buckets={densityOf(ALL, 240)} bucketMinutes={240} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** ChangeDensity: finer buckets are added up by the column they fall in once they are narrower than two pixels, so the drawing stays a few hundred bars. */
export const ChangeDensityFineBuckets = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Changes, in buckets of five minutes">
      <ChangeDensity buckets={densityOf(ALL, 5)} bucketMinutes={5} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** TimeTicks: a fortnight has one tick and one label for each day, with its weekday. The first of a month names the month, and weekends are set quieter. */
export const TimeTicksDays = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Days, Nov 20 to Dec 7">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** TimeTicks: a day has hours for labels, and the date stands where the day begins. */
export const TimeTicksHours = () => (
  <div className={styles.stage}>
    <TimeStrip range={presetOf('24h').range} now={NOW_INSTANT} label="Hours, the last day">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** TimeTicks: a year has months for labels, and the year stands where it begins. */
export const TimeTicksMonths = () => (
  <div className={styles.stage}>
    <TimeStrip range={{ from: local(1, 1), to: local(12, 31) }} label="Months of 2026">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** TimeTicks: the compact strip shortens its labels. */
export const TimeTicksCompactDays = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} size="compact" label="Days, compact">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** TimeTicks: the same days on the UTC clock. A day begins at UTC midnight. */
export const TimeTicksInUtc = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Days, UTC">
      <TimeTicks zone="utc" />
    </TimeStrip>
  </div>
);

/** HandleLabel: the time under a handle, in a pill. */
export const HandleLabelPlain = () => (
  <div className={styles.row}>
    <HandleLabel>Dec 2, 14:20:07</HandleLabel>
  </div>
);

/** HandleLabel: the two handles of a comparison, each with its letter and its colour. */
export const HandleLabelPair = () => (
  <div className={styles.row}>
    <HandleLabel marker="A" tone="a">
      Dec 2, 14:20:07
    </HandleLabel>
    <HandleLabel marker="B" tone="b">
      Now
    </HandleLabel>
  </div>
);

/** HandleLabel: while a handle is moved, a note says how to read what it shows. */
export const HandleLabelWithNote = () => (
  <div className={styles.row}>
    <HandleLabel note="release to read">Dec 3, 16:05:30</HandleLabel>
  </div>
);

/** RangePresets: the default presets, a row of joined buttons that is one Tab stop. The arrows choose. */
export const RangePresetsDefault = () => {
  const [value, setValue] = useState('all');
  return (
    <div className={styles.row}>
      <RangePresets value={value} onValueChange={setValue} />
    </div>
  );
};

/** RangePresets: for a place too narrow for the row, the same choice as a select. */
export const RangePresetsAsSelect = () => {
  const [value, setValue] = useState('7d');
  return (
    <div className={styles.row}>
      <RangePresets value={value} onValueChange={setValue} select />
    </div>
  );
};

/** RangePresets: the presets are the caller's, with any values and any words. */
export const RangePresetsYourOwn = () => {
  const [value, setValue] = useState('12h');
  return (
    <div className={styles.row}>
      <RangePresets
        label="Window shown"
        value={value}
        onValueChange={setValue}
        options={[
          { value: '1h', label: '1 h' },
          { value: '12h', label: '12 h' },
          { value: '30d', label: '30 d' },
        ]}
      />
    </div>
  );
};

/** ZoneToggle: local time or UTC. Each button names its zone, so the zone is never hidden behind a menu. */
export const ZoneToggleDefault = () => {
  const [zone, setZone] = useState<TimeZoneMode>('local');
  return (
    <div className={styles.row}>
      <ZoneToggle zone={zone} onZoneChange={setZone} localName="CST" />
    </div>
  );
};

/** ZoneToggle: in summer the local zone has another name. The caller says it, as it is at the time shown. */
export const ZoneToggleInSummer = () => {
  const [zone, setZone] = useState<TimeZoneMode>('utc');
  return (
    <div className={styles.row}>
      <ZoneToggle zone={zone} onZoneChange={setZone} localName="CDT" />
    </div>
  );
};

/** ChangeStepper: step to the change before and the change after the chosen time. */
export const ChangeStepperDefault = () => {
  const [at, setAt] = useState(3);
  return (
    <div className={styles.row}>
      <ChangeStepper
        onPrevious={() => {
          setAt(at - 1);
        }}
        onNext={() => {
          setAt(at + 1);
        }}
        previousDisabledReason={at <= 1 ? 'There is no earlier change.' : undefined}
        nextDisabledReason={at >= 5 ? 'There is no later change.' : undefined}
      />
      <span>{`Change ${at} of 5`}</span>
    </div>
  );
};

/** ChangeStepper: a button with nowhere to go stays in place, focusable, and says why. */
export const ChangeStepperNowhereToGo = () => (
  <div className={styles.row}>
    <ChangeStepper
      onPrevious={() => undefined}
      onNext={() => undefined}
      previousDisabledReason="There is no earlier change."
      nextDisabledReason="Following now: there is nothing later."
    />
  </div>
);

/** FollowLive: pressed, the view stays on now. A click lets go and stays where it is. */
export const FollowLiveToggle = () => {
  const [following, setFollowing] = useState(true);
  return (
    <div className={styles.row}>
      <FollowLive following={following} onFollowingChange={setFollowing} />
    </div>
  );
};

/** FollowLive: for a place with no room for the words, the glyph alone, with the same name. */
export const FollowLiveIconOnly = () => {
  const [following, setFollowing] = useState(false);
  return (
    <div className={styles.row}>
      <FollowLive following={following} onFollowingChange={setFollowing} iconOnly />
    </div>
  );
};

/** FollowLive: following is not available. The button stays in place and says why. */
export const FollowLiveUnavailable = () => (
  <div className={styles.row}>
    <FollowLive
      following={false}
      onFollowingChange={() => undefined}
      disabledReason="This connection is not open."
    />
  </div>
);

/** CoverageLegend: a swatch and a name for each pattern the strip uses, drawn with the strip's own fills and hatches. */
export const CoverageLegendKey = () => (
  <div className={styles.row}>
    <CoverageLegend />
  </div>
);

/** CoverageLegend: the key with the button that shows the same facts as a list, for a person who cannot use the strip. */
export const CoverageLegendWithList = () => {
  const [shown, setShown] = useState(false);
  return (
    <div className={styles.row}>
      <CoverageLegend
        onToggleList={() => {
          setShown(!shown);
        }}
        listShown={shown}
      />
    </div>
  );
};

/** CoverageLegend: name only what the strip shows. This key adds the hatch for time that was observed in part. */
export const CoverageLegendWithPartlyObserved = () => (
  <div className={styles.row}>
    <CoverageLegend
      entries={[
        'observed',
        'partial',
        'not-observed',
        'before-start',
        'changes',
        'undated-changes',
      ]}
    />
  </div>
);
