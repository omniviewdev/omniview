import { TimeRange, type TimeRangeProps, type TimeSpan, type TimeZoneMode } from '@omniviewdev/kit';
import { useState } from 'react';
import { BANDS, NOW_INSTANT, ZONE, changeAt, densityOf, local, presetOf } from './scenario';
import styles from './TimeAxis.examples.module.css';

type Wired = {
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
function WiredRange({ window: start, preset: first = 'all', controls = true, narrow, range, set }: Wired) {
  const [chosen, setChosen] = useState(start);
  const [zone, setZone] = useState<TimeZoneMode>('local');
  const [preset, setPreset] = useState(first);
  const shown = presetOf(preset);
  const drawn = range ?? shown.range;
  const over = <K extends keyof TimeRangeProps>(key: K, fallback: TimeRangeProps[K]): TimeRangeProps[K] => (set !== undefined && key in set ? (set[key] as TimeRangeProps[K]) : fallback);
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
        note={over('note', undefined)}
        changeAt={changeAt}
        rangePreset={controls ? preset : undefined}
        onZoneChange={controls ? setZone : undefined}
        onRangeChange={controls ? setPreset : undefined}
        onWindowCommit={setChosen}
      />
    </div>
  );
}

/** A day brushed on the week. Two grips and a brush: time outside it is dimmed, and the brush can be dragged as a whole. */
export const OneDay = () => <WiredRange window={{ from: local(12, 4), to: local(12, 5) }} preset="7d" set={{ note: '11 changes on the graph' }} />;

/** The whole life of a resource on a compact strip with no controls: the grips start at the ends and narrow the window from there. */
export const WholeLife = () => (
  <WiredRange window={{ from: local(12, 4, 14, 19), to: NOW_INSTANT }} range={{ from: local(12, 4, 14, 19), to: NOW_INSTANT }} controls={false} set={{ size: 'compact', title: 'Whole life' }} />
);

/** A read for the window is in flight: the readout says so. */
export const Reading = () => <WiredRange window={{ from: local(12, 1), to: local(12, 3) }} set={{ busy: true }} />;

/** Under 480 px the presets become a select and the key a button. */
export const Narrow = () => <WiredRange window={{ from: local(12, 4), to: local(12, 5) }} preset="7d" narrow />;
