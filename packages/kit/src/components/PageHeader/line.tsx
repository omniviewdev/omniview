import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
  type RefObject,
} from 'react';
import { createPortal } from 'react-dom';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { addListener } from '../../shared/listen';
import { useMeasure, watchSizes } from '../../shared/useMeasure';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { menuTrigger, useMenu } from '../Menu';
import { EllipsisName } from '../MiddleEllipsis/MiddleEllipsis';
import { StatusMark } from '../Status';
import { Facts } from './Facts';
import type { PageHeaderCrumb, PageHeaderFact, PageHeaderState } from './PageHeader';
import styles from './line.module.css';
import { besideWork, roomOver, useTabsPlaced } from './tabsUnder';

type SeatName = 'start' | 'facts' | 'end' | 'lead';

/** The places that a frame offers the header above its content. Each is an element of its own that the frame puts into its line: it is there before the frame is drawn, so the header's parts stand in it from the first commit. */
type Seats = {
  readonly at: Readonly<Record<SeatName, HTMLElement>>;
  /** The line has the name of the page: elsewhere the tab says it, and the heading is read and not drawn. */
  readonly named: boolean;
  readonly hold: Hold;
};

/** Who has the seats: the first header that is there. */
type Hold = {
  readonly holder: () => symbol | undefined;
  readonly take: (header: symbol) => void;
  readonly leave: (header: symbol) => void;
  readonly subscribe: (listener: () => void) => () => void;
};

/** What the host puts into the line of each page; `null` where a header is whole. */
type Line = { readonly before: ReactNode; readonly said: string | undefined };

const Lined = createContext<Line | null>(null);
const FrameSeats = createContext<Seats | null>(null);

/**
 * Under it the header of a page (a `PageHeader` of level 1) is one line with what the page has there: the end of the toolbar of a `DataView`, the line of the tabs of a `ViewFrame`, and else a line of its own.
 * A host puts it around a page. A sheet, an inspector panel and a header of another level are as without it.
 */
export function PageLineProvider({
  before,
  said,
  children,
}: {
  /** What a list is read in (a choice of group): first in the line of a `DataView`, and in another line before the commands. */
  readonly before?: ReactNode;
  /** What the window says above the page already (the name of the place). A page whose title is this name is not named again: its heading is read and not drawn. */
  readonly said?: string | undefined;
  readonly children?: ReactNode;
}) {
  const line = useMemo(() => ({ before, said }), [before, said]);
  return (
    <Lined value={line}>
      <FrameSeats value={null}>{children}</FrameSeats>
    </Lined>
  );
}

/** Around what stands over a page or beside it: its headers are whole. */
export function NoPageLine({ children }: { readonly children?: ReactNode }) {
  return <Lined value={null}>{children}</Lined>;
}

const seat = () => {
  const element = document.createElement('div');
  element.className = styles.seat ?? '';
  return element;
};

function newSeats(): Omit<Seats, 'named'> {
  let taken: symbol | undefined;
  const heard = new Set<() => void>();
  const give = (header: symbol | undefined) => {
    taken = header;
    for (const listener of heard) {
      listener();
    }
  };
  return {
    at: { start: seat(), facts: seat(), end: seat(), lead: seat() },
    hold: {
      holder: () => taken,
      take: (header) => {
        if (taken === undefined) {
          give(header);
        }
      },
      leave: (header) => {
        if (taken === header) {
          give(undefined);
        }
      },
      subscribe: (listener) => addListener(heard, listener),
    },
  };
}

/**
 * The seats of a frame under a `PageLineProvider`; `null` where the frame is drawn as ever.
 * The frame has them whether a header is there or not, so that nothing in it is made anew when one comes or goes: only `held` changes, and with it how the frame looks.
 */
