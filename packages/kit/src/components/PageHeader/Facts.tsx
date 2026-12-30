import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { Avatar } from '../Avatar';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { Link, openingOf, useLinkHandler, type LinkHandler, type LinkTarget } from '../Link/Link';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { MORE, isTight, leastOf, shownLinks } from './fold';
import type { PageHeaderFact } from './PageHeader';
import styles from './PageHeader.module.css';

type LinkedFact = PageHeaderFact & { readonly to: LinkTarget };

/** What a choice in the menu says of the press: a plain click. */
const CLICK = {
  type: 'click',
  button: 0,
  metaKey: false,
  ctrlKey: false,
  shiftKey: false,
  altKey: false,
} as const;

/** A target as one string, whatever order its keys were written in; an array keeps its order. */
const targetKey = (to: LinkTarget | undefined): string =>
  JSON.stringify(to, (_key, value: unknown) =>
    typeof value === 'object' && value !== null && !Array.isArray(value)
      ? Object.fromEntries(Object.entries(value).sort(([a], [b]) => (a < b ? -1 : 1)))
      : value,
  );

/** A linked fact is the fact of its `id`, else of its target, whatever its words say now: a count that changes keeps the same link, and the focus on it. */
function keysOf(facts: readonly PageHeaderFact[]): string[] {
  const seen = new Map<string, number>();
  return facts.map((fact, index) => {
    if (fact.id === undefined && fact.to === undefined) {
      return `${String(index)}:${fact.text}`;
    }

    const name = fact.id === undefined ? `to:${targetKey(fact.to)}` : `id:${fact.id}`;
    const times = seen.get(name) ?? 0;
    seen.set(name, times + 1);
    return `${name}:${String(times)}`;
  });
}

/** Where a folded fact leads now: an opening, the reason there is none, or nothing. */
const openingFor = (handler: LinkHandler | null, fact: LinkedFact) =>
  handler === null ? undefined : openingOf(handler, fact.to);

/**
 * The button of the facts that did not fit: a menu of their links, in their order, each with its Copy, after the Copy of each plain fact that the line cannot keep. An open menu stays while the same facts are folded and offer the same,
 * whatever their words say; what is chosen acts on the fact and the `LinkProvider` as they are then.
 */
function More({
  facts,
  copies,
  keys,
  handler,
}: {
  readonly facts: readonly LinkedFact[];
  /** The plain facts whose Copy button the line does not draw, each by its key. */
  readonly copies: ReadonlyArray<readonly [string, PageHeaderFact]>;
  readonly keys: readonly string[];
  readonly handler: LinkHandler | null;
}) {
  const latest = useRef({ facts, copies, keys, handler });
  useLayoutEffect(() => {
    latest.current = { facts, copies, keys, handler };
  });
  const now = (key: string) => latest.current.facts[latest.current.keys.indexOf(key)];
  const copyItem = (key: string, label: string, read: () => PageHeaderFact): MenuItem => ({
    kind: 'action',
    id: `copy:${key}`,
    label: `Copy ${label}`,
    icon: 'copy',
    onSelect: () => {
      read().copy?.onCopy();
    },
  });
  const id = useMenu(
    () => {
      const plain = copies.map(([key, fact]) =>
        copyItem(
          key,
          fact.copy!.label,
          () => latest.current.copies.find(([now]) => now === key)?.[1] ?? fact,
        ),
      );
      const items = facts.flatMap((fact, index): MenuItem[] => {
        const key = keys[index]!;
        const opening = openingFor(handler, fact);
        const open: MenuItem = {
          kind: 'action',
          id: key,
          label: fact.text,
          identity: fact.identity,
          disabled: typeof opening === 'string' ? opening : opening === undefined,
          onSelect: () => {
            const chosen = openingFor(latest.current.handler, now(key) ?? fact);
            if (typeof chosen === 'object') {
              chosen.open(CLICK);
            }
          },
        };
        return fact.copy === undefined
          ? [open]
          : [open, copyItem(key, fact.copy.label, () => now(key) ?? fact)];
      });
      return [...plain, ...items];
    },
    // What the menu offers: which facts, whether each opens, and its Copy. Their words are left out: a count that changes keeps the menu.
    JSON.stringify([
      copies.map(([key, fact]) => [key, fact.copy!.label]),
      ...facts.map((fact, index) => {
        const opening = openingFor(handler, fact);
        return [
          keys[index],
          typeof opening === 'object' ? true : (opening ?? false),
          fact.copy?.label,
        ];
      }),
    ]),
  );
  const name = `${String(facts.length)} more: ${facts.map((fact) => fact.text).join(', ')}`;
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.more}
      aria-label={name}
      aria-haspopup="menu"
      data-ov-fact-more=""
      {...menuTrigger(id)}
    >{`+${String(facts.length)}`}</button>
  );
}

