import { useContext, useEffect, useState, type ReactNode } from 'react';
import { PanelFrameContext } from '../../shared/panelFrame';
import { Button } from '../Button';
import { LoadingRegion } from '../LoadingRegion';
import { MissingValue } from '../MissingValue';
import styles from './PanelBody.module.css';

// Both are registered, so that what reads data without the kit's code (the runtime's `readField`) says them too.
/** Proven not there: what `select` answers where the data says so. */
export const absent: unique symbol = Symbol.for('omniview.absent');
/** Cannot be said: a value that is left out, or could not be told. */
export const notKnown: unique symbol = Symbol.for('omniview.notKnown');
/** What `select` answers: the value, or why there is none. `undefined` is `notKnown`. */
export type Selected<Value> = Value | typeof absent | typeof notKnown | undefined;

/** The state of a read, as the runtime's `useBinding` says it. */
export type PanelReadState = {
  /** `ready`, `loading`, `idle`, `failed`, `denied`, `unavailable`, `not-found` or `replaced`. */
  readonly phase: string;
  /** `live`, `stale` or `paused`. */
  readonly freshness?: string | undefined;
  /** `complete` where the data is all of what was asked. */
  readonly coverage?: string | undefined;
  readonly truncated?: string | undefined;
  /** When the owner last confirmed the data (RFC 3339); absent where it never has. */
  readonly asOf?: string | undefined;
  /** Of a `denied` read, the reason `not_lent` or the code `GRANT_DENIED` says that the data is not shared with this plugin. Any other refusal is the person's: they have no access. */
  readonly error?:
    | {
        readonly message: string;
        readonly code?: string | undefined;
        readonly reason?: string | undefined;
      }
    | undefined;
};

/** What a read of data answered: the runtime's `useBinding` result fits as it is. */
export type PanelRead<Data = unknown> = {
  readonly data: Data;
  readonly state: PanelReadState;
  readonly refresh?: (() => Promise<void>) | undefined;
};

type DataOf<Read> = Read extends PanelRead<infer Data> ? NonNullable<Data> : never;
type DataOfEach<Reads extends readonly PanelRead[]> = { [At in keyof Reads]: DataOf<Reads[At]> };
type Said<Answer> = Exclude<Answer, typeof absent | typeof notKnown | undefined>;

type Shared = {
  /** What there is none of ("No limits"): drawn after a dash where none is proven. */
  readonly empty: string;
  /** What loads, as the name of its busy state. Default: the title of the section around. */
  readonly label?: string | undefined;
  /** The content sits flush, for a table or a list whose own cells are inset: otherwise it sits on the 12 px inset. */
  readonly flush?: boolean | undefined;
};

export type PanelBodyProps<Read extends PanelRead, Answer> = Shared & {
  /** What the body shows was read with. */
  readonly read: Read;
  /** What of the data is shown. `absent`, or an empty list of a list read whole: there is none. `notKnown` or `undefined`: it cannot be said. Asked only when there is data. */
  readonly select?: ((data: DataOf<Read>) => Answer) | undefined;
  readonly children: (value: Said<Answer>) => ReactNode;
};

export type PanelBodiesProps<Reads extends readonly PanelRead[], Answer> = Shared & {
  /** Several reads: all of them are waited for, and the worst of their states is drawn. */
  readonly read: readonly [...Reads];
  readonly select: (...data: DataOfEach<Reads>) => Answer;
  readonly children: (value: Said<Answer>) => ReactNode;
};

/** How long a read may stay out with nothing to show before it says not known. */
const PATIENCE_MS = 5_000;

type Resolved =
  | {
      readonly kind: 'held';
      readonly data: unknown;
      readonly live: boolean;
      readonly sound: boolean;
      readonly partial: boolean;
      readonly readAt?: string | undefined;
      readonly retry?: (() => Promise<void>) | undefined;
    }
  | { readonly kind: 'loading' }
  | { readonly kind: 'denied'; readonly shared: boolean; readonly reason?: string | undefined }
  | { readonly kind: 'gone'; readonly reason?: string | undefined }
  | { readonly kind: 'failed'; readonly retry?: (() => Promise<void>) | undefined };

/** A record that leaves something out of itself. */
const partly = (item: unknown): boolean => {
  const { covered, record } = (item ?? {}) as {
    readonly covered?: readonly unknown[];
    readonly record?: { readonly coverage?: { readonly kind?: string } };
  };
  return (covered?.length ?? 0) > 0 || (record?.coverage?.kind ?? 'complete') !== 'complete';
};