export function useFrameSeats(named: boolean): {
  readonly seats: Seats | null;
  /** A page's header is in the seats. One of the page's own making takes none, and the frame looks as ever. */
  readonly held: boolean;
} {
  const on = useContext(Lined) !== null;
  const own = useMemo(() => (on ? newSeats() : null), [on]);
  const [held, setHeld] = useState(false);
  // A header takes the seats in its own layout effect, which runs before this one: the frame is right before the first paint.
  useLayoutEffect(() => {
    // Where no window asks for a line nothing is set, not even to what it is: React draws a frame a second time for that, at its next change.
    if (own === null) {
      return undefined;
    }

    const read = () => {
      setHeld(own.hold.holder() !== undefined);
    };
    read();
    return own.hold.subscribe(read);
  }, [own]);
  return {
    seats: useMemo(() => own && { ...own, named }, [own, named]),
    held: own !== null && held,
  };
}

/** What a frame draws itself in under a `PageLineProvider`, always: its seats are for the header it was given and for a header in its content that waits for them. A frame with no header offers none, and one in its content is where it would be without the frame. */
export function Seated({
  seats,
  offered,
  children,
}: {
  readonly seats: Seats | null;
  readonly offered: boolean;
  readonly children: ReactNode;
}) {
  const outer = useContext(FrameSeats);
  return <FrameSeats value={offered ? seats : outer}>{children}</FrameSeats>;
}

/** What the host puts first in the line of a list. */
export function BeforeList() {
  const before = useContext(Lined)?.before ?? null;
  return before === null ? null : <div className={styles.before}>{before}</div>;
}

/** The place of one seat in a frame's line. */
export function Seat({ seats, name }: { readonly seats: Seats; readonly name: SeatName }) {
  const host = seats.at[name];
  const put = useCallback(
    (place: HTMLDivElement | null) => {
      place?.append(host);
    },
    [host],
  );
  return <div ref={put} className={styles[name]} data-ov-line-seat={name} />;
}

const NEVER = () => () => undefined;

export type LinePlace = { readonly seats: Seats | null };

/** Where this header is a line: in the seats of its frame, or (`seats: null`) in one that it draws. `undefined`: the header is drawn whole. */
export function useLinePlace(level: number): LinePlace | undefined {
  const lined = useContext(Lined) !== null && level === 1;
  const seats = useContext(FrameSeats);
  const [me] = useState(() => Symbol('header'));
  const hold = seats?.hold;
  const holder = useSyncExternalStore(
    hold?.subscribe ?? NEVER,
    () => hold?.holder(),
    () => undefined,
  );
  // Taken before the paint: a second header is never seen in the seats of the first.
  useLayoutEffect(() => {
    if (lined) {
      hold?.take(me);
    }
  }, [lined, hold, me, holder]);
  useLayoutEffect(
    () => () => {
      hold?.leave(me);
    },
    [lined, hold, me],
  );
  const late = lined && holder !== undefined && holder !== me;
  useEffect(() => {
    if (late) {
      console.error('Two page headers (level 1) are in one frame: the second is drawn whole.');
    }
  }, [late]);
  return useMemo(() => (lined && !late ? { seats } : undefined), [lined, late, seats]);
}

/** The room that the facts ask for in the line, in px. With less they are under it. */
const FACTS_ROOM = 200;
const NO_ROOM = 1;

/** What the line leaves the facts: their place takes the rest of it, whatever they say, so where they stand does not change what is read. */
const roomOf = (element: Element): number =>
  element.getClientRects().length === 0
    ? 0
    : Math.max(NO_ROOM, element.getBoundingClientRect().width);

/** The end of a name that stays when the name is cut: two names are often the same but for their end. */
const TAIL = 8;

function Name({ title }: { readonly title: string }) {
  return Array.from(title).length <= TAIL * 2 ? (
    <span className={styles.head}>{title}</span>
  ) : (
    <EllipsisName tail={TAIL}>{title}</EllipsisName>
  );
}

