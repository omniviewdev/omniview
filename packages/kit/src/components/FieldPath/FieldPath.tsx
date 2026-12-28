import { useEffect, useRef, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { tip } from '../TooltipHost';
import styles from './FieldPath.module.css';
import { fitPath, parsePath, type PieceWidth } from './pathParts';

export type FieldPathProps = {
  /** The dotted path, keys in brackets: `spec.template.metadata.annotations[checksum/secret]`. */
  readonly path: string;
  /** Other paths the same thing names. They are counted (`+2`) and listed in the tip. */
  readonly more?: readonly string[] | undefined;
} & DataAttributes;

/** Anything the code face may not draw one column wide: outside printable ASCII and the ellipsis. */
const WIDE = /[^ -~…]/u;

/** The room of a path: the width of its box and of one character, and the face its wide characters are measured in. */
type Room = { readonly width: number; readonly unit: number; readonly face: string };

// One canvas for all paths, made for the first wide one.
let pen: CanvasRenderingContext2D | null | undefined;

/** A piece's width: its characters in the code face, or, with wide ones in it, as the canvas measures it (no layout is read). */
function widthIn({ unit, face }: Omit<Room, 'width'>): PieceWidth {
  return (text, leaf) => {
    if (!WIDE.test(text)) {
      return text.length * unit;
    }

    pen ??= document.createElement('canvas').getContext('2d');
    if (pen === null) {
      return Array.from(text).length * 2 * unit;
    }

    pen.font = `${leaf === true ? '600 ' : ''}${face}`;
    return pen.measureText(text).width;
  };
}

type Fit = (room: Room | undefined) => void;

// One observer while there is a path to fit, and none when the last is gone.
const fits = new Map<Element, Fit>();
let watcher: ResizeObserver | undefined;
let faceAsked = false;

function fit(target: Element, width: number): void {
  const path = target.getAttribute('data-ov-full') ?? '';
  // A piece that never gives way, so its width over its length is the width of one character of the code face.
  const sample = target.querySelector<HTMLElement>('[data-ov-sample]');
  const text = sample?.textContent ?? '';
  let face = '';
  if (WIDE.test(path)) {
    const style = getComputedStyle(target);
    face = `${style.fontSize} ${style.fontFamily}`;
  }

  const unit =
    text === ''
      ? 0
      : WIDE.test(text)
        ? widthIn({ unit: 0, face })('\u00a0')
        : (sample?.getBoundingClientRect().width ?? 0) / text.length;
  if (unit > 0) {
    const parts = parsePath(path);
    const fitted = fitPath(parts, width + 0.1, widthIn({ unit, face }));
    const whole =
      fitted.lead === parts.lead &&
      fitted.holder === parts.holder &&
      fitted.domain === parts.domain &&
      fitted.key === parts.key &&
      fitted.mid === parts.mid;
    fits.get(target)?.(whole ? undefined : { width, unit, face });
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
  const [room, setRoom] = useState<Room | undefined>(undefined);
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
    fits.set(element, (next) => {
      setRoom((held) =>
        held?.width === next?.width && held?.unit === next?.unit && held?.face === next?.face
          ? held
          : next,
      );
    });
    // WebKit says nothing of a face that a page's text asked for: it is asked for once, for all paths.
    if (!faceAsked && document.fonts?.load !== undefined) {
      faceAsked = true;
      const { fontSize, fontFamily } = getComputedStyle(element);
      void document.fonts.load(`${fontSize} ${fontFamily}`).then(refit);
    }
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

  const parts = parsePath(path);
  const { lead, holder, bracket, domain, key, mid, leaf } =
    room === undefined ? parts : fitPath(parts, room.width + 0.1, widthIn(room));
  const others = more?.length ?? 0;
  const all = others === 0 ? path : [path, ...(more ?? [])].join('\n');
  return (
    <span {...dataAttributes(rest)} {...dataAttributes(tip(all))} className={styles.root}>
      <span ref={area} className={styles.area} data-ov-full={path}>
        <span className={styles.painted} aria-hidden="true">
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
