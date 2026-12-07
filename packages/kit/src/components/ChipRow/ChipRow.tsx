import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Chip } from '../Chip';
import { useHoverCard, type HoverCardContent } from '../HoverCard/HoverCard';
import { LinkProvider, useLinkHandler } from '../Link/Link';
import { tip } from '../TooltipHost';
import styles from './ChipRow.module.css';
import { shownOf } from './fit';

/** One thing the row draws. */
export type ChipRowItem = {
  /** Names the item among the others, and is stable while the item is: the row measures an item once for each key. */
  readonly key: string;
  /** What the row draws for it: a `ResourceChip`, or a run of text. */
  readonly node: ReactNode;
  /** The item in words, for the name and the tip of the `+N` chip that says the items that did not fit. */
  readonly label: string;
};

export type ChipRowProps = {
  readonly items: readonly ChipRowItem[];
} & DataAttributes;

/**
 * A row of chips in one line: each keeps the width it has, and the ones that do not fit are one `+N` chip that says the rest. Hover or focus it and a card lists them (links included); where the window has no card the tip lists their words.
 * The last item that shows may give way to the line, down to about eight characters, before the next one goes into the `+N`. The row is as tall as a line of text, so it fits a cell of a 24 px table row, and it takes the width its cell gives.
 * It measures its items once (all of them are drawn for that, before the first paint) and reads the width of its box with a `ResizeObserver`; a box that has no width (an engine with no layout) shows every item. Props are closed: no
 * `className`, no `style`; `data-*` passes through.
 */
export function ChipRow({ items, ...rest }: ChipRowProps) {
  const keys = items.map((item) => item.key).join('\u0000');
  const box = useRef<HTMLDivElement>(null);
  const measured = useRef<{ readonly keys: string; readonly widths: readonly number[] }>({ keys: '', widths: [] });
  const [fit, setFit] = useState<{ readonly keys: string; readonly shown: number }>({ keys: '', shown: 0 });
  // Until the items of these keys are measured, all of them are drawn, so each has its natural width to measure.
  const measuring = fit.keys !== keys;
  const shown = measuring ? items.length : fit.shown;

  useLayoutEffect(() => {
    const element = box.current;
    if (element === null) {
      return undefined;
    }

    if (measured.current.keys !== keys) {
      const drawn = element.querySelectorAll<HTMLElement>(':scope > [data-ov-item]');
      if (drawn.length === items.length) {
        measured.current = { keys, widths: Array.from(drawn, (item) => item.offsetWidth) };
      }
    }

    const settle = () => {
      const next = shownOf(measured.current.widths, element.clientWidth);
      setFit((previous) => (previous.keys === keys && previous.shown === next ? previous : { keys, shown: next }));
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
  }, [keys, items.length]);

  const handler = useLinkHandler();
  const hidden = useMemo(() => (measuring ? [] : items.slice(shown)), [measuring, items, shown]);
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
    return { label: hidden.map((item) => item.label).join(', '), content: handler === null ? list : <LinkProvider handler={handler}>{list}</LinkProvider> };
  }, [hidden, handler]);
  const attributes = useHoverCard(card);
  const labels = hidden.map((item) => item.label);

  return (
    <div {...dataAttributes(rest)} ref={box} className={styles.root} data-ov-part="chip-row">
      {items.slice(0, shown).map((item, index) => (
        <span key={item.key} className={styles.item} data-ov-item="" data-ov-shrink={!measuring && index === shown - 1 ? 'true' : undefined}>
          {item.node}
        </span>
      ))}
      {hidden.length === 0 ? null : (
        <button
          type="button"
          className={styles.more}
          aria-label={`${hidden.length} more: ${labels.join(', ')}`}
          {...dataAttributes(attributes)}
          {...dataAttributes('data-ov-card-binding' in attributes ? { 'data-ov-card-arrow': 'down' } : tip(labels.join('\n')))}
        >
          <Chip size="small" tone="neutral">{`+${hidden.length}`}</Chip>
        </button>
      )}
    </div>
  );
}
