import { useCallback, useMemo, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { parseInstant } from './instant';
import type { TimeInstant, TimeSpan } from './instant';
import styles from './layers.module.css';
import { PatternDefs, usePatternIds } from './patterns';
import { xOf } from './scale';
import { GEOMETRY, StripScope, type StripContext } from './stripContext';
import type { TimeSize } from './types';

export type TimeStripProps = {
  /** The time the strip stands for, from its left edge to its right. */
  readonly range: TimeSpan;
  readonly size?: TimeSize | undefined;
  /** The caller's clock. Set, the strip marks now at its right edge when now is in the range, and times in the same year omit it. */
  readonly now?: TimeInstant | undefined;
  /** Names the strip for assistive technology when it stands alone as a picture of coverage and changes. Left out, the strip is decoration for a control that says the same in text. */
  readonly label?: string | undefined;
  /** The layers to draw, in order: `CoverageTrack`, `ChangeDensity`, `TimeTicks`. They are drawn only once the strip has a width. */
  readonly children?: ReactNode;
  /** What to put over the strip, in the same box: handles, marks. The overlay is out of the pointer's way except where an element asks for it. */
  readonly overlay?: ReactNode;
} & DataAttributes;

/**
 * The surface the time parts draw on: a track the width of its box, standing for a range of time, with a place for layers (the coverage
 * band, the change bars, the ticks) that share its scale and for an overlay that is not drawn but laid over it. It follows its box as the
 * box is resized and never reads a clock. Standard is 90 px tall and compact 65 px; it never draws narrower than 240 px.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function TimeStrip({
  range,
  size = 'standard',
  now,
  label,
  children,
  overlay,
  ...rest
}: TimeStripProps) {
  const ids = usePatternIds();
  const [width, setWidth] = useState(0);
  // The box is measured as it is attached, so the first paint already has a width, and then as it is resized.
  const measure = useCallback((node: HTMLDivElement | null) => {
    if (node === null) {
      return undefined;
    }

    setWidth(node.getBoundingClientRect().width);
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver((entries) => {
      const next = entries[0]?.contentRect.width;
      if (next !== undefined) {
        setWidth(next);
      }
    });
    observer.observe(node);
    return () => {
      observer.disconnect();
    };
  }, []);

  const from = parseInstant(range.from);
  const to = parseInstant(range.to);
  const parsedNow = now === undefined ? undefined : parseInstant(now);
  const geometry = GEOMETRY[size] ?? GEOMETRY.standard;
  const context = useMemo<StripContext | undefined>(
    () =>
      from === undefined || to === undefined || to <= from
        ? undefined
        : { scale: { from, to, width }, size, geometry, ids, now: parsedNow },
    [from, to, width, size, geometry, ids, parsedNow],
  );

  const nowX =
    context === undefined || parsedNow === undefined || parsedNow < context.scale.from
      ? undefined
      : Math.min(Math.max(xOf(context.scale, parsedNow), 0.5), Math.max(width - 0.5, 0.5));
  return (
    <div
      {...dataAttributes(rest)}
      ref={measure}
      className={styles.root}
      data-ov-part="time-strip"
      data-ov-size={size}
      style={{
        '--_height': `${geometry.height}px`,
        '--_top': `${geometry.top}px`,
        '--_bottom': `${geometry.bottom}px`,
        '--_line-top': `${geometry.lineTop}px`,
        '--_thumb-top': `${geometry.thumbTop}px`,
      }}
    >
      <svg
        className={styles.svg}
        width={width}
        height={geometry.height}
        viewBox={`0 0 ${width} ${geometry.height}`}
        role={label === undefined ? undefined : 'img'}
        aria-label={label}
        aria-hidden={label === undefined ? true : undefined}
        focusable="false"
      >
        <PatternDefs ids={ids} />
        {context === undefined || width <= 0 ? null : (
          <StripScope value={context}>
            <rect
              className={styles.track}
              x={0}
              y={geometry.top}
              width={width}
              height={geometry.bottom - geometry.top}
              rx={2}
            />
            {children}
            {nowX === undefined ? null : (
              <line
                className={styles.now}
                x1={nowX}
                x2={nowX}
                y1={geometry.top}
                y2={geometry.bottom}
              />
            )}
          </StripScope>
        )}
      </svg>
      {context === undefined ? null : (
        <StripScope value={context}>
          <div className={styles.overlay} data-ov-part="overlay">
            {overlay}
          </div>
        </StripScope>
      )}
    </div>
  );
}
