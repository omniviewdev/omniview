import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Chip } from '../Chip';
import { useHoverCard, type HoverCardContent } from '../HoverCard/HoverCard';
import { LinkProvider, useLinkHandler } from '../Link/Link';
import type { TextRun } from '../TableFit/sample';
import { tip } from '../TooltipHost';
import styles from './ChipRow.module.css';
import { GAP, shownOf } from './fit';

/** One thing the row draws. */
export type ChipRowItem = {
  /** Names the item among the others, and is stable while the item is: the row measures an item once for each key and its words. */
  readonly key: string;
  /** What the row draws for it: a `ResourceChip`, or a run of text. */
  readonly node: ReactNode;
  /** The item in words, for the name and the tip of the `+N` chip that says the items that did not fit. A change of the words is a change of the item, which is measured again. */
  readonly label: string;
  /** What the item takes beyond its label, in px: the edge, the padding and the glyph of a chip (14 for a chip, 30 for a chip with a glyph), nothing for a run of text. `chipRowRun` adds it, so a column is as wide as its row needs. */
  readonly chrome?: number | undefined;
};

export type ChipRowProps = { readonly items: readonly ChipRowItem[] } & DataAttributes;

/**
 * The run a table column measures for a row of chips: the labels, and the room the chips take beyond them and the gaps between them. A column of `ChipRow`s is as wide as its widest row needs, not as wide as a guess of the
 * chips' edges: `text: (row) => [chipRowRun(items)]`.
 */
export function chipRowRun(items: ReadonlyArray<Pick<ChipRowItem, 'label' | 'chrome'>>): TextRun {
  return {
    text: items.map((item) => item.label).join(''),
    extra:
      items.reduce((sum, item) => sum + (item.chrome ?? 0), 0) +
      GAP * Math.max(0, items.length - 1),
  };
}

/**
 * A row of chips in one line: each keeps the width it has, and the ones that do not fit are one `+N` chip that says the rest. Hover or focus it and a card lists them (links included); from the keyboard, Down arrow, Enter or Space on
 * the chip takes the focus into the card, and Escape gives it back. Where the window has no card the tip lists their words. The last item that shows may give way to the line, down to about eight characters, before the next one goes
 * into the `+N`. The row is as tall as a line of text, so it fits a cell of a 24 px table row, it takes the width its cell gives, and it does not clip: the ring of a focused chip is drawn in the cell's own padding, so it is whole.
 * It measures its items once (all of them are drawn for that, before the first paint) and again when their sizes go stale: a font that arrives after the first layout, a size of text that changes, the words of an item that change. It reads the
 * width of its box with a `ResizeObserver`; a box that has no width (an engine with no layout) shows every item. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Chips & badges
 */
