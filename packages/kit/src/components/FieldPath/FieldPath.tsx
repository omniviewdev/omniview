import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { tip } from '../TooltipHost';
import styles from './FieldPath.module.css';
import { fitPath, parsePath } from './pathParts';

export type FieldPathProps = {
  /** The dotted path, keys in brackets: `spec.template.metadata.annotations[checksum/secret]`. */
  readonly path: string;
  /** Other paths the same thing names. They are counted (`+2`) and listed in the tip. */
  readonly more?: readonly string[] | undefined;
} & DataAttributes;

/** Anything outside printable ASCII. */
const WIDE = /[^ -~]/u;

type Fit = (columns: number | undefined) => void;

// One observer while there is a path to fit, and none when the last is gone.
const fits = new Map<Element, Fit>();
let watcher: ResizeObserver | undefined;

function fit(target: Element, width: number): void {
  // A piece that never gives way, so its width over its length is the width of one character of the code face.
  const sample = target.querySelector<HTMLElement>('[data-ov-sample]');
  const length = sample?.textContent?.length ?? 0;
  const character = length === 0 ? 0 : (sample?.getBoundingClientRect().width ?? 0) / length;
  if (character > 0) {
    const columns = Math.floor(width / character + 0.01);
    const whole = Array.from(target.getAttribute('data-ov-full') ?? '').length;
    fits.get(target)?.(columns >= whole ? undefined : columns);
  }
}

/** The layout is clean when sizes are delivered, and nothing is written between the reads: React renders the answers after. */
function measure(entries: readonly ResizeObserverEntry[]): void {
  for (const { target, contentRect } of entries) {
    fit(target, contentRect.width);
  }
}

/** A face that arrives late changes the width of a character and not of a box: every path is fitted again. */
function refit(): void {
  const widths = [...fits.keys()].map(
    (target) => [target, target.getBoundingClientRect().width] as const,
  );
  for (const [target, width] of widths) {
    fit(target, width);
  }
}

/**
 * A dotted object path as code: containers quiet, a bracket key in the string colour, the leaf strong. When short of room the
 * containers give way first, then the domain of the key, then the end of a long key; the fit never cuts the leaf (one wider than the room by itself ends in an ellipsis). `more` paths are counted,
 * and the tip lists all. A selection copies the whole path. It is one line high, fits a table cell and a sentence, and takes one
 * measurement, by one `ResizeObserver` for all paths. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Text
 * @icon route
 */
export function FieldPath({ path, more, ...rest }: FieldPathProps) {
  const [columns, setColumns] = useState<number | undefined>(undefined);
  const area = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const element = area.current;
    if (element === null || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    if (watcher === undefined) {
      watcher = new ResizeObserver(measure);
      document.fonts?.addEventListener('loadingdone', refit);
    }
    fits.set(element, setColumns);
    watcher.observe(element);
    return () => {
      watcher?.unobserve(element);
      fits.delete(element);
      if (fits.size === 0) {
        watcher?.disconnect();
        watcher = undefined;
        document.fonts?.removeEventListener('loadingdone', refit);
      }
    };
  }, [path]);

  // A character is one column only in the code face's own repertoire. A path with others (a CJK key, an emoji) is checked as painted,
  // and gives more way until it fits. No other path pays for the read.
  const painted = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const element = painted.current;
    if (element === null || !WIDE.test(path) || element.scrollWidth <= element.clientWidth) {
      return;
    }

    const given = columns ?? Array.from(path).length;
    const next = Math.max(
      1,
      Math.min(given - 1, Math.floor((given * element.clientWidth) / element.scrollWidth)),
    );
    if (next < given) {
      setColumns(next);
    }
  }, [path, columns]);

  const parts = parsePath(path);
  const { lead, holder, bracket, domain, key, mid, leaf } =
    columns === undefined ? parts : fitPath(parts, columns);
  const others = more?.length ?? 0;
  const all = others === 0 ? path : [path, ...(more ?? [])].join('\n');
  return (
    <span {...dataAttributes(rest)} {...dataAttributes(tip(all))} className={styles.root}>
      <span ref={area} className={styles.area} data-ov-full={path}>
        <span ref={painted} className={styles.painted} aria-hidden="true">
          <span className={styles.quiet}>
            {lead}
            {holder}
            {bracket ? '[' : null}
          </span>
          {bracket ? (
            <>
              <span className={styles.key}>{domain}</span>
              <span className={styles.key} data-ov-sample={leaf === '' ? '' : undefined}>
                {key}
              </span>
              <span className={styles.quiet}>
                {']'}
                {mid}
              </span>
            </>
          ) : null}
          {leaf === '' ? null : (
            <span className={styles.leaf} data-ov-sample="">
              {leaf}
            </span>
          )}
        </span>
        <span className={styles.whole} data-ov-selectable="">
          {all}
        </span>
      </span>
      {others === 0 ? null : (
        <span className={styles.more} aria-hidden="true">
          +{others}
        </span>
      )}
      {others === 0 ? null : <span className={hidden.root}>{` ${others} more`}</span>}
    </span>
  );
}