function resolve({
  data,
  state: { phase, freshness, coverage, truncated, asOf, error },
  refresh,
}: PanelRead): Resolved {
  // A refusal or an object that is gone takes away what was shown.
  if (phase === 'denied') {
    return {
      kind: 'denied',
      shared: error?.reason !== 'not_lent' && error?.code !== 'GRANT_DENIED',
      reason: error?.message,
    };
  }

  if (phase === 'not-found' || phase === 'replaced') {
    return { kind: 'gone', reason: error?.message ?? 'It is not there.' };
  }

  const failed = phase === 'failed' || phase === 'unavailable';
  // What was read once stays while the next read is out or has failed.
  if (data !== undefined && (phase === 'ready' || asOf !== undefined)) {
    // `unknown` is what the runtime says of a failure and of a panel shown again: not that only a part was read.
    const partial = coverage === 'partial' || truncated !== undefined;
    const live = !failed && (freshness ?? 'live') === 'live';
    // Only a read that is all there, with no record that leaves something out, can prove that something is not there.
    const sound =
      coverage === 'complete' &&
      truncated === undefined &&
      !(Array.isArray(data) ? data : [data]).some(partly);
    return {
      kind: 'held',
      data,
      live,
      sound,
      partial,
      readAt: live ? undefined : asOf,
      retry: failed ? refresh : undefined,
    };
  }

  return failed ? { kind: 'failed', retry: refresh } : { kind: 'loading' };
}

const WORDS = { unknown: 'Not known', refused: 'Not shared', forbidden: 'No access' } as const;

/** The states that stand for the whole body, the worst first. */
const WORST = ['denied', 'gone', 'failed', 'loading'] as const;

/** A node that draws something, as far as it can be told without drawing it: a part of the plugin's that renders nothing is not seen. */
const drawn = (node: ReactNode): boolean =>
  Array.isArray(node)
    ? node.some(drawn)
    : node !== undefined && node !== null && typeof node !== 'boolean' && node !== '';

const same = (one: readonly unknown[] | undefined, other: readonly unknown[]) =>
  one !== undefined && one.length === other.length && one.every((item, at) => item === other[at]);

/** A read says itself how it went, so nothing is made of what its refresh answers. */
const retryAll = (retries: ReadonlyArray<() => Promise<void>>) => () => {
  for (const retry of retries) {
    retry().catch((error: unknown) => {
      console.error('[panel] retry failed', error);
    });
  }
};

/** True once `waiting` has lasted `PATIENCE_MS`. */
function useOutlasted(waiting: boolean): boolean {
  const [over, setOver] = useState(false);
  useEffect(() => {
    if (!waiting) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setOver(true);
    }, PATIENCE_MS);
    return () => {
      clearTimeout(timer);
      setOver(false);
    };
  }, [waiting]);
  return waiting && over;
}

/**
 * The body of a panel over data that is read late: it takes what a read answered and draws the content once there is data, or one picture in its place. While nothing has been read, static bars after 250 ms, and after 5 s not known. Not shared, no access, not known
 * and none are four pictures a person tells apart (`MissingValue`, and a dash before what there is none of); none is drawn only where it is proven: `absent`, or an empty list of a list read whole and live. A read that is refused, or whose object is gone,
 * takes away what was shown. One that failed keeps it; when it was read, that it is partial or cut, and Retry stand under the content. It is never an empty body. Put it in a `SectionCard` with `rows`, which keeps its height through
 * every state. Props are closed: no `className`, no `style`.
 * @category Status & feedback
 * @icon layout-template
 */