const inMenu = (target: EventTarget | null): boolean =>
  target instanceof Element && target.closest('[data-ov-menu-portal]') !== null;

/** How wide each fact would be if nothing cut it: rounded up, so that a link a fraction of a px too wide folds. */
const naturalWidth = (fact: HTMLElement): number => {
  const text = fact.querySelector<HTMLElement>(':scope > [data-ov-clip]');
  return (
    Math.max(Math.ceil(fact.getBoundingClientRect().width), fact.scrollWidth) +
    (text === null ? 0 : Math.max(0, text.scrollWidth - text.offsetWidth))
  );
};

/** Reads the widths of the line: how many of the linked facts show, whether the line is tight, and the least room in which each fact still says something. */
function measure(
  element: HTMLElement,
  plain: number,
): { shown: number; tight: boolean; ask: number } {
  // Read with the marks off: a squeezed fact measures less than a free one, and a mark would take itself off and on again.
  element.removeAttribute('data-ov-tight');
  const facts = [...element.querySelectorAll<HTMLElement>(':scope > [data-ov-fact]')];
  const least: number[] = [];
  const linked: number[] = [];
  facts.forEach((fact, index) => {
    const width = naturalWidth(fact);
    if (index >= plain) {
      linked.push(width);
      return;
    }

    const words = fact.querySelector<HTMLElement>(':scope > [data-ov-clip]')!;
    // What stands beside the words, to the same px whether they are cut or whole: else the line folds one more at its next change, and one less at the one after.
    // A fact that is squeezed below what stands there says all of it by what it could scroll.
    const drawn =
      fact.scrollWidth > fact.clientWidth ? fact.scrollWidth : fact.getBoundingClientRect().width;
    const beside = Math.ceil(drawn - words.getBoundingClientRect().width);
    const floor = leastOf(
      words.scrollWidth === 0 ? width : beside + words.scrollWidth,
      words.scrollWidth,
      Number.parseFloat(getComputedStyle(words).fontSize),
      fact.querySelector(':scope > button') !== null,
    );
    least.push(Math.min(width, floor));
  });
  const room = Math.floor(element.getBoundingClientRect().width);
  const shown = shownLinks(least, linked, room);
  // With nothing folded there is no `+n` button to make room for.
  const tight = shown < linked.length && isTight(least, room);
  element.toggleAttribute('data-ov-tight', tight);
  const ask = least.reduce((sum, width) => sum + width, linked.length === 0 ? 0 : MORE);
  return { shown, tight, ask };
}

/**
 * The facts of the identity line, those that only say first. The linked ones that do not fit are folded into one `+n` menu: they stay drawn, out of sight and out of the flow
 * (`inert`, so no Tab stop is hidden), which keeps their widths to be measured. The line's own box has a width and a height that do not depend on what folds (the stylesheet), so one `ResizeObserver` on it cannot loop.
 *
 * After every commit the line does two things, in this order: it measures (any prop, and the provider, can change a width), and it puts the focus back if what held it is folded or gone.
 */
