import { Activity, useEffect, useRef, useSyncExternalStore } from 'react';
import { normaliseRoute } from '../../core/tabs';
import type { Session } from '../../core/panel';
import { keyboardOfBody } from '../bodyFocus';
import { useOptionalPanel } from '../context';
import { PRESS } from '../linkPress';
import { GoneSession } from '../SessionRow';
import { LogSession } from './LogSession';
import type { LogStreams } from './LogStreams';
import type { SaveRoute } from './save';
import type { LogFeedHandle } from './feed';
import { LOGS_GONE, LOGS_ICON, LOGS_RELOADED } from './tool';
import styles from './LogsBody.module.css';

type LogsBodyProps = {
  /** Where the session's stream is held. */
  readonly streams: LogStreams;
  readonly session: Session;
  /** The panel is open and this is the session on screen. */
  readonly visible: boolean;
  /** Where an exported file goes. Absent: the browser's download. */
  readonly save?: SaveRoute | undefined;
};

/**
 * The body of a Logs session: the kit's log view over the stream the registry holds for it (docs/ui-next/status/P1b-3a.md). The panel keeps every body mounted from the first time it is shown until its
 * session closes (a streaming session keeps its lines: HLT-32), so what a body does while it is NOT on screen is the host's to decide here:
 *
 *   - the STREAM is the registry's and goes on while the body is hidden, holding its lines up to its own bound (counted when it drops, the view says so when it comes back);
 *   - the VIEW is hidden with React's `Activity`: its effects are released, so it holds no listener on the stream, asks for no frame and runs no clock; its state stays, so the lines it had, its place,
 *     its search and its filter come back as they were, and the browser does no layout and no paint for it (`display: none`, which keeps the offset of a scroller). When it is shown again it reads
 *     what the stream held meanwhile, over frames, and follows the tail if it was following.
 *
 * (The panel's own slot cannot do this: it hides a body with `hidden` and no more, because a plugin's body may need its effects to run while it is out of sight. This body's stream is not in its
 * effects.) A session of the host's tool that its plugin's unload left (A21, whatever its state) keeps its body: the registry closed its stream and kept the very feed object, so this is the same view over a
 * stream that ended, with the lines it had read. A session with no stream (restored from the last run) has nothing to read and nothing to search, so it is no view: it says that the earlier lines are gone and
 * how to get logs again (`LOGS_GONE`). One that was open when the window loaded again offers to follow it (`LOGS_RELOADED`).
 *
 * The sources of a session that streams a set of them (LOGS-MS S4b) are read from the registry too, never from the feed: its status (`statusOf`), the selection it keeps (`recordOf`) and the call that changes it (`select`). So is how
 * the session is read (LOGS-MS 4.5): the range and the previous reading it has (`recordOf`) and the call that reads it again (`reopen`), which gives the session another feed: the body is given it, and the session stays where it is.
 */
export function LogsBody(props: LogsBodyProps) {
  const { streams, session } = props;
  const feed = useSyncExternalStore(streams.subscribeFeeds, () => streams.feedOf(session.id));
  if (feed !== undefined) {
    return <FollowedLog {...props} feed={feed} />;
  }

  const follow = streams.followOf(session.id);
  return follow === undefined ? (
    <GoneSession session={session} icon={LOGS_ICON} title={LOGS_GONE.title} hint={LOGS_GONE.hint} />
  ) : (
    <GoneSession
      session={session}
      icon={LOGS_ICON}
      title={LOGS_RELOADED.title}
      action={{ label: LOGS_RELOADED.action, onSelect: follow }}
    />
  );
}

/** The body of a session that has a stream. It is mounted when the session gets one, so that what it reads of the registry is read then, and not kept from before. */
function FollowedLog({
  streams,
  session,
  visible,
  save,
  feed,
}: LogsBodyProps & { readonly feed: LogFeedHandle }) {
  const root = useRef<HTMLDivElement>(null);
  // How the session is read changes with its feed (the registry tells the two together): each is a value of its own, so that a body drawn before the change is drawn again with it.
  const since = useSyncExternalStore(
    streams.subscribeFeeds,
    () => streams.recordOf(session.id)?.since?.id,
  );
  const previous = useSyncExternalStore(
    streams.subscribeFeeds,
    () => streams.recordOf(session.id)?.previous === true,
  );
  const status = streams.statusOf(session.id);
  const record = streams.recordOf(session.id);
  const panel = useOptionalPanel();
  // The keyboard: a press that opened this session, or chose it or the Logs tool, asked for its body (../bodyFocus.ts). The body is on screen now, so the keys go where the log takes them: its list, whose keys scroll, select and copy, and whose `⌘F` opens the search.
  useEffect(() => {
    const element = root.current;
    if (visible && element !== null && streams.takeFocus(session.id)) {
      keyboardOfBody(element)?.focus();
    }
  }, [streams, session.id, visible]);
  if (status === undefined || record === undefined) {
    return null;
  }

  const resource = record.resource;
  const route = resource?.route === undefined ? undefined : normaliseRoute(resource.route);
  const openResource =
    panel === null || route === undefined
      ? undefined
      : {
          label: `Open ${resource?.kind === undefined || resource.kind === '' ? 'resource' : resource.kind}`,
          onSelect: () => {
            panel.linkOf(route).open(PRESS);
          },
        };

  return (
    <div ref={root} className={styles.log} data-shell-part="logsBody">
      <Activity mode={visible ? 'visible' : 'hidden'}>
        <LogSession
          label={session.scope === '' ? session.title : `${session.title} · ${session.scope}`}
          feed={feed}
          session={session.id}
          title={session.title}
          scope={session.scope}
          context={session.context}
          moved={
            session.state === 'ended' || session.state === 'failed' ? session.moved : undefined
          }
          status={status}
          selection={record.selection}
          select={async (selection, limit) => streams.select(session.id, selection, limit)}
          since={since}
          previous={previous}
          reopen={(change) => streams.reopen(session.id, change)}
          save={save}
          released={streams.releasedOf(session.id)}
          openResource={openResource}
        />
      </Activity>
    </div>
  );
}
