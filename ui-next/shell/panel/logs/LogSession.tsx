import {
  createLogViewControls,
  LogView,
  type LogTimestamps,
  type LogViewRoom,
} from '@omniviewdev/kit';
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';
import { DEFAULT_SELECTION, type LogSelectionResult, type LogSourceSelection } from './catalog';
import { copyToClipboard } from './clipboard';
import type { LogFeedHandle } from './feed';
import { useLogExport } from './LogExport';
import { useGiveWay } from '../useGiveWay';
import { useLogReads } from './LogReads';
import { LogToolbar } from './LogToolbar';
import { useLogSources } from './LogSources';
import type { LogFeedStatusStore, LogReopened } from './LogStreams';
import { READ_NOTE_MS, type LogReadChange, type LogSinceId } from './reads';
import type { SaveRoute } from './save';
import {
  announcementOf,
  logToolsOf,
  toolsInRow,
  type LogAnnouncement,
  type LogToolChoice,
  type LogToolId,
} from './toolbar';
import { BesideButtons, useBesideEntry } from '../Beside';
import { usePaneSeat } from '../panes/room';
import { SessionPlace, useOtherPage } from '../SessionPlace';
import { useStatusSeat } from '../status';
import type { TabContext } from '../../core/tabs';
import styles from './LogsBody.module.css';

type LogSessionProps = {
  /** The session's name ("orders-api/app · north"): the accessible name of the log. */
  readonly label: string;
  readonly feed: Omit<LogFeedHandle, 'close'>;
  /** The session's id: the view says it in `data-log-session`, for what finds a view by it. */
  readonly session: string;
  /** The session's title ("orders-api/app"): what the name of an exported file begins with. */
  readonly title: string;
  /** Where the session belongs, for the start of its row. */
  readonly scope?: string | undefined;
  readonly context?: TabContext | undefined;
  /** The status of the feed as the registry hears it: what the sources, their counts and the sentences about the session are read from, without a listener of the feed's own. Absent: the feed's own (a body made over a bare feed). */
  readonly status?: LogFeedStatusStore | undefined;
  /** The selection the session has when the body is made (the registry's record of it). Absent: the default selection. */
  readonly selection?: LogSourceSelection | undefined;
  /** Changes which sources the session streams; the registry keeps what the feed accepted. Absent: none can be changed (a feed that has calls to choose with has them through the registry). */
  readonly select?:
    | ((selection: LogSourceSelection, limit?: number) => Promise<LogSelectionResult>)
    | undefined;
  /** The range the session is read from (undefined: the feed's own tail) and whether the previous instance is read: the registry's record of how the session is read. */
  readonly since?: LogSinceId | undefined;
  readonly previous?: boolean | undefined;
  /** Reads the session again with other options; the registry makes the new feed and the body is given it. Absent: the controls of how the log is read are not offered (a body made over a bare feed). */
  readonly reopen?: ((change: LogReadChange) => LogReopened) | undefined;
  /** Where an exported file goes. Absent: the browser's download. */
  readonly save?: SaveRoute | undefined;
  /** Aborted when the registry lets the session go: an export that is under way is given up (`LogStreams.releasedOf`). Absent: nothing ends an export but its end (a body made over a bare feed). */
  readonly released?: AbortSignal | undefined;
  /** The way to the page of what is read, offered where the log says what its sources wait for. Absent: what is read has no page. */
  readonly openResource?: { readonly label: string; readonly onSelect: () => void } | undefined;
  /** Why the log is over, where its connection's move ended it (`Session.moved`): said in the status strip before anything else. */
  readonly moved?: string | undefined;
};

/** What a body made with no way to change the sources answers when it is asked to. */
const refuse = async (): Promise<LogSelectionResult> =>
  Promise.reject(new Error('This log session cannot change its sources.'));

