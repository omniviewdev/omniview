import { Button, Popover, SectionCard, Stack } from '@omniviewdev/kit';
import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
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

/** What the lane above the list needs for a button of each part that there can be, and for what needs the person and one button for the others: the field at its least, the grouping, the menu and the gaps are in both. */
const EACH = 24 + 432 + 450;
const TWO = 24 + 432 + 170;
/** So much more has the field where there is room. */
const FIELD = 100;

/** What the page has room for: the parts in a column, how many columns leave the list, and which parts have a button of their own: each, what needs the person (`first`), or none. `snug`: the field is at its least. */
type Room = {
  readonly wide: boolean;
  readonly gone: number;
  /** The text size, 1 for 100 %. */
  readonly scale: number;
  readonly own: 'each' | 'first' | 'none';
  readonly snug: boolean;
};

function roomIn(width: number): Room {
  const scale = Number(document.documentElement.getAttribute('data-ov-text-size') ?? 100) / 100;
  const wide = width >= LIST + COLUMN;
  const list = wide ? width - COLUMN : width;
  const own = width >= EACH ? 'each' : width >= TWO ? 'first' : 'none';
  return {
    wide,
    gone: leastOf(scale).filter((least) => list < least).length,
    scale,
    own,
    snug: !wide && width < FIELD + (own === 'each' ? EACH : TWO),
  };
}

const ALL: Room = { wide: true, gone: 0, scale: 1, own: 'each', snug: false };

/** The room of the page. It is drawn again only for another form, and one that is not laid out has room for all. */
export function useRoom(page: RefObject<HTMLElement | null>, onHidden: () => void): Room {
  const [room, setRoom] = useState(ALL);
  const hidden = useRef(onHidden);
  useLayoutEffect(() => {
    hidden.current = onHidden;
  });
  useLayoutEffect(() => {
    const element = page.current!;
    let drawn = ALL;
    const measure = (): void => {
      const { clientWidth } = element;
      const next = roomIn(clientWidth);
      // A page that is hidden for now comes back as it was.
      if (clientWidth === 0) {
        hidden.current();
      } else if (
        drawn.wide !== next.wide ||
        drawn.gone !== next.gone ||
        drawn.scale !== next.scale ||
        drawn.own !== next.own ||
        drawn.snug !== next.snug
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

/** What needs the person. It stands first, and is the last to lose a button of its own. */
export const NEEDS_YOU = 'host/needs-you';

/** The parts as buttons, those without one of their own behind one that says how much needs the person. */
export function PartButtons({
  parts,
  own,
}: {
  readonly parts: readonly HomePart[];
  readonly own: Room['own'];
}) {
  const alone =
    own === 'each' ? parts : own === 'first' && parts[0]?.id === NEEDS_YOU ? [parts[0]] : [];
  const others = parts.filter((part) => !alone.includes(part));
  const count = others.find(({ id }) => id === NEEDS_YOU)?.count;
  return (
    <>
      {alone.map((part) => (
        <Popover
          key={part.id}
          label={part.title}
          face={[part.face ?? part.title, part.count]
            .filter((word) => word !== undefined)
            .join(' ')}
          data-home-part="part"
        >
          <div data-home-part="opened">
            <Guarded part={part} />
          </div>
        </Popover>
      ))}
      {others.length === 0 ? null : (
        <Popover
          key="more"
          label="More"
          description={
            count === undefined
              ? undefined
              : `${String(count)} ${count === 1 ? 'needs' : 'need'} you`
          }
          face={count === undefined ? 'More' : `More ${String(count)}`}
          data-home-part="part"
        >
          <div data-home-part="opened">
            <Stack gap={12}>
              <PartsColumn parts={others} />
            </Stack>
          </div>
        </Popover>
      )}
    </>
  );
}

/** The parts in the order in which they came: one that comes, or comes back, goes last, and none that stands moves. What needs the person goes first as soon as the pointer is not where something would leave from under it. */
export function useStanding(parts: readonly HomePart[], isPointed: boolean): readonly HomePart[] {
  const [order, setOrder] = useState<readonly string[]>([]);
  const there = new Map(parts.map((part) => [part.id, part]));
  const kept = order.filter((id) => there.has(id));
  const came = [...kept, ...[...there.keys()].filter((id) => !kept.includes(id))];
  const next =
    isPointed || !there.has(NEEDS_YOU)
      ? came
      : [NEEDS_YOU, ...came.filter((id) => id !== NEEDS_YOU)];
  if (next.length !== order.length || next.some((id, at) => id !== order[at])) {
    setOrder(next);
  }

  return next.map((id) => there.get(id)!);
}
