import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { Link, openingOf, useLinkHandler, type LinkTarget } from '../Link/Link';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { shownLinks } from './fold';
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

/** A linked fact is the fact of its target, whatever its words say now: a count that changes keeps the same link, and the focus on it. */
function keysOf(facts: readonly PageHeaderFact[]): string[] {
  const seen = new Map<string, number>();
  return facts.map((fact, index) => {
    if (fact.to === undefined) {
      return `${String(index)}:${fact.text}`;
    }

    const target = JSON.stringify(fact.to);
    const times = seen.get(target) ?? 0;
    seen.set(target, times + 1);
    return `to:${target}:${String(times)}`;
  });
}

/** The button of the facts that did not fit: a menu of their links, in their order. */
function More({ facts }: { readonly facts: readonly LinkedFact[] }) {
  const handler = useLinkHandler();
  const id = useMenu(
    () =>
      facts.map((fact, index): MenuItem => {
        const opening = handler === null ? undefined : openingOf(handler, fact.to);
        return {
          kind: 'action',
          id: `fact:${String(index)}`,
          label: fact.text,
          disabled: typeof opening === 'string' ? opening : opening === undefined,
          onSelect: () => {
            if (typeof opening === 'object') {
              opening.open(CLICK);
            }
          },
        };
      }),
    facts.map((fact) => fact.text).join('\n'),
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

/**
 * The facts of the identity line, those that only say first. The linked ones that do not fit are folded into one `+n` menu: they stay drawn, out of sight and out of the flow
 * (`inert`, so no Tab stop is hidden), which keeps their widths to be measured. The line's own box does not depend on what folds, so one `ResizeObserver` on it cannot loop.
 */
export function Facts({ facts }: { readonly facts: readonly PageHeaderFact[] }) {
  const box = useRef<HTMLSpanElement>(null);
  const linked = facts.filter((fact): fact is LinkedFact => fact.to !== undefined);
  const plain = facts.length - linked.length;
  const [shown, setShown] = useState(Number.POSITIVE_INFINITY);
  const measure = useCallback(() => {
    const element = box.current;
    if (element === null) {
      return;
    }

    const widths = Array.from(
      element.querySelectorAll<HTMLElement>(':scope > [data-ov-fact]'),
      (fact) => {
        const text = fact.querySelector<HTMLElement>(':scope > [data-ov-clip]');
        return (
          fact.offsetWidth + (text === null ? 0 : Math.max(0, text.scrollWidth - text.offsetWidth))
        );
      },
    );
    setShown(shownLinks(widths.slice(0, plain), widths.slice(plain), element.clientWidth));
  }, [plain]);
  const words = facts.map((fact) => fact.text).join('\n');
  const folds = linked.length > 0;
  useLayoutEffect(() => {
    if (folds) {
      measure();
    }
  }, [folds, words, measure]);
  useLayoutEffect(() => {
    const element = box.current;
    if (!folds || element === null) {
      return undefined;
    }

    // A face that arrives after the first layout changes every width.
    const fonts: EventTarget | undefined = document.fonts;
    fonts?.addEventListener('loadingdone', measure);
    const observer =
      typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
    observer?.observe(element);
    return () => {
      fonts?.removeEventListener('loadingdone', measure);
      observer?.disconnect();
    };
  }, [folds, measure]);
  const folded = linked.slice(shown);
  // A link that folds while it has the focus hands it to the button that now holds it.
  useLayoutEffect(() => {
    if (document.activeElement?.closest('[data-ov-folded]')?.parentElement === box.current) {
      box.current?.querySelector<HTMLElement>(':scope > [data-ov-fact-more]')?.focus();
    }
  }, [folded.length]);
  const keys = keysOf(facts);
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
        data-ov-mono={fact.mono === true ? '' : undefined}
      >
        {fact.icon === undefined ? null : <Icon name={fact.icon} />}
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
    <span ref={box} className={styles.facts} data-ov-linked={folds ? '' : undefined}>
      {items}
      {folded.length === 0 ? null : <More key="more" facts={folded} />}
    </span>
  );
}