/** The order in which the row gives way (`LogViewRoom`). */
const ROOMS: readonly LogViewRoom[] = [
  'wide',
  'narrow',
  'menus',
  'tight',
  'glyph',
  'least',
  'last',
  'bare',
];

/** How long the view says that lines were copied, or could not be. */
const COPY_NOTE_MS = 2000;

/**
 * One Logs session's body inside the box the panel gives it: the kit's log view with everything it says in one row (whose log it is, the search, how it is read, the tools), its numbers in the status bar, and the session's own choices, which are React state of this component: the clock
 * the rows show, whether the lines over time stand over the list, whether the list wraps its lines (LOGS-MS D11; it is the session's, so it stays when the log is read again with another Since or Previous: the new feed's view is made with it), and the confirmation of a copy. Follow and Pause are not state of the toolbar: the view and its stream hold them (the toolbar reads them through the view's controls), so the strip, the
 * keys of the list and the toolbar always say the same thing. The host mounts it once per session and keeps it for as long as the session lives, so what the session chose survives another tool being shown and
 * another session being chosen; it is not saved, and a restored session starts as a new one (nothing of a stream is saved either). It lives inside the body's `Activity`: while the body is not on screen its
 * effects are released, so the toolbar holds no subscription and no timer.
 * Export (LOGS-MS 4.5) writes the log to a file through `save` and says how far it is, and that it is whole or could not be saved, in the status strip (LogExport.ts).
 */
