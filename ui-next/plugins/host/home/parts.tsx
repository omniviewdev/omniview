import { Button, Popover, SectionCard, Stack } from '@omniviewdev/kit';
import { useLayoutEffect, useState, type ReactNode, type RefObject } from 'react';
import { PlacementBoundary } from '../../../page/PlacementBoundary';

// The parts of Home beside its list. A part has data of its own and fails by itself. It stands in the column beside the list where the page has room for both, and else is a button above the list that opens the same part.

export type HomePart = {
  readonly id: string;
  readonly title: string;
  /** What its button says, where that is shorter. */
  readonly face?: string | undefined;
  /** How many things are in it, for its button. */
  readonly count?: number | undefined;
  /** What it draws, its heading with it. */
  readonly body: ReactNode;
};

/** The least that the list keeps, and the column beside it with the gap between them. */
const LIST = 960;
const COLUMN = 300 + 12;
/** The width of the column of the environments: its words are not cut, and grow with the text size (`Plate.module.css`). */
export const environmentWidth = (scale: number): number => Math.ceil(24 + 120 * scale);

/** What the details of a connection need to stand whole. */
export const detailsWidth = (scale: number): number => Math.ceil(24 + 192 * scale);

/** What the list needs for the boxes and the menus, a name of 28 characters, its details whole and its state. */
const needs = (scale: number): number =>
  96 + Math.ceil(92 + 208 * scale) + detailsWidth(scale) + 150;

/** The least for each form of the list. Where it has less, when a connection was opened leaves first, then its app, then its environment, for the name is what a person looks for. The environment stands beside the name then, which gives way to it and to the details, down to 50 px less. */
function leastOf(scale: number): readonly number[] {
  const whole = needs(scale) + environmentWidth(scale);
  return [whole + 112 + 128, whole + 112, whole, needs(scale) - 50];
}

/** What the page has room for: the parts in a column, and how many columns the list does without. */
type Room = {
  readonly wide: boolean;
  readonly gone: number;
  /** The text size, 1 for 100 %. */
  readonly scale: number;
};

function roomIn(width: number): Room {
  const scale = Number(document.documentElement.getAttribute('data-ov-text-size') ?? 100) / 100;
  const wide = width >= LIST + COLUMN;
  const list = wide ? width - COLUMN : width;
  return { wide, gone: leastOf(scale).filter((least) => list < least).length, scale };
}

const ALL: Room = { wide: true, gone: 0, scale: 1 };

/** The room of the page. It is drawn again only for another form, and one that is not laid out has room for all. */
export function useRoom(page: RefObject<HTMLElement | null>): Room {
  const [room, setRoom] = useState(ALL);
  useLayoutEffect(() => {
    const element = page.current!;
    let drawn = ALL;
    const measure = (): void => {
      const { clientWidth } = element;
      const next = roomIn(clientWidth);
      // A page that is hidden for now comes back as it was.
      if (
        clientWidth > 0 &&
        (drawn.wide !== next.wide || drawn.gone !== next.gone || drawn.scale !== next.scale)
      ) {
        drawn = next;
        setRoom(next);
      }
    };

    measure();
    // In a frame of its own: another form of the page resizes what else is observed.
    let frame = 0;
    const sized = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(measure);
    });
    sized.observe(element);
    const texts = new MutationObserver(measure);
    texts.observe(document.documentElement, { attributeFilter: ['data-ov-text-size'] });
    return () => {
      cancelAnimationFrame(frame);
      sized.disconnect();
      texts.disconnect();
    };
  }, [page]);
  return room;
}

function Guarded({ part: { title, id, body } }: { readonly part: HomePart }) {
  return (
    <PlacementBoundary
      placement={`Home's ${id}`}
      fallback={(retry) => (
        <section aria-label={title}>
          <SectionCard title={title}>
            <Stack pad={12} align="start">
              <Button size="compact" icon="rotate-cw" description={title} onClick={retry}>
                Retry
              </Button>
            </Stack>
          </SectionCard>
        </section>
      )}
    >
      {body}
    </PlacementBoundary>
  );
}

export const PartsColumn = ({ parts }: { readonly parts: readonly HomePart[] }): ReactNode =>
  parts.map((part) => <Guarded key={part.id} part={part} />);

/** The parts as buttons. One that comes late stands after those that are there. */
export function PartButtons({ parts }: { readonly parts: readonly HomePart[] }) {
  return parts.map((part) => (
    <Popover
      key={part.id}
      label={part.title}
      face={[part.face ?? part.title, part.count].filter((word) => word !== undefined).join(' ')}
      data-home-part="part"
    >
      <Guarded part={part} />
    </Popover>
  ));
}

/** The parts in the order in which they came: one that comes, or comes back, goes last, and none that stands moves. */
export function useStanding(parts: readonly HomePart[]): readonly HomePart[] {
  const [order, setOrder] = useState<readonly string[]>([]);
  const there = new Map(parts.map((part) => [part.id, part]));
  const kept = order.filter((id) => there.has(id));
  const next = [...kept, ...[...there.keys()].filter((id) => !kept.includes(id))];
  if (next.length !== order.length || next.some((id, at) => id !== order[at])) {
    setOrder(next);
  }

  return next.map((id) => there.get(id)!);
}
