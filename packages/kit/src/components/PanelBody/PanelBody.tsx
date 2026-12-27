import { useContext, useEffect, type ReactNode } from 'react';
import { PanelFrameContext } from '../../shared/panelFrame';
import { Button } from '../Button';
import { LoadingRegion } from '../LoadingRegion';
import { MissingValue } from '../MissingValue';
import styles from './PanelBody.module.css';

/** What a read of data answered: the runtime's `useBinding` result fits as it is. */
export type PanelRead<Data = unknown> = {
  readonly data: Data;
  readonly state: {
    /** `ready`, `loading`, `idle`, `failed`, `denied`, `unavailable`, `not-found` or `replaced`. */
    readonly phase: string;
    readonly freshness?: string | undefined;
    /** `complete` where the data is all of what was asked; anything else, and nothing found is not known rather than none. */
    readonly coverage?: string | undefined;
    readonly truncated?: string | undefined;
    /** When the owner last confirmed the data (RFC 3339); absent where it never has. */
    readonly asOf?: string | undefined;
    readonly error?: { readonly message: string } | undefined;
  };
  readonly refresh?: (() => unknown) | undefined;
};

/** What the page's object is linked to, as a view's `linked` prop says it. */
export type PanelLinked<Row = unknown> = {
  readonly state: 'unavailable' | 'loading' | 'failed' | 'not-recorded' | 'ready';
  readonly rows?: readonly Row[] | undefined;
  readonly coverage?: { readonly partial: boolean } | undefined;
  readonly truncated?: boolean | undefined;
  readonly notLent?: readonly string[] | undefined;
};

export type PanelSource = PanelRead | PanelLinked;

type DataOf<Source> = Source extends PanelLinked<infer Row> ? readonly Row[] : Source extends PanelRead<infer Data> ? NonNullable<Data> : never;
type DataOfEach<Sources extends readonly PanelSource[]> = { [At in keyof Sources]: DataOf<Sources[At]> };

type Shared = {
  /** What there is none of ("No limits"): drawn after a dash where the whole of what was read holds nothing. */
  readonly empty: string;
  /** What loads, as the name of its busy state. Default: the title of the section around. */
  readonly label?: string | undefined;
  /** The content sits flush, for a table or a list whose own cells are inset: otherwise it sits on the 12 px inset. */
  readonly flush?: boolean | undefined;
};

export type PanelBodyProps<Source extends PanelSource, Said> = Shared & {
  /** What the body shows was read with: one read, or `linked`. */
  readonly read: Source;
  /** What of the data is shown. `null` or an empty list: there is none. `undefined`: it could not be told (not known). Asked only when there is data. */
  readonly select?: ((data: DataOf<Source>) => Said) | undefined;
  readonly children: (said: NonNullable<Said>) => ReactNode;
};

export type PanelBodiesProps<Sources extends readonly PanelSource[], Said> = Shared & {
  /** Several reads: all of them are waited for, and the worst of their states is drawn. */
  readonly read: readonly [...Sources];
  readonly select: (...data: DataOfEach<Sources>) => Said;
  readonly children: (said: NonNullable<Said>) => ReactNode;
};

type Resolved =
  | { readonly kind: 'shown'; readonly data: unknown; readonly whole: boolean; readonly notLent: boolean; readonly readAt?: string | undefined }
  | { readonly kind: 'loading' }
  | { readonly kind: 'refused' | 'unknown'; readonly reason?: string | undefined }
  | { readonly kind: 'failed'; readonly retry?: (() => unknown) | undefined };

/** A record that leaves something out of itself. */
const partly = (item: unknown): boolean => {
  const { covered, record } = (item ?? {}) as { readonly covered?: readonly unknown[]; readonly record?: { readonly coverage?: { readonly kind?: string } } };
  return (covered?.length ?? 0) > 0 || (record?.coverage?.kind ?? 'complete') !== 'complete';
};

function resolve(source: PanelSource): Resolved {
  if (typeof source.state === 'string') {
    const { state, rows = [], coverage, truncated, notLent } = source;
    if (state === 'ready') {
      const shared = (notLent?.length ?? 0) === 0;
      return { kind: 'shown', data: rows, whole: shared && coverage?.partial !== true && truncated !== true, notLent: !shared };
    }

    return state === 'loading' || state === 'failed' ? { kind: state } : { kind: 'unknown' };
  }

  const { data, state: { phase, freshness, coverage, truncated, asOf, error }, refresh } = source;
  if (phase === 'denied') {
    return { kind: 'refused', reason: error?.message };
  }

  if (phase === 'not-found' || phase === 'replaced') {
    return { kind: 'unknown', reason: error?.message ?? 'It is not there.' };
  }

  // What was read once stays while the next read is out or has failed.
  if (data !== undefined && (phase === 'ready' || asOf !== undefined)) {
    const old = phase === 'failed' || phase === 'unavailable' || (freshness === 'stale' && error !== undefined);
    const whole = coverage === 'complete' && truncated === undefined && !(Array.isArray(data) ? data : [data]).some(partly);
    return { kind: 'shown', data, whole, notLent: false, readAt: old ? asOf : undefined };
  }

  if (phase === 'unavailable') {
    return { kind: 'unknown', reason: error?.message };
  }

  return phase === 'failed' ? { kind: 'failed', retry: refresh } : { kind: 'loading' };
}

