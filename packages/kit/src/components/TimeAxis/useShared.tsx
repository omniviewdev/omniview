import { useMemo, useState, type ReactNode } from 'react';
import { Button } from '../Button';
import { CoverageLegend, type CoverageLegendEntry } from './CoverageLegend';
import { coverageAt } from './coverage';
import { busiestRows, coverageRows, summaryText, textContextOf, type TextContext } from './describe';
import { zoneNameAt } from './format';
import { min, parseInstant } from './instant';
import type { TimeInstant } from './instant';
import type { DataModel } from './model';
import { RangePresets } from './RangePresets';
import type { TimeAxisProps } from './TimeAxis';
import { ListRegion, NARROW_BELOW, type FrameIds, type FrameState } from './TimeFrame';
import type { TimeCoverage, TimeSize } from './types';
import { WORDS } from './words';
import { ZoneToggle } from './ZoneToggle';
import { resolveZone } from './zone';

/** The props the axis and the window have in common and read the same way. */
export type SharedProps = Pick<TimeAxisProps, 'now' | 'zone' | 'timeZone' | 'loading' | 'disabled' | 'rangePreset' | 'rangePresets' | 'onZoneChange' | 'onRangeChange' | 'onRetry'>;

export type SharedInput = {
  readonly props: SharedProps;
  readonly data: DataModel;
  readonly ids: FrameIds;
  readonly width: number;
  readonly size: TimeSize;
  /** The time that names the local zone (`CST` in winter, `CDT` in summer): the chosen time, or `live` for now. */
  readonly zoneFor: TimeInstant | 'live';
  /** What the summary says before the range: the window, for a window. */
  readonly summaryPrefix: string;
};

/** The legend names what the strip shows, and no more. */
function legendEntries(data: DataModel): readonly CoverageLegendEntry[] {
  const entries: CoverageLegendEntry[] = [];
  const kinds = new Set((data.bands ?? []).map((band) => band.kind));
  for (const kind of ['observed', 'partial', 'not-observed', 'before-start'] as const) {
    if (kinds.has(kind)) {
      entries.push(kind);
    }
  }

  if ((data.buckets ?? []).some((bucket) => bucket.dated)) {
    entries.push('changes');
  }

  if ((data.buckets ?? []).some((bucket) => !bucket.dated)) {
    entries.push('undated-changes');
  }

  return entries;
}

export type Shared = {
  readonly text: TextContext;
  /** The highest instant a handle can stand at: the end of the range, or now when that comes first. */
  readonly highest: bigint;
  readonly coverageOf: (at: bigint) => TimeCoverage;
  readonly off: boolean;
  readonly narrow: boolean;
  /** The row has no room for it all: the compact size, or a standard strip narrower than the row needs. */
  readonly reduced: boolean;
  readonly state: FrameState;
  readonly coverageUnknown: boolean;
  /** The controls of the row, with the control only this part has (Follow live) placed last. */
  readonly end: (own: ReactNode) => ReactNode;
  /** What the key button opens: only when the row is reduced. */
  readonly details: ReactNode;
  /** The key, drawn under the strip when the row is not reduced. */
  readonly legend: ReactNode;
  readonly list: ReactNode;
  readonly description: string;
  readonly zoneName: string;
};

/**
 * What the axis and the window share: the zone and now read once, what is known at an instant, the controls of the row (range presets, zone,
 * try again, the action of an off strip), the key with its list, and the summary text. Which controls are in the row and which are behind the
 * key button is decided here, so the two parts cannot drift apart.
 */
export function useShared({ props, data, ids, width, size, zoneFor, summaryPrefix }: SharedInput): Shared {
  const { zone, timeZone, loading, disabled, rangePreset, rangePresets, onZoneChange, onRangeChange, onRetry } = props;
  const [listShown, setListShown] = useState(false);
  const nowCount = parseInstant(props.now) ?? data.to;
  const zoneName = resolveZone(zone, timeZone);
  const text = useMemo(() => textContextOf(zoneName, nowCount), [zoneName, nowCount]);
  const highest = nowCount < data.from ? data.to : min(data.to, nowCount);
  const zoneAt = zoneFor === 'live' ? nowCount : (parseInstant(zoneFor) ?? nowCount);
  const off = disabled !== undefined;
  const coverageUnknown = data.bands === undefined;
  const narrow = width > 0 && width < NARROW_BELOW;
  const reduced = size === 'compact' || narrow;
  const state: FrameState = off ? 'disabled' : loading === true ? 'loading' : coverageUnknown ? 'unknown' : 'ready';

  const presets = onRangeChange === undefined ? null : <RangePresets value={rangePreset ?? ''} options={rangePresets} onValueChange={onRangeChange} select={reduced} />;
  const zoneToggle = onZoneChange === undefined ? null : <ZoneToggle zone={zone} onZoneChange={onZoneChange} localName={zoneNameAt(zoneAt, zoneName)} />;
  const retry =
    coverageUnknown && loading !== true && !off && onRetry !== undefined ? (
      <Button icon="refresh" size="compact" onClick={onRetry}>
        {WORDS.tryAgain}
      </Button>
    ) : null;
  const action =
    disabled?.action === undefined ? null : (
      <Button variant="primary" size="compact" onClick={disabled.action.onPress}>
        {disabled.action.label}
      </Button>
    );

  const entries = useMemo(() => legendEntries(data), [data]);
  const legend = (
    <CoverageLegend
      entries={entries}
      onToggleList={() => {
        setListShown(!listShown);
      }}
      listShown={listShown}
      listId={ids.list}
    />
  );
  const list = useMemo(
    () => (listShown ? <ListRegion id={ids.list} coverage={coverageRows(text, data)} busiest={busiestRows(text, data, 10)} /> : null),
    [listShown, ids.list, text, data],
  );
  const description = useMemo(() => `${summaryPrefix}${summaryText(text, data)}`, [summaryPrefix, text, data]);

  const end = (own: ReactNode): ReactNode => {
    if (off) {
      return action;
    }

    return reduced ? (
      <>
        {size === 'standard' ? presets : null}
        {retry}
        {own}
      </>
    ) : (
      <>
        {presets}
        {zoneToggle}
        {retry}
        {own}
      </>
    );
  };

  const details =
    off || !reduced ? undefined : (
      <>
        {size === 'compact' ? presets : null}
        {zoneToggle}
        {legend}
      </>
    );

  return {
    text,
    highest,
    coverageOf: (at) => coverageAt(data.bands, at, data.to),
    off,
    narrow,
    reduced,
    state,
    coverageUnknown,
    end,
    details,
    legend: off || reduced ? null : legend,
    list: off ? null : list,
    description,
    zoneName,
  };
}
