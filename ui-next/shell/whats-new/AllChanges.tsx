import { EmptyState, Icon, SearchField, SectionCard, Text } from '@omniviewdev/kit';
import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import type { Change, Kind, Release } from './core/types';
import { countsOf } from './core/view';
import { ChangeRows, iconOf, KindBar, type ChangeTools } from './parts';
import { TONE } from './words';
import styles from './whatsNew.module.css';

type Areas = Release['areas'];

const byArea = (
  changes: readonly Change[],
): ReadonlyArray<readonly [string, readonly Change[]]> => {
  const areas = new Map<string, Change[]>();
  for (const change of changes) {
    areas.set(change.area, [...(areas.get(change.area) ?? []), change]);
  }

  return [...areas].sort(([, a], [, b]) => b.length - a.length);
};

/** The pane that scrolls around `inside`, or the window where none does. */
function usePane(inside: RefObject<HTMLElement | null>) {
  const [height, setHeight] = useState<number | undefined>(undefined);
  const pane = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    let at = inside.current?.parentElement ?? null;
    while (at !== null && !/auto|scroll/u.test(getComputedStyle(at).overflowY)) {
      at = at.parentElement;
    }

    pane.current = at;
    if (at === null) {
      return undefined;
    }

    const { current } = pane;
    const size = new ResizeObserver(() => {
      setHeight(current?.clientHeight);
    });
    size.observe(at);
    return () => {
      size.disconnect();
    };
  }, [inside]);
  return {
    height,
    bottom: () => pane.current?.getBoundingClientRect().bottom ?? window.innerHeight,
    /** Scrolls the pane alone: `scrollIntoView` moves everything around it too, and with it the bar of the window. */
    toTop: (element: HTMLElement) => {
      const { current } = pane;
      current?.scrollBy({
        top: element.getBoundingClientRect().top - current.getBoundingClientRect().top,
      });
    },
  };
}

/** Every change, by area, with the ways to narrow them: a kind on the bar, an area, words. */
export function AllChanges({
  changes,
  folded,
  areas,
  children,
  opener,
  onEnlarge,
}: ChangeTools & {
  readonly changes: readonly Change[];
  readonly folded: readonly Change[];
  readonly areas: Areas;
  /** Stands after the areas while nothing is narrowed. */
  readonly children?: ReactNode;
}) {
  const [kind, setKind] = useState<Kind | null>(null);
  const [area, setArea] = useState<string | null>(null);
  const [query, setQuery] = useState('');
  const list = useRef<HTMLDivElement | null>(null);
  const nav = useRef<HTMLElement | null>(null);
  const pane = usePane(list);
  // Down to the end of what is in view: a page that ends above it would jump under the pointer.
  const [room, setRoom] = useState(0);
  const words = query.trim().toLowerCase();
  const labelOf = (id: string): string => areas[id]?.label ?? id;
  const shown = changes.filter(
    (change) =>
      (kind === null || change.kind === kind) &&
      (area === null || change.area === area) &&
      (words === '' ||
        `${change.title} ${change.text} ${labelOf(change.area)}`.toLowerCase().includes(words)),
  );
  const isWhole = kind === null && area === null && words === '';
  const measure = (): void => {
    if (list.current !== null) {
      const { top } = list.current.getBoundingClientRect();
      setRoom(Math.min(list.current.offsetHeight, Math.max(0, pane.bottom() - top)));
    }
  };
  // The areas stay in view while the page is scrolled, and what they choose would start far above it.
  const reach = (): void => {
    const { current } = list;
    if (
      current !== null &&
      (nav.current?.getBoundingClientRect().top ?? 0) > current.getBoundingClientRect().top + 1
    ) {
      pane.toTop(current);
    }
  };
  // A feature that came and went is no news to anybody.
  const fixes = folded.filter((change) => change.kind === 'fixed');
  return (
    <section className={styles.all} aria-label="All changes">
      <div className={styles.lane}>
        <Text as="h3" variant="title">
          {changes.length === 1 ? '1 change' : `${changes.length} changes`}
        </Text>
        <span className={styles.find}>
          <SearchField
            label="Search changes"
            placeholder="Search"
            value={query}
            onValueChange={(value) => {
              measure();
              setQuery(value);
            }}
          />
        </span>
      </div>
      <KindBar
        changes={changes}
        selected={kind}
        onSelect={(id) => {
          measure();
          setKind(id === kind ? null : (id as Kind));
        }}
      />
      <div className={styles.split}>
        <nav
          ref={nav}
          className={styles.areas}
          aria-label="Areas"
          style={{ '--_pane': pane.height === undefined ? undefined : `${pane.height}px` }}
        >
          <ul>
            {byArea(changes).map(([id, inside]) => (
              <li key={id}>
                <button
                  type="button"
                  aria-pressed={area === id}
                  onClick={() => {
                    reach();
                    measure();
                    setArea(area === id ? null : id);
                  }}
                >
                  <Icon name={iconOf(areas[id]?.icon)} />
                  <span className={styles.label} data-ov-clip>
                    {labelOf(id)}
                  </span>
                  <span className={styles.mix} aria-hidden="true">
                    {countsOf(inside).map(([part, count]) => (
                      <i key={part} data-tone={TONE[part]} style={{ '--_share': count }} />
                    ))}
                  </span>
                  <span className={styles.count}>{inside.length}</span>
                </button>
              </li>
            ))}
          </ul>
        </nav>
        <div
          ref={list}
          className={styles.stack}
          style={{ '--_room': isWhole ? undefined : `${room}px` }}
        >
          {byArea(shown).map(([id, inside]) => (
            <SectionCard
              key={id}
              title={labelOf(id)}
              level={3}
              count={inside.length}
              mark={{ icon: iconOf(areas[id]?.icon) }}
            >
              <ChangeRows changes={inside} opener={opener} onEnlarge={onEnlarge} />
            </SectionCard>
          ))}
          {shown.length === 0 ? <EmptyState compact icon="search" title="No matches" /> : null}
          {isWhole && fixes.length > 0 ? (
            <SectionCard
              title="Fixes to new features"
              level={3}
              count={fixes.length}
              collapse={{ defaultOpen: false }}
            >
              <ul className={styles.plain}>
                {fixes.map(({ id, title }) => (
                  <li key={id}>{title}</li>
                ))}
              </ul>
            </SectionCard>
          ) : null}
          {isWhole ? children : null}
        </div>
      </div>
    </section>
  );
}