/** The states that stand for the whole body, the worst first. */
const WORST = ['refused', 'unknown', 'failed', 'loading'] as const;

/** A node that draws something. */
const drawn = (node: ReactNode) => node !== undefined && node !== null && node !== false && node !== '';

/**
 * The body of a panel over data that is read late: it takes what a read answered and draws the content once there is data, or one picture in its place. While nothing has been read, static bars after 250 ms. Not shared, not known and none are three
 * pictures a person tells apart (`MissingValue`, and a dash before what there is none of); a read that failed says who did not load, with Retry; what was read before stays when the next read fails, and the section around says when it was read.
 * Nothing found in data that is not whole is not known, never none. It is never an empty body. Put it in a `SectionCard` with `rows`, which keeps its height through every state. Props are closed: no `className`, no `style`.
 * @category Status & feedback
 * @icon panel-top
 */
export function PanelBody<Source extends PanelSource, Said = DataOf<Source>>(props: PanelBodyProps<Source, Said>): ReactNode;
export function PanelBody<const Sources extends readonly PanelSource[], Said>(props: PanelBodiesProps<Sources, Said>): ReactNode;
export function PanelBody({ read, select, children, empty, label, flush }: Shared & { readonly read: PanelSource | readonly PanelSource[]; readonly select?: ((...data: never[]) => unknown) | undefined; readonly children: (said: never) => ReactNode }): ReactNode {
  const frame = useContext(PanelFrameContext);
  const answers = (Array.isArray(read) ? read as readonly PanelSource[] : [read as PanelSource]).map(resolve);
  const shown = answers.filter((answer) => answer.kind === 'shown');
  const readAt = shown.length === answers.length ? shown.find((answer) => answer.readAt !== undefined)?.readAt : undefined;
  const note = frame?.note;
  useEffect(() => {
    if (note === undefined || readAt === undefined) {
      return undefined;
    }

    note(`Read ${new Date(readAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })}`);
    return () => {
      note(undefined);
    };
  }, [note, readAt]);

  const picture = (state: 'refused' | 'unknown', reason?: string) => (
    <div className={styles.line}>
      <MissingValue state={state} reason={reason} />
    </div>
  );

  const worst = WORST.map((kind) => answers.find((answer) => answer.kind === kind)).find((answer) => answer !== undefined);
  if (worst !== undefined) {
    if (worst.kind === 'loading') {
      return (
        <div className={styles.pad}>
          <LoadingRegion label={label ?? frame?.title ?? 'panel'} lines={3} />
        </div>
      );
    }

    if (worst.kind === 'failed') {
      const retries = answers.flatMap((answer) => (answer.kind === 'failed' && answer.retry !== undefined ? [answer.retry] : []));
      return (
        <div className={styles.line}>
          {frame?.by === undefined ? 'Did not load.' : `${frame.by} did not load.`}
          {retries.length === 0 ? null : (
            <>
              {' '}
              <Button size="compact" onClick={() => {
                for (const retry of retries) {
                  retry();
                }
              }}>Retry</Button>
            </>
          )}
        </div>
      );
    }

    return picture(worst.kind as 'refused' | 'unknown', (worst as { readonly reason?: string }).reason);
  }

  const data = shown.map((answer) => answer.data) as never[];
  const said = select === undefined ? data[0] : select(...data);
  if (said === undefined) {
    return picture('unknown');
  }

  if (said === null || (Array.isArray(said) && said.length === 0)) {
    if (shown.every((answer) => answer.whole)) {
      return (
        <div className={styles.line}>
          <span className={styles.dash} aria-hidden="true">—</span>
          {empty}
        </div>
      );
    }

    return picture(shown.some((answer) => answer.notLent) ? 'refused' : 'unknown');
  }

  const content = children(said as never);
  if (!drawn(content)) {
    return picture('unknown');
  }

  return flush === true ? content : <div className={styles.pad}>{content}</div>;
}