export function PanelBody<Read extends PanelRead, Answer = DataOf<Read>>(
  props: PanelBodyProps<Read, Answer>,
): ReactNode;
export function PanelBody<const Reads extends readonly PanelRead[], Answer>(
  props: PanelBodiesProps<Reads, Answer>,
): ReactNode;
export function PanelBody({
  read,
  select,
  children,
  empty,
  label,
  flush,
}: Shared & {
  readonly read: PanelRead | readonly PanelRead[];
  readonly select?: ((...data: never[]) => unknown) | undefined;
  readonly children: (value: never) => ReactNode;
}): ReactNode {
  const frame = useContext(PanelFrameContext);
  const answers = (Array.isArray(read) ? (read as readonly PanelRead[]) : [read as PanelRead]).map(
    resolve,
  );
  const worst = WORST.map((kind) => answers.find((answer) => answer.kind === kind)).find(
    (answer) => answer !== undefined,
  );
  const outlasted = useOutlasted(worst?.kind === 'loading');
  const held = answers.filter((answer) => answer.kind === 'held');
  const live = held.length > 0 && held.every((answer) => answer.live);

  // What `select` says, once every read has data.
  let value: unknown = notKnown;
  if (worst === undefined) {
    const data = held.map((answer) => answer.data) as never[];
    try {
      value = select === undefined ? data[0] : select(...data);
    } catch (error) {
      console.error('[panel] select failed', error);
    }
  }

  const listed = Array.isArray(value) && value.length === 0;
  const data = held.map((answer) => answer.data);
  const sound = worst === undefined && held.every((answer) => answer.sound);
  const none =
    sound && live && (value === absent || (listed && data.every((one) => Array.isArray(one))));
  // A none that was proven stays while the read of the same data is old, such as in a hidden window: it is never first drawn from an old read, and never for other data.
  const [proof, setProof] = useState<readonly unknown[]>();
  const kept =
    !live &&
    worst === undefined &&
    !held.some((answer) => answer.partial) &&
    (value === absent || listed) &&
    same(proof, data);
  if (none ? !same(proof, data) : proof !== undefined && !kept) {
    setProof(none ? data : undefined);
  }

  const shownNone = none || kept;
  const unsaid =
    value === notKnown || value === undefined || value === null || value === absent || listed;
  const content =
    worst === undefined && !shownNone && !unsaid ? children(value as never) : undefined;
  const filled = shownNone || drawn(content);

  // The mark of a filled body: when what is old was read, or that not all of it was; with Retry where the last read failed.
  const readAt = filled ? held.find((answer) => answer.readAt !== undefined)?.readAt : undefined;
  const partial = filled && !shownNone && held.some((answer) => answer.partial);
  // Every read that failed is asked again, whether something of it is held or not.
  const retries = answers.flatMap((answer) =>
    'retry' in answer && answer.retry !== undefined ? [answer.retry] : [],
  );
  const mark =
    [
      readAt === undefined
        ? ''
        : `Read ${new Date(readAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })}`,
      partial ? 'Partial' : '',
    ]
      .filter((part) => part !== '')
      .join(' · ') || undefined;
  const line = (body: ReactNode) => <div className={styles.line}>{body}</div>;
  // The glyph says it to a screen reader; the words beside it say it to the eye, where there is room for them.
  const picture = (state: 'unknown' | 'refused' | 'forbidden', reason?: string) =>
    line(
      <>
        <MissingValue state={state} reason={reason} />
        <span className={styles.words} aria-hidden="true">
          {WORDS[state]}
        </span>
      </>,
    );
  const unknown = (reason?: string) => picture('unknown', reason);
  if (worst?.kind === 'denied') {
    return picture(worst.shared ? 'forbidden' : 'refused', worst.reason);
  }

  if (worst?.kind === 'gone') {
    return unknown(worst.reason);
  }

  if (worst?.kind === 'failed') {
    return line(
      <>
        {frame?.by === undefined ? 'Did not load.' : `${frame.by} did not load.`}
        {retries.length === 0 ? null : (
          <>
            {' '}
            <Button size="compact" onClick={retryAll(retries)}>
              Retry
            </Button>
          </>
        )}
      </>,
    );
  }

  if (worst?.kind === 'loading') {
    return outlasted ? (
      unknown()
    ) : (
      <div className={styles.pad}>
        <LoadingRegion label={label ?? frame?.title ?? 'panel'} lines={3} />
      </div>
    );
  }

  if (!filled) {
    return unknown();
  }

  const shown = shownNone ? (
    line(
      <>
        <span className={styles.dash} aria-hidden="true">
          —
        </span>
        {empty}
      </>,
    )
  ) : flush === true ? (
    content
  ) : (
    <div className={styles.pad}>{content}</div>
  );
  // What is said of the data stands under it, held to the bottom of a body that scrolls, so that nothing above it moves when it comes.
  return (
    <>
      {shown}
      {mark === undefined && retries.length === 0 ? null : (
        <div className={styles.foot}>
          {mark}
          {retries.length === 0 ? null : (
            <>
              {' '}
              <Button size="compact" onClick={retryAll(retries)}>
                Retry
              </Button>
            </>
          )}
        </div>
      )}
    </>
  );
}
