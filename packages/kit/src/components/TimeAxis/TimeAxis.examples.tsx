import { TimeAxis, type TimeAxisProps, type TimeInstant, type TimeZoneMode } from '@omniviewdev/kit';
import { useState } from 'react';
import { ALL, BANDS, NOW_INSTANT, PARTLY_BANDS, ZONE, changeAt, denseScenario, densityOf, local, presetOf } from './scenario';
import styles from './TimeAxis.examples.module.css';

type Wired = {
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
function WiredAxis({ start, compareStart, preset: first = 'all', zone: firstZone = 'local', collapsible, narrow, set }: Wired) {
  const [value, setValue] = useState(start);
  const [compareWith, setCompareWith] = useState(compareStart);
  const [zone, setZone] = useState<TimeZoneMode>(firstZone);
  const [preset, setPreset] = useState(first);
  const [collapsed, setCollapsed] = useState(true);
  const shown = presetOf(preset);
  const over = <K extends keyof TimeAxisProps>(key: K, fallback: TimeAxisProps[K]): TimeAxisProps[K] => (set !== undefined && key in set ? (set[key] as TimeAxisProps[K]) : fallback);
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
        note={over('note', undefined)}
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

/** The handle sits on now and moves with it. The graph and the lists update as changes arrive; Follow live is pressed, and a click lets go. */
export const FollowingNow = () => <WiredAxis start="live" set={{ note: 'updated 3 s ago' }} />;

/** A past instant, committed. Drag the handle, press on the track, or use the keys: it is read when the pointer is released and after a short rest, never on every movement. */
export const PastInstant = () => <WiredAxis start={local(12, 2, 14, 20, 7)} />;

/** A read for the chosen time is in flight. The handle stays where it was dropped and the readout says it is reading; a later choice replaces the read. */
export const Reading = () => <WiredAxis start={local(12, 3, 16, 5, 30)} set={{ busy: true }} />;

/** A comparison: A and B are two handles, and the time between them is tinted and counted (how long, how many gaps). */
export const Compare = () => <WiredAxis start={local(12, 2, 14, 20, 7)} compareStart={NOW_INSTANT} />;

/** A time inside a gap is a real place to stand: the readout says it was not observed and when it was last known, and the commit reports the same. */
export const HandleInGap = () => <WiredAxis start={local(12, 2, 22, 30)} />;

/** The handle may go before history starts. The hatched part says nothing is known there, and the way back is one click. */
export const BeforeHistoryStarts = () => <WiredAxis start={local(11, 21, 14)} />;

/** Some of what could change was not watched for a stretch of the fortnight: that stretch is hatched over the observed fill and the readout says so. */
export const PartlyObserved = () => <WiredAxis start={local(12, 3, 12)} set={{ bands: PARTLY_BANDS }} />;

/** Which times were observed could not be read. The strip is not drawn as fully observed, the handle still works, and every answer says its coverage is unknown. */
export const CoverageUnknown = () => <WiredAxis start={local(12, 2, 14, 20, 7)} set={{ bands: undefined, density: undefined, onRetry: () => undefined }} />;

/** The coverage and the density are being read. The strip says so; the handle still works. */
export const Loading = () => <WiredAxis start="live" set={{ loading: true, bands: undefined, density: undefined }} />;

/** History is off. No handle to move and no bars to read: the one control is the one that turns it on. */
export const HistoryIsOff = () => <WiredAxis start="live" set={{ disabled: { reason: 'History is off for this connection', action: { label: 'Turn on history', onPress: () => undefined } } }} />;

/** One controls row and a short strip, for a tab: no key and no zone on the row, both behind the key button. */
export const Compact = () => <WiredAxis start="live" set={{ size: 'compact', note: 'updated 3 s ago' }} />;

/** Under 480 px the presets become a select and the key a button; the strip never drops below 240 px. */
export const Narrow = () => <WiredAxis start={local(12, 2, 14, 20, 7)} narrow />;

/** The range is the last 24 hours. The range changes how much is drawn; it never moves the chosen time. */
export const ZoomedIn = () => <WiredAxis start={local(12, 7, 6, 40)} preset="24h" />;

/** A chosen time outside the range shown is kept at the edge of the strip and the readout says so. */
export const OutsideTheRange = () => <WiredAxis start={local(12, 2, 14, 20, 7)} preset="24h" />;

/** The caller decided that a handle may not rest in a gap or before history starts: it goes to the nearest edge that is allowed. */
export const NotInGap = () => <WiredAxis start={local(12, 2, 10)} set={{ restIn: { gaps: false, beforeStart: false } }} />;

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
