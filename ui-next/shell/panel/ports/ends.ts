import type { PortForwardEndReasonV1 } from '@omniviewdev/runtime/ui/pages/v1';

// How a forward that was not closed ended, for a page that waits (`PortForwardSessionV1.ended`) and for the Ports tool alike. The host tells it, once (`backend/pkg/plugin/networker/ends.go`): the session, with how it ended as its state.

/** The host's event of a forward that ended and was not closed: its payload is the session. */
export const ENDED_EVENT = 'core/networker/portforward/ended';

/** When the host made a forward, in milliseconds: with its id it tells it from a later one that was given the id. The Go zero time, and a time that is not one, are 0. */
export const madeAt = (created: unknown): number => {
  const time = typeof created === 'string' ? Date.parse(created.trim()) : Number.NaN;
  return time > 0 ? time : 0;
};

/** The states of a session that has ended, as the host words them. */
export const hasEnded = (state: string): boolean => state === 'FAILED' || state === 'STOPPED';

/** Why it ended: its plugin stopped, its tunnel broke, or it went with its connection. `connected` is `undefined` for a connection the window does not know. */
export function endReasonOf(
  { state, reason }: Omit<Session, 'id'>,
  connected: boolean | undefined,
): Extract<PortForwardEndReasonV1, 'plugin' | 'failed' | 'connection' | 'unknown'> {
  return reason === 'PLUGIN_STOPPED'
    ? 'plugin'
    : state === 'FAILED'
      ? 'failed'
      : connected === false
        ? 'connection'
        : 'unknown';
}

/** What the window says of a forward whose plugin stopped, and of what waits for that plugin. */
export const PLUGIN_STOPPED = 'The plugin stopped.';

/** What the window says for each code of the SDK (`networker.Reason`), and for the host's own (`ReasonPluginStopped`, ends.go). It stands under the name of what is forwarded, or after what could not be done. A code that is not here says nothing. */
const CODES: Readonly<Record<string, string>> = {
  TARGET_DELETED: 'It was deleted.',
  TARGET_FINISHED: 'It has finished.',
  TARGET_NOT_RUNNING: 'It is not running.',
  TARGET_SCALED_TO_ZERO: 'It is scaled to 0.',
  TARGET_STARTING: 'It is starting.',
  PORT_REMOVED: 'It has no such port any more.',
  LOGIN_FAILED: 'The login failed.',
  LOGIN_PENDING: 'Logging in.',
  ACCESS_DENIED: 'The login may not forward to it.',
  UNREACHABLE: 'Its connection cannot be reached.',
  TUNNEL_LOST: 'The tunnel broke.',
  PLUGIN_STOPPED,
};
/** What the window says for a reason of the SDK, and nothing for what is none. */
export const reasonWords = (code: string): string | undefined =>
  Object.hasOwn(CODES, code) ? CODES[code] : undefined;

type Session = {
  readonly id: string;
  readonly state: string;
  readonly reason?: string | undefined;
};

/** What the window hears of the ends of forwards. */
export type EndFeed = {
  readonly onEnded: (listener: (session: Session) => void) => () => void;
  /** `undefined` for a connection the window does not know. */
  readonly connected: (plugin: string, connection: string) => boolean | undefined;
  /** Calls `listener` when the window's events came back after a gap: what was told meanwhile is lost. */
  readonly onReconnect: (listener: () => void) => () => void;
  /** Every forward the host lists. Read after such a gap alone. */
  readonly list: () => PromiseLike<ReadonlyArray<Session | null> | null>;
};
