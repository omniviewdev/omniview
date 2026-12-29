import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { addListener } from '../../shared/listen';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { menuTrigger, useMenu } from '../Menu';
import { StatusMark } from '../Status';
import type { PageHeaderCrumb, PageHeaderState } from './PageHeader';
import styles from './line.module.css';

type SeatName = 'start' | 'facts' | 'end' | 'lead';

/** The places that a frame offers the header above its content. Each is an element of its own that the frame puts into its line: it is there before the frame is drawn, so the header's parts stand in it from the first commit. */
type Seats = {
  readonly at: Readonly<Record<SeatName, HTMLElement>>;
  /** The line has the name of the page: elsewhere the tab says it, and the heading is read and not drawn. */
  readonly named: boolean;
  /** The header that has the seats: the first that is there. */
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
  /** What a list is read in (a choice of namespace): first in the line of a `DataView`, and in another line before the commands. */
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

/** The seats of a frame that has a header, under a `PageLineProvider`; `null` where the frame is drawn as ever. */
export function useFrameSeats(named: boolean, offered: boolean): Seats | null {
  const on = useContext(Lined) !== null && offered;
  return useMemo(() => {
    if (!on) {
      return null;
    }

    const seat = () => {
      const element = document.createElement('div');
      element.className = styles.seat ?? '';
      return element;
    };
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
      named,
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
    };
  }, [on, named]);
}

/** What a frame draws itself and its content in. */
export const SeatsProvider = FrameSeats;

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
  const holder = useSyncExternalStore(seats?.subscribe ?? NEVER, () => seats?.holder());
  // Taken before the paint: a second header is never seen in the seats of the first.
  useLayoutEffect(() => {
    if (lined) {
      seats?.take(me);
    }
  }, [lined, seats, me, holder]);
  useLayoutEffect(
    () => () => {
      seats?.leave(me);
    },
    [lined, seats, me],
  );
  const late = lined && holder !== undefined && holder !== me;
  useEffect(() => {
    if (late) {
      console.error('Two page headers (level 1) are in one frame: the second is drawn whole.');
    }
  }, [late]);
  return useMemo(() => (lined && !late ? { seats } : undefined), [lined, late, seats]);
}

const WIDE = '(width >= 1100px)';
const query = (): MediaQueryList | undefined =>
  typeof matchMedia === 'undefined' ? undefined : matchMedia(WIDE);

/** Whether the window has room for the facts in the line. */
const useWide = (): boolean =>
  useSyncExternalStore(
    useCallback((again: () => void) => {
      const media = query();
      media?.addEventListener('change', again);
      return () => {
        media?.removeEventListener('change', again);
      };
    }, []),
    () => query()?.matches === true,
  );

/** The end of a name that stays when the name is cut: two names are often the same but for their end. */
const TAIL = 8;

function Name({ title }: { readonly title: string }) {
  if (title.length <= TAIL * 2) {
    return <span className={styles.head}>{title}</span>;
  }

  return (
    <>
      <span className={styles.head} data-ov-cut="">
        {title.slice(0, -TAIL)}
      </span>
      <span className={styles.tail}>{title.slice(-TAIL)}</span>
    </>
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

export type HeaderLineProps = {
  readonly place: LinePlace;
  readonly attributes: DataAttributes;
  readonly title: string;
  readonly subtitle: string | undefined;
  readonly note: string | undefined;
  readonly path: readonly PageHeaderCrumb[] | undefined;
  readonly state: PageHeaderState | undefined;
  readonly facts: ReactNode;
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
  facts,
  end: commands,
  outcome,
}: HeaderLineProps) {
  const wide = useWide();
  const named = seats === null || seats.named;
  const end = named ? (
    <>
      <BeforeList />
      {commands}
    </>
  ) : (
    commands
  );
  const shown = useContext(Lined)?.said !== title && named;
  const heading = (
    <h1 className={shown ? styles.title : styles.unseen} tabIndex={-1} aria-label={title}>
      <Name title={title} />
    </h1>
  );
  const way = path === undefined || path.length < 2 ? null : <Way path={path} />;
  const says =
    state === undefined ? null : (
      <span className={styles.state} role="img" aria-label={state.label} data-ov-tip={state.label}>
        <StatusMark role={state.role} />
      </span>
    );
  const inLine = named && wide;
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
          <div className={styles.facts}>{inLine ? facts : null}</div>
          <div className={styles.end}>{end}</div>
        </div>
        {lead}
      </header>
    );
  }

  return (
    <header {...dataAttributes(attributes)} className={styles.away} data-ov-line="">
      {named ? null : heading}
      {createPortal(start, seats.at.start)}
      {createPortal(inLine ? facts : null, seats.at.facts)}
      {createPortal(end, seats.at.end)}
      {createPortal(lead, seats.at.lead)}
    </header>
  );
}