/** The way back: the page above, as a button before the name, and those above it in a menu. */
function Way({ path }: { readonly path: readonly PageHeaderCrumb[] }) {
  const above = path.slice(0, -1);
  const last = above.at(-1);
  const others = above.slice(0, -1);
  const menu = useMenu(
    others.map((crumb, index) => ({
      kind: 'action' as const,
      id: `${String(index)}:${crumb.label}`,
      label: crumb.label,
      identity: crumb.identity,
      disabled: crumb.onSelect === undefined,
      onSelect: () => {
        crumb.onSelect?.();
      },
    })),
  );
  return last === undefined ? null : (
    <nav className={styles.way} aria-label="Breadcrumb">
      {others.length === 0 ? null : (
        <>
          <IconButton
            {...menuTrigger(menu)}
            icon="ellipsis"
            variant="ghost"
            label="Pages above"
            data-ov-tip="Pages above"
          />
          <Icon name="chevron-right" size={12} />
        </>
      )}
      {last.onSelect === undefined ? (
        <span className={styles.above}>{last.label}</span>
      ) : (
        <button type="button" tabIndex={0} className={styles.above} onClick={last.onSelect}>
          {last.label}
        </button>
      )}
      <Icon name="chevron-right" size={12} />
    </nav>
  );
}