export function ChipRow({ items, ...rest }: ChipRowProps) {
  // What the measure is of: the items and their words, and how many times their sizes went stale.
  const [stale, setStale] = useState(0);
  // The last chip can shrink, and the first never goes into overflow. A lone chip needs no layout read.
  const needsFit = items.length > 1;
  const measure = needsFit
    ? `${String(stale)}:${items.map((item) => `${item.key}\u0001${item.label}`).join('\u0000')}`
    : '';
  const box = useRef<HTMLDivElement>(null);
  const measured = useRef<{ readonly measure: string; readonly widths: readonly number[] }>({
    measure: '',
    widths: [],
  });
  const [fit, setFit] = useState<{ readonly measure: string; readonly shown: number }>({
    measure: '',
    shown: 0,
  });
  // A previous group can return after a font change while no observer was attached.
  if (!needsFit && fit.measure !== '') {
    setFit({ measure: '', shown: 0 });
    setStale(stale + 1);
  }

  // Until the items of this measure are measured, all of them are drawn, so each has its natural width to measure.
  const measuring = needsFit && fit.measure !== measure;
  const shown = !needsFit || measuring ? items.length : fit.shown;

  useLayoutEffect(() => {
    const element = box.current;
    if (!needsFit || element === null) {
      return undefined;
    }

    if (measured.current.measure !== measure) {
      const drawn = element.querySelectorAll<HTMLElement>(':scope > [data-ov-item]');
      if (drawn.length === items.length) {
        measured.current = { measure, widths: Array.from(drawn, (item) => item.offsetWidth) };
      }
    }

    const settle = () => {
      const next = shownOf(measured.current.widths, element.clientWidth);
      setFit((previous) =>
        previous.measure === measure && previous.shown === next
          ? previous
          : { measure, shown: next },
      );
    };

    settle();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(settle);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [measure, items.length, needsFit]);

  // A face that arrives after the first layout changes every width: the sizes are measured again once the fonts have loaded.
  useLayoutEffect(() => {
    // An engine with no font set (a test) has none to wait for.
    const fonts: EventTarget | undefined = document.fonts;
    if (!needsFit || fonts === undefined) {
      return undefined;
    }

    const refresh = () => {
      setStale((count) => count + 1);
    };

    fonts.addEventListener('loadingdone', refresh);
    return () => {
      fonts.removeEventListener('loadingdone', refresh);
    };
  }, [needsFit]);

  // An item that shows and changes its size by itself (the size of the text was changed) says the sizes of the others went stale too. The last item that shows is cut to the line, so it says so only by growing past its natural width.
  useLayoutEffect(() => {
    const element = box.current;
    if (!needsFit || measuring || element === null || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const drawn = Array.from(element.querySelectorAll<HTMLElement>(':scope > [data-ov-item]'));
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        // The observed boxes are the item boxes this effect found: spans of the row.
        const target = entry.target as HTMLElement;
        const known = measured.current.widths[drawn.indexOf(target)];
        const now = target.offsetWidth;
        if (
          known !== undefined &&
          (target.getAttribute('data-ov-shrink') === 'true'
            ? now > known + 1
            : Math.abs(now - known) > 1)
        ) {
          setStale((count) => count + 1);
          return;
        }
      }
    });
    for (const item of drawn) {
      observer.observe(item);
    }

    return () => {
      observer.disconnect();
    };
  }, [measure, fit.shown, measuring, needsFit]);

  const handler = useLinkHandler();
  const hidden = useMemo(() => items.slice(shown), [items, shown]);
  const card = useMemo<HoverCardContent | undefined>(() => {
    if (hidden.length === 0) {
      return undefined;
    }

    const list = (
      <div className={styles.card}>
        {hidden.map((item) => (
          <div key={item.key} className={styles.entry}>
            {item.node}
          </div>
        ))}
      </div>
    );
    // The card is drawn where the window draws its one card, above the provider the row is under: the links in it need the handler handed on.
    return {
      label: hidden.map((item) => item.label).join(', '),
      content: handler === null ? list : <LinkProvider handler={handler}>{list}</LinkProvider>,
      announce: 'Press Down Arrow to reach its links.',
    };
  }, [hidden, handler]);
  const attributes = useHoverCard(card);
  const labels = hidden.map((item) => item.label);

  return (
    <div {...dataAttributes(rest)} ref={box} className={styles.root} data-ov-part="chip-row">
      {items.slice(0, shown).map((item, index) => (
        <span
          key={item.key}
          className={styles.item}
          data-ov-item=""
          data-ov-shrink={!measuring && index === shown - 1 ? 'true' : undefined}
        >
          {item.node}
        </span>
      ))}
      {hidden.length === 0 ? null : (
        <button
          type="button"
          tabIndex={0}
          className={styles.more}
          aria-label={`${hidden.length} more: ${labels.join(', ')}`}
          {...dataAttributes(attributes)}
          {...dataAttributes(
            'data-ov-card-binding' in attributes
              ? { 'data-ov-card-arrow': 'down', 'data-ov-card-enter': '' }
              : tip(labels.join('\n')),
          )}
        >
          <Chip size="small" tone="neutral">{`+${hidden.length}`}</Chip>
        </button>
      )}
    </div>
  );
}
