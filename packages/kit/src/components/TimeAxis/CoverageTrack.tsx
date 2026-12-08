import { useMemo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { tip } from '../TooltipHost';
import { normalizeBands, recordStart, type Band } from './coverage';
import { bandTip, textContextOf } from './describe';
import styles from './layers.module.css';
import { xOf, type TimeScale } from './scale';
import { useStrip, type StripGeometry } from './stripContext';
import { rectPath } from './svgPath';
import type { TimeBand } from './types';
import { WORDS } from './words';
import { resolveZone, type TimeZoneMode } from './zone';

export type CoverageTrackProps = {
  /**
   * What was observed, as stretches of the strip's range. Time no band covers is left empty and is never read as observed. `undefined` is
   * "coverage could not be read": the track is drawn as a hatched placeholder and says so.
   */
  readonly bands: readonly TimeBand[] | undefined;
  /** Which wall clock the tips of the bands speak. Local by default. */
  readonly zone?: TimeZoneMode | undefined;
  /** The IANA name of the zone `local` means (`America/Chicago`); the viewer's own when left out. */
  readonly timeZone?: string | undefined;
  /** With no bands yet because they are being read: the placeholder says so instead of saying they could not be read. */
  readonly loading?: boolean | undefined;
} & DataAttributes;

type Drawn = {
  readonly observed: string;
  readonly wash: string;
  readonly shapes: ReadonlyArray<{ readonly kind: Band['kind']; readonly x: number; readonly width: number; readonly index: number }>;
  readonly labels: ReadonlyArray<{ readonly x: number; readonly text: string }>;
  readonly boundary: number | undefined;
};

/** A label is set at about 7 px a character, with 8 px of room each side. */
const fits = (text: string, width: number): boolean => width >= text.length * 7 + 16;

function draw(bands: readonly Band[], scale: TimeScale, geometry: StripGeometry, labelled: boolean): Drawn {
  let observed = '';
  let wash = '';
  const shapes: Array<Drawn['shapes'][number]> = [];
  const labels: Array<{ x: number; text: string }> = [];
  const insetTop = geometry.bandTop + 0.5;
  const insetHeight = geometry.bandHeight - 1;
  bands.forEach((band, index) => {
    const left = xOf(scale, band.from);
    const right = xOf(scale, band.to);
    const width = Math.max(right - left - 1, 0.5);
    if (band.kind === 'observed') {
      observed += rectPath(left + 0.5, insetTop, width, insetHeight);
      return;
    }

    if (band.kind !== 'partial') {
      wash += rectPath(left, geometry.top, Math.max(right - left, 0.5), geometry.barsHeight);
    }

    shapes.push({ kind: band.kind, x: left + 0.5, width, index });
    const word = band.kind === 'not-observed' ? WORDS.notObserved : band.kind === 'before-start' ? WORDS.beforeStart : undefined;
    if (labelled && word !== undefined && fits(word, right - left)) {
      labels.push({ x: (left + right) / 2, text: word });
    }
  });

  const start = recordStart(bands);
  const boundary = start === undefined ? undefined : xOf(scale, start);
  return { observed, wash, shapes, labels, boundary: boundary !== undefined && boundary > 0.5 && boundary < scale.width - 0.5 ? boundary : undefined };
}

/**
 * The band under the change bars that says what was observed: solid where something was watching, a dashed outline where nothing was (a
 * gap), a hatch before the record begins, and a hatch over the fill where only some of it was watched. The difference is a pattern and a
 * word on the tip, never a colour alone. A gap and the time before history starts are also washed in the bars' area, so nothing there
 * reads as quiet. Where the record begins a dashed line crosses the strip. A layer of a `TimeStrip`.
 */
export function CoverageTrack({ bands, zone = 'local', timeZone, loading, ...rest }: CoverageTrackProps) {
  const { scale, geometry, ids, size, now } = useStrip();
  const zoneName = resolveZone(zone, timeZone);
  const read = useMemo(() => (bands === undefined ? undefined : normalizeBands(bands, scale.from, scale.to)), [bands, scale.from, scale.to]);
  const reference = now ?? scale.to;
  const tips = useMemo(() => {
    const context = textContextOf(zoneName, reference);
    return read?.map((band) => bandTip(context, band));
  }, [read, zoneName, reference]);
  const drawn = useMemo(() => (read === undefined ? undefined : draw(read, scale, geometry, size === 'standard')), [read, scale, geometry, size]);

  if (read === undefined || drawn === undefined) {
    const text = loading === true ? WORDS.readingCoverage : WORDS.coverageNotRead;
    const detail = loading === true ? undefined : WORDS.coverageNotReadDetail;
    return (
      <g {...dataAttributes(rest)} {...dataAttributes(tip(detail))} role={detail === undefined ? undefined : 'img'} aria-label={detail} data-ov-part="coverage-track" data-ov-state={loading === true ? 'loading' : 'unknown'}>
        <rect className={styles.placeholder} x={0.5} y={geometry.top + 0.5} width={Math.max(scale.width - 1, 0)} height={geometry.bottom - geometry.top - 1} rx={2} fill={`url(#${ids.before})`} fillOpacity={0.5} />
        <text className={styles.text} x={scale.width / 2} y={(geometry.top + geometry.bottom) / 2 + 4} textAnchor="middle">
          {text}
        </text>
      </g>
    );
  }

  return (
    <g {...dataAttributes(rest)} data-ov-part="coverage-track">
      <path className={styles.wash} d={drawn.wash} />
      {drawn.shapes.map((shape) => (
        <rect
          key={shape.index}
          {...dataAttributes(tip(tips?.[shape.index]))}
          className={shape.kind === 'not-observed' ? styles.gap : shape.kind === 'before-start' ? styles.before : styles.partial}
          data-ov-band={shape.kind}
          x={shape.x}
          y={geometry.bandTop + 0.5}
          width={shape.width}
          height={geometry.bandHeight - 1}
          fill={shape.kind === 'before-start' ? `url(#${ids.before})` : shape.kind === 'partial' ? `url(#${ids.partial})` : undefined}
        />
      ))}
      <path className={styles.observed} d={drawn.observed} />
      {drawn.labels.map((label) => (
        <text key={`${label.text}-${label.x}`} className={`${styles.text} ${styles.textDim}`} x={label.x} y={geometry.top + 14} textAnchor="middle">
          {label.text}
        </text>
      ))}
      {drawn.boundary === undefined ? null : <line className={styles.boundary} x1={drawn.boundary} x2={drawn.boundary} y1={geometry.top} y2={geometry.bottom} />}
    </g>
  );
}