/** The work that a command started. It has the focus that the command had, and gives it back: it is focused as a whole, beside its record and not in it, as a record that ended does not clear while the focus is in it. */
function Work({
  passedRef,
  label,
  over,
  children,
}: {
  /** Set as it goes: whether it had the focus. */
  readonly passedRef: RefObject<boolean>;
  readonly label: string;
  readonly over: boolean;
  readonly children: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [room, setRoom] = useState(0);
  useLayoutEffect(() => {
    const element = box.current;
    // The commands are out of reach since this commit, and the one with the focus has it until the next frame.
    if (element?.previousElementSibling?.contains(element.ownerDocument.activeElement) === true) {
      element.focus({ preventScroll: true });
    }

    // Before the element leaves the document.
    return () => {
      passedRef.current = element?.contains(element.ownerDocument.activeElement) === true;
    };
  }, [passedRef]);
  useLayoutEffect(() => {
    if (!over || box.current === null) {
      return undefined;
    }

    const read = () => {
      setRoom(roomOver(box.current));
    };
    read();
    return watchSizes(besideWork(box.current), read);
  });
  return (
    <div
      ref={box}
      className={over ? styles.over : styles.operation}
      style={{ '--_room': `${String(room)}px` }}
      role="group"
      aria-label={label}
      tabIndex={-1}
    >
      {children}
    </div>
  );
}

/**
 * The commands, and in their place for a while the work that one of them started. The focus goes from the one to the other instead of to nothing.
 * In a line with the name of its page (`over`) the commands keep their room and the work lies over it, and over the facts beside it where it says more: the line is as it was before, and so is the page under it.
 */
export function Turn({
  over,
  slot,
  work,
  children,
}: {
  readonly over: boolean;
  /** Work can come here: it has the room of a few words at all times. */
  readonly slot: boolean;
  readonly work: { readonly label: string; readonly view: ReactNode } | undefined;
  readonly children: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null);
  const passed = useRef(false);
  const runs = work !== undefined;
  useLayoutEffect(() => {
    if (!runs && passed.current) {
      box.current?.querySelector('button')?.focus({ preventScroll: true });
    }

    passed.current = false;
  }, [runs]);
  return (
    <div className={over ? styles.turn : styles.flat} data-ov-slot={slot ? '' : undefined}>
      <div
        ref={box}
        className={styles.flat}
        data-ov-away={runs ? '' : undefined}
        inert={runs}
        aria-hidden={runs ? true : undefined}
      >
        {children}
      </div>
      {work === undefined ? null : (
        <Work passedRef={passed} label={work.label} over={over}>
          {work.view}
        </Work>
      )}
    </div>
  );
}

export type HeaderLineProps = {
  readonly place: LinePlace;
  readonly attributes: DataAttributes;
  readonly title: string;
  readonly subtitle: string | undefined;
  readonly note: string | undefined;
  readonly path: readonly PageHeaderCrumb[] | undefined;
  readonly state: PageHeaderState | undefined;
  readonly facts: readonly PageHeaderFact[];
  /** The commands, and what stands with them. */
  readonly end: ReactNode;
  /** The outcome of an operation that the person must see. */
  readonly outcome: ReactNode;
};

/** The header of a page as a line: what it says and offers, each part in its seat. */
export function HeaderLine({
  place: { seats },
  attributes,
  title,
  subtitle,
  note,
  path,
  state,
  facts: said,
  end: commands,
  outcome,
}: HeaderLineProps) {
  const own = useRef<HTMLDivElement>(null);
  const seated = useRef<Element | null>(null);
  // The place of a frame's seat is known once the frame is drawn, which is after this header.
  useLayoutEffect(() => {
    seated.current = seats === null ? own.current : seats.at.facts.parentElement;
  });
  useTabsPlaced(seats?.at.end);
  const room = useMeasure(seated, roomOf, FACTS_ROOM);
  const named = seats === null || seats.named;
  const end = (
    <>
      {named ? <BeforeList /> : null}
      {commands}
    </>
  );
  const shown = useContext(Lined)?.said !== title && named;
  const heading = (
    <h1 className={shown ? styles.title : styles.unseen} tabIndex={-1} aria-label={title}>
      <span className={styles.drawn}>
        <Name title={title} />
      </span>
    </h1>
  );
  const way = path === undefined || path.length < 2 ? null : <Way path={path} />;
  const says =
    state === undefined ? null : (
      <span className={styles.state} role="img" aria-label={state.label} data-ov-tip={state.label}>
        <StatusMark role={state.role} />
      </span>
    );
  // Facts are never cut to nothing: with less room than they ask for all of them are under the line.
  const [ask, setAsk] = useState(FACTS_ROOM);
  const facts = said.length === 0 ? null : <Facts facts={said} onAsk={setAsk} />;
  const inLine = named && room >= Math.max(FACTS_ROOM, ask);
  // A place that is empty is none and takes no room: one whose facts are under the line says that it is still measured.
  const waits = facts === null ? null : <span hidden />;
  const words = [subtitle, note].filter((text) => text !== undefined && text.trim() !== '');
  const about = named ? null : (
    <>
      {way}
      {says}
    </>
  );
  const under = (named ? false : way !== null || says !== null) || (facts !== null && !inLine);
  const lead =
    under || words.length > 0 || outcome !== null ? (
      <div className={styles.about}>
        {under ? (
          <div className={styles.row}>
            {about}
            {inLine ? null : facts}
          </div>
        ) : null}
        {words.map((text) => (
          <p key={text} className={styles.words}>
            {text}
          </p>
        ))}
        {outcome}
      </div>
    ) : null;
  const start = named ? (
    <>
      {way}
      {says}
      {heading}
    </>
  ) : null;

  if (seats === null) {
    return (
      <header {...dataAttributes(attributes)} className={styles.own} data-ov-line="own">
        <div className={styles.line} data-ov-part="page-line">
          <div className={styles.start}>{start}</div>
          <div ref={own} className={styles.facts}>
            {inLine ? facts : waits}
          </div>
          <div className={styles.end}>{end}</div>
        </div>
        {lead}
      </header>
    );
  }

  return (
    <div {...dataAttributes(attributes)} className={styles.away} data-ov-line="">
      {named ? null : heading}
      {createPortal(start, seats.at.start)}
      {createPortal(inLine ? facts : waits, seats.at.facts)}
      {createPortal(end, seats.at.end)}
      {createPortal(lead, seats.at.lead)}
    </div>
  );
}