export function LogSession({
  label,
  feed,
  session,
  title,
  scope = '',
  context,
  status,
  selection,
  select,
  since,
  previous,
  reopen,
  save,
  released,
  moved,
  openResource,
}: LogSessionProps) {
  const [controls] = useState(createLogViewControls);
  const view = useRef<HTMLDivElement>(null);
  // What the strip says of what the reader asked of the log besides its sources: that it was read again, or why it was not. It is said for a while, as the word of an export is (`READ_NOTE_MS`), and the next change of the sources is the news then; each is a new
  // object, so that a second reading says its news as long as the first. The sources' hook says it after what the feed says of itself, and after a refusal of a change of the sources.
  const [news, setNews] = useState<{ readonly text: string } | undefined>(undefined);
  useEffect(() => {
    if (news === undefined) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setNews(undefined);
    }, READ_NOTE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [news]);
  const sources = useLogSources({
    feed,
    status: status ?? feed,
    initial: selection ?? DEFAULT_SELECTION,
    select: select ?? refuse,
    root: view,
    news: news?.text,
    onChange: () => {
      setNews(undefined);
    },
  });
  const reads = useLogReads({
    status: status ?? feed,
    since,
    previous: previous ?? false,
    reopen,
    changing: sources.changing,
    dismiss: sources.dismiss,
    onNote: (text) => {
      setNews({ text });
    },
  });
  const state = useSyncExternalStore(controls.subscribe, controls.getSnapshot);
  // What the reader had of the view when the log was read again: a pause, and a Follow that was turned off, are the reader's and carry over to the view of the new feed, which starts as any view does (following, not paused). What the controls said in the
  // render that has the new feed is still the old view's, which binds its replacement only in the commit (state adjusted while rendering); it is told to the new view once that is bound, in a layout effect, which runs after the view's own.
  const [seen, setSeen] = useState(feed);
  const [carry, setCarry] = useState<
    { readonly following: boolean; readonly paused: boolean } | undefined
  >(undefined);
  if (seen !== feed) {
    setSeen(feed);
    setCarry({ following: state.following, paused: state.paused });
  }

  useLayoutEffect(() => {
    if (carry?.paused === true) {
      controls.pause(true);
    }

    if (carry?.following === false) {
      controls.follow(false);
    }
  }, [carry, controls]);
  const [timestamps, setTimestamps] = useState<LogTimestamps>('local');
  const [wrap, setWrap] = useState(false);
  const [histogram, setHistogram] = useState(true);
  // What became of a copy. Each is a new message, so a copy of the same lines twice is said twice: a live region says a text that changed, and a space nobody sees is a change.
  const [copied, setCopied] = useState<{ readonly id: number; readonly text: string } | undefined>(
    undefined,
  );
  useEffect(() => {
    if (copied === undefined) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setCopied(undefined);
    }, COPY_NOTE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [copied]);
  const say = (what: LogAnnouncement) => {
    setCopied((last) => {
      const id = (last?.id ?? 0) + 1;
      return { id, text: `${announcementOf(what)}${id % 2 === 0 ? '\u00a0' : ''}` };
    });
  };

  // Export: the rows Copy would write, to a file, in chunks; the strip says how far it is.
  const exporter = useLogExport({ controls, timestamps, title, save, released });

  // A toggle flips what the view and the stream are when it is pressed, which is what the controls' snapshot says: the state this component drew with may be a press behind (a second press before React draws again).
  const press = (tool: LogToolId, choice?: LogToolChoice['id']) => {
    switch (tool) {
      case 'follow':
        controls.follow(!controls.getSnapshot().following);
        break;
      case 'pause':
        controls.pause(!controls.getSnapshot().paused);
        break;
      case 'timestamps':
        setTimestamps((now) => (now === 'utc' ? 'local' : 'utc'));
        break;
      case 'histogram':
        setHistogram((now) => !now);
        break;
      case 'previous-match':
        controls.stepMatch(-1);
        break;
      case 'next-match':
        controls.stepMatch(1);
        break;
      case 'wrap':
        setWrap((now) => !now);
        break;
      case 'clear':
        controls.clear();
        break;
      case 'beside':
        beside?.run();
        break;
      case 'copy': {
        const lines = controls.copy(timestamps);
        if (lines !== undefined) {
          void copyToClipboard(lines.text).then((done) => {
            say(done ? { kind: 'copied', lines: lines.lines } : { kind: 'copy-failed' });
          });
        }

        break;
      }

      case 'export':
        if (choice !== undefined) {
          exporter.start(choice);
        }

        break;
    }
  };

  const other = useOtherPage(context);
  const pane = usePaneSeat();
  const seat = useStatusSeat(pane === null || pane.active);
  const beside = useBesideEntry(session);
  const step = useGiveWay({
    row: () => view.current?.querySelector<HTMLElement>('[aria-label="Log filters"]') ?? null,
    last: ROOMS.length - 1,
  });
  const room = ROOMS[step];
  return (
    <div ref={view} className={styles.view}>
      <LogView
        label={label}
        feed={feed}
        controls={controls}
        timestamps={timestamps}
        wrap={wrap}
        histogram={histogram}
        readOptions={reads?.control}
        sources={sources.sources}
        hiddenSources={sources.hiddenSources}
        onSourcesChange={sources.onSourcesChange}
        emptyNotice={sources.emptyNotice}
        noticeAction={sources.waiting ? openResource : undefined}
        statusNote={moved ?? exporter.note ?? copied?.text ?? sources.statusNote}
        oneRow={{
          start: <SessionPlace session={{ title, scope, context }} other={other} />,
          room,
          readAs: reads?.as,
          keepsSources: select !== undefined,
          end: (gone) => (
            <>
              <BesideButtons id={session} spare={step >= 2} />
              <LogToolbar
                tools={logToolsOf({
                  state,
                  timestamps,
                  wrap,
                  histogram: feed.countLines === undefined ? undefined : histogram,
                  steps: step >= 2,
                  exporting: exporter.running,
                  beside,
                })}
                inRow={toolsInRow(room)}
                more={
                  step >= ROOMS.indexOf('last') && reads !== undefined
                    ? [...gone, reads.item]
                    : gone
                }
                onPress={press}
              />
            </>
          ),
          status: seat,
          tone: other === undefined ? undefined : 'warning',
        }}
        data-log-session={session}
      />
    </div>
  );
}
