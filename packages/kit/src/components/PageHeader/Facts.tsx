import { useCallback, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { Link, openingOf, useLinkHandler, type LinkTarget } from '../Link/Link';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { LEAST, shownLinks } from './fold';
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

/** A linked fact is the fact of its `id`, else of its target, whatever its words say now: a count that changes keeps the same link, and the focus on it. */
function keysOf(facts: readonly PageHeaderFact[]): string[] {
  const seen = new Map<string, number>();
  return facts.map((fact, index) => {
    if (fact.id !== undefined) {
      return `id:${fact.id}`;
    }

    if (fact.to === undefined) {
      return `${String(index)}:${fact.text}`;
    }

    const target = JSON.stringify(fact.to);
    const times = seen.get(target) ?? 0;
    seen.set(target, times + 1);
    return `to:${target}:${String(times)}`;
  });
}

/**
 * The button of the facts that did not fit: a menu of their links, in their order. An open menu stays while the same facts are folded, whatever their words say, and what is chosen
 * goes where the fact leads now. `lost` is set when the button goes away with the focus on it.
 */
function More({
  facts,
  keys,
  lost,
}: {
  readonly facts: readonly LinkedFact[];
  readonly keys: readonly string[];
  readonly lost: RefObject<boolean>;
}) {
  const handler = useLinkHandler();
  const button = useRef<HTMLButtonElement>(null);
  const latest = useRef({ facts, keys });
  useLayoutEffect(() => {
    latest.current = { facts, keys };
  });
  useLayoutEffect(() => {
    const element = button.current;
    return () => {
      if (document.activeElement === element) {
        lost.current = true;
      }
    };
  }, [lost]);
  const id = useMenu(
    () =>
      facts.map((fact, index): MenuItem => {
        const key = keys[index]!;
        const opening = handler === null ? undefined : openingOf(handler, fact.to);
        return {
          kind: 'action',
          id: key,
          label: fact.text,
          disabled: typeof opening === 'string' ? opening : opening === undefined,
          onSelect: () => {
            const now = latest.current.facts[latest.current.keys.indexOf(key)] ?? fact;
            const chosen = handler === null ? undefined : openingOf(handler, now.to);
            if (typeof chosen === 'object') {
              chosen.open(CLICK);
            }
          },
        };
      }),
    keys.join('\n'),
  );
  const name = `${String(facts.length)} more: ${facts.map((fact) => fact.text).join(', ')}`;
  return (
    <button
      ref={button}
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

    // A width is rounded up and the room down: a link a fraction of a px too wide folds, and is not cut.
    const drawn = [...element.querySelectorAll<HTMLElement>(':scope > [data-ov-fact]')];
    const widths = drawn.map((fact) => {
      const text = fact.querySelector<HTMLElement>(':scope > [data-ov-clip]');
      return (
        Math.ceil(fact.getBoundingClientRect().width) +
        (text === null ? 0 : Math.max(0, text.scrollWidth - text.offsetWidth))
      );
    });
    // Only a fact longer than the least it is cut to gives way: the least is no width of a short one, which would stand in a gap.
    for (const [index, fact] of drawn.slice(0, plain).entries()) {
      fact.toggleAttribute('data-ov-long', widths[index]! > LEAST);
    }

    setShown(
      shownLinks(
        widths.slice(0, plain),
        widths.slice(plain),
        Math.floor(element.getBoundingClientRect().width),
      ),
    );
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
  // A link that folds while it has the focus hands it to the button that now holds it, and a button that goes hands it to the last link.
  const lost = useRef(false);
  useLayoutEffect(() => {
    const element = box.current;
    if (lost.current) {
      lost.current = false;
      [...(element?.querySelectorAll('a') ?? [])].at(-1)?.focus();
    } else if (document.activeElement?.closest('[data-ov-folded]')?.parentElement === element) {
      element?.querySelector<HTMLElement>(':scope > [data-ov-fact-more]')?.focus();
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
      {folded.length === 0 ? null : (
        <More key="more" facts={folded} keys={keys.slice(-folded.length)} lost={lost} />
      )}
    </span>
  );
}
