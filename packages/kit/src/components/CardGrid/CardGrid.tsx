import { toldLast } from '../../shared/toldLast';
import { memo, useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './CardGrid.module.css';

/** A titled run of the grid's items: a heading, a muted line beside it, then the cards. A group with no items draws nothing. */
export type CardGridGroup<T> = {
  /** Keys the group; stable and unique among the groups. */
  readonly id: string;
  readonly title: string;
  /** One muted line after the title ("3 connections"). */
  readonly meta?: string | undefined;
  readonly items: readonly T[];
};

/**
 * What the grid draws: the items, or the items in titled groups, and the one function that draws a card from an item. The card is a pure
 * function of its item, so a card is drawn again only when its item is another object: give the grid the same item objects while nothing
 * about them changed, and a `renderCard` that is the same function from one render to the next (a module-level function, or one the React
 * Compiler keeps), and a change to one item draws one card.
 */
export type CardGridContent<T> = {
  /** The identity of an item, stable across renders and unique in its list: it keys the item's card. */
  readonly getKey: (item: T) => string;
  /** The card of an item: a `ResourceCard`. Register no menu in it: the owning view has one, and the card names its key. */
  readonly renderCard: (item: T) => ReactNode;
  /** The level of the groups' headings: 2 for a section of a page (the page's one h1 is its header's), 3 or 4 below. The look is the same. Default 2. */
  readonly level?: 2 | 3 | 4 | undefined;
  /**
   * A card is drawn only while it is near what is seen (`renderCard` is not asked before, and the card is gone after), in a box as high as it was, so that a long collection costs what is on screen and a card can say
   * that its item is shown by being mounted. A card that holds the focus stays. Without `IntersectionObserver` every card is drawn. Keep it the same for a grid's life.
   */
  readonly nearOnly?: true | undefined;
  /** The least width of a column: 280 px, or 360 px (`wide`) for cards with content of their own beside their facts. */
  readonly size?: 'standard' | 'wide' | undefined;
  /** With `nearOnly`: told the keys of the items whose cards are drawn, when they change. Keep one function. */
  readonly onDrawnItems?: ((keys: readonly string[]) => void) | undefined;
} & (
  | { readonly items: readonly T[]; readonly groups?: undefined }
  | { readonly groups: ReadonlyArray<CardGridGroup<T>>; readonly items?: undefined }
);

export type CardGridProps<T> = {
  /** Names the list for assistive technology ("Connections"). */
  readonly label: string;
} & CardGridContent<T> &
  DataAttributes;

type RenderCard<T> = (item: T) => ReactNode;

const HEADINGS = { 2: 'h2', 3: 'h3', 4: 'h4' } as const;

type Drawn = (key: string, drawn: boolean) => void;

/** How far around what is seen a card is drawn ahead. */
const NEAR = '400px 0px';
/** How many cards are drawn before the first word of what is near, so that the first frame is not empty. */
const FIRST = 24;

function ItemImpl<T>({ item, render }: { readonly item: T; readonly render: RenderCard<T> }) {
  return (
    <li className={styles.item} data-ov-part="item">
      {render(item)}
    </li>
  );
}

function NearItemImpl<T>({
  item,
  render,
  name,
  first,
  drawn,
}: {
  readonly item: T;
  readonly render: RenderCard<T>;
  readonly name: string;
  readonly first: boolean;
  readonly drawn: Drawn;
}) {
  const box = useRef<HTMLLIElement>(null);
  const [near, setNear] = useState(() => first || typeof IntersectionObserver === 'undefined');
  // What the card was as high as when it last left.
  const [height, setHeight] = useState<number>();
  useEffect(() => {
    const element = box.current;
    if (element === null || typeof IntersectionObserver === 'undefined') {
      return undefined;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        const seen = entries.at(-1)!.isIntersecting;
        if (!seen && element.contains(document.activeElement)) {
          return;
        }

        if (!seen && element.offsetHeight > 0) {
          setHeight(element.offsetHeight);
        }

        setNear(seen);
      },
      { root: element.closest('[data-ov-scroll-region]'), rootMargin: NEAR },
    );
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, []);
  useEffect(() => {
    if (!near) {
      return undefined;
    }

    drawn(name, true);
    return () => {
      drawn(name, false);
    };
  }, [near, name, drawn]);
  return (
    <li
      ref={box}
      className={styles.item}
      data-ov-part="item"
      data-ov-away={near ? undefined : ''}
      style={{ '--_held': near || height === undefined ? undefined : `${String(height)}px` }}
    >
      {near ? render(item) : null}
    </li>
  );
}

/**
 * One card's cell. It renders again only when its own item or the render function changes: a patch to one item draws one card, a change of
 * the parent draws none (the same rule as a row of `DataTable`). The long collection is cheap to hold because each card contains the layout of
 * its body and skips it while it is far off screen (see `ResourceCard`'s stylesheet).
 */
const Item = memo(ItemImpl) as typeof ItemImpl;
const NearItem = memo(NearItemImpl) as typeof NearItemImpl;

/** Gathers what the cards say of themselves and tells it once for each batch of changes. */
function useDrawnItems(tell: ((keys: readonly string[]) => void) | undefined): Drawn {
  const keys = useRef(new Set<string>());
  const owed = useRef(false);
  const latest = useRef(tell);
  useEffect(() => {
    latest.current = tell;
  }, [tell]);
  return useCallback((key, drawn) => {
    if (drawn) {
      keys.current.add(key);
    } else {
      keys.current.delete(key);
    }

    if (!owed.current) {
      owed.current = true;
      queueMicrotask(() => {
        owed.current = false;
        const told = latest.current;
        if (told === undefined || (keys.current.size === 0 && toldLast.get(told) !== keys)) {
          return;
        }

        toldLast.set(told, keys);
        told([...keys.current]);
      });
    }
  }, []);
}

function cells<T>(
  items: readonly T[],
  getKey: (item: T) => string,
  render: RenderCard<T>,
  drawn: Drawn | undefined,
) {
  return items.map((item, index) => {
    const key = getKey(item);
    return drawn === undefined ? (
      <Item key={key} item={item} render={render} />
    ) : (
      <NearItem
        key={key}
        name={key}
        item={item}
        render={render}
        first={index < FIRST}
        drawn={drawn}
      />
    );
  });
}

function Group<T>({
  size,
  group,
  level,
  getKey,
  render,
  drawn,
}: {
  readonly size: CardGridContent<T>['size'];
  readonly drawn: Drawn | undefined;
  readonly group: CardGridGroup<T>;
  readonly level: 2 | 3 | 4;
  readonly getKey: (item: T) => string;
  readonly render: RenderCard<T>;
}) {
  const Heading = HEADINGS[level];
  const headingId = useId();
  if (group.items.length === 0) {
    return null;
  }

  return (
    <section className={styles.group} aria-labelledby={headingId} data-ov-part="group">
      <div className={styles.head}>
        <Heading id={headingId} className={styles.title}>
          {group.title}
        </Heading>
        {group.meta === undefined || group.meta === '' ? null : (
          <span className={styles.meta}>{group.meta}</span>
        )}
      </div>
      <ul className={styles.list} role="list" data-ov-size={size}>
        {cells(group.items, getKey, render, drawn)}
      </ul>
    </section>
  );
}

/**
 * A responsive grid of cards (the mock's `.resource-card-grid`): as many columns as fit at 280 px at the least, 12 px apart, the columns
 * sharing the width; one column in a box narrower than that. The cards are the items of a list, so assistive technology says how many there
 * are; with `groups` each group is a labelled section with a heading of its own (the mock's `H.section`), and the sections are 20 px apart.
 * The grid has no Tab stop and no state of its own. It draws nothing for no items.
 *
 * A long collection is held in the page, not windowed: each card's body is contained, so the browser skips the layout and the paint of the
 * ones that are far off screen. What stays is the DOM itself, about 28 elements a card (14,000 for 500 cards): window a collection of thousands
 * instead. With `nearOnly` only the cards near what is seen are drawn. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Layout
 */
export function CardGrid<T>({
  label,
  getKey,
  renderCard,
  level = 2,
  items,
  groups,
  nearOnly,
  onDrawnItems,
  size,
  ...rest
}: CardGridProps<T>) {
  const tell = useDrawnItems(onDrawnItems);
  const drawn = nearOnly === true ? tell : undefined;
  if (groups === undefined) {
    return items.length === 0 ? null : (
      <ul
        {...dataAttributes(rest)}
        className={styles.list}
        role="list"
        data-ov-size={size}
        aria-label={label}
        data-ov-part="card-grid"
      >
        {cells(items, getKey, renderCard, drawn)}
      </ul>
    );
  }

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.groups}
      role="group"
      aria-label={label}
      data-ov-part="card-grid"
    >
      {groups.map((group) => (
        <Group
          key={group.id}
          group={group}
          size={size}
          level={level}
          getKey={getKey}
          render={renderCard}
          drawn={drawn}
        />
      ))}
    </div>
  );
}