export function Facts({
  facts,
  onAsk,
}: {
  readonly facts: readonly PageHeaderFact[];
  /** Told the least room, in px, in which each fact still says something: where there is less they stand elsewhere, all of them. */
  readonly onAsk?: ((room: number) => void) | undefined;
}) {
  const box = useRef<HTMLSpanElement>(null);
  const handler = useLinkHandler();
  const linked = facts.filter((fact): fact is LinkedFact => fact.to !== undefined);
  const plain = facts.length - linked.length;
  const folds = linked.length > 0;
  const measured = folds || onAsk !== undefined;
  const [shown, setShown] = useState(Number.POSITIVE_INFINITY);
  const [tight, setTight] = useState(false);
  // What the last reading answered: until it is drawn, what folds in the document is of the reading before.
  const read = useRef({ shown, tight });
  const fit = useCallback(
    (element: HTMLElement) => {
      const next = measure(element, plain);
      read.current = next;
      setShown(next.shown);
      setTight(next.tight);
      onAsk?.(next.ask);
    },
    [plain, onAsk],
  );
  useLayoutEffect(() => {
    if (measured && box.current !== null) {
      fit(box.current);
    }
  }, [facts, handler, measured, fit]);
  useLayoutEffect(() => {
    const element = box.current;
    if (!measured || element === null) {
      return undefined;
    }

    // The box changes with no commit of ours, and a face that arrives after the first layout changes every width.
    const again = () => {
      fit(element);
    };
    const fonts: EventTarget | undefined = document.fonts;
    fonts?.addEventListener('loadingdone', again);
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(again);
    observer?.observe(element);
    return () => {
      fonts?.removeEventListener('loadingdone', again);
      observer?.disconnect();
    };
  }, [measured, fit]);
  // What has the focus of this line: a link, a Copy, the `+n` button. The menu of that button holds it on the button's behalf.
  const held = useRef<Element | null>(null);
  useLayoutEffect(() => {
    const element = box.current;
    const had = held.current;
    if (
      element === null ||
      had === null ||
      (folds && (read.current.shown !== shown || read.current.tight !== tight))
    ) {
      return;
    }

    const active = document.activeElement;
    if (
      had.isConnected &&
      had.closest('[data-ov-folded]') === null &&
      !had.matches('[data-ov-linked][data-ov-tight] > :not([data-ov-link]) > button')
    ) {
      // Still in the line. A reorder that moves it takes the focus from it all the same.
      if (active === document.body && had instanceof HTMLElement) {
        had.focus();
      }

      return;
    }

    if (active === had || active === document.body || inMenu(active)) {
      (
        element.querySelector<HTMLElement>(':scope > [data-ov-fact-more]') ??
        [...element.querySelectorAll('a')].at(-1) ??
        [...element.querySelectorAll('button')].at(-1)
      )?.focus();
    }
  });
  const folded = linked.slice(shown);
  const keys = keysOf(facts);
  // A tight line cuts its plain facts below their Copy buttons: those are not drawn, and the menu has them.
  const copies = tight
    ? facts.flatMap((fact, index) =>
        fact.to === undefined && fact.copy !== undefined ? [[keys[index]!, fact] as const] : [],
      )
    : [];
  const items = facts.map((fact, index) => {
    const out = index >= facts.length - folded.length;
    return (
      <span
        key={keys[index]}
        className={styles.fact}
        data-ov-fact=""
        data-ov-link={fact.to === undefined ? undefined : ''}
        data-ov-folded={out ? '' : undefined}
        inert={out}
        data-ov-code={fact.code === true ? '' : undefined}
      >
        {fact.identity !== undefined ? (
          <Avatar identity={fact.identity} size={16} />
        ) : fact.icon === undefined ? null : (
          <Icon name={fact.icon} />
        )}
        <span className={styles.factText} data-ov-clip="">
          {fact.to === undefined ? fact.text : <Link to={fact.to}>{fact.text}</Link>}
        </span>
        {fact.copy === undefined ? null : (
          <IconButton
            icon="copy"
            label={`Copy ${fact.copy.label}`}
            variant="ghost"
            onClick={fact.copy.onCopy}
          />
        )}
      </span>
    );
  });
  return (
    <span
      ref={box}
      className={styles.facts}
      data-ov-linked={folds ? '' : undefined}
      onFocus={(event) => {
        held.current = event.target;
      }}
      onBlur={(event) => {
        // WebKit blurs a button that the line stops drawing: that is no leaving, and the focus is put back after the commit.
        // A line hidden as a whole, with its page, is left: showing it again must not take the focus.
        const hidden =
          event.relatedTarget === null &&
          event.target.getClientRects().length === 0 &&
          event.currentTarget.getClientRects().length > 0;
        if (!hidden && !inMenu(event.relatedTarget)) {
          held.current = null;
        }
      }}
    >
      {items}
      {folded.length === 0 ? null : (
        <More
          key="more"
          facts={folded}
          copies={copies}
          keys={keys.slice(-folded.length)}
          handler={handler}
        />
      )}
    </span>
  );
}
