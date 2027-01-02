import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { SearchOptions } from '../../log/lineSearch';
import { DEFAULT_MAX_LINES, LogViewModel } from '../../log/logViewModel';
import { wrapCapNote } from '../../log/statText';
import type { LogFeed, LogTimestamps } from '../../log/types';
import { emptyText, failureWords } from '../../log/words';
import { Button } from '../Button';
import type { MenuItem } from '../Menu';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import type { SourceChips, SourceChipsProps } from '../SourceChips';
import { SourceTagsContext } from '../SourceChips/tags';
import { FindBar } from './FindBar';
import { LevelFilter, levelItem, LevelMenu, levelWord } from './LevelFilter';
import { CountStrip } from './CountStrip';
import { LineDetails } from './LineDetails';
import { LogList } from './LogList';
import { bindLogViewControls, type LogViewControls } from './LogViewControls';
import { StatusStrip } from './StatusStrip';
import { useLineCounts } from './useLineCounts';
import { useThrottled } from './useThrottled';
import styles from './LogView.module.css';

/** How long a log that is still starting waits for any answer before it says there is none. */
const NO_ANSWER_MS = 10_000;
/**
 * How much room one row has, from all of it to the least, each with what gave way before it: `narrow`, where the host shows fewer of its tools and the view all it has; `menus`, the levels are a menu and the buttons of the previous and the next match are gone;
 * `tight`, the menus are glyphs; `glyph`, the search is one too, which opens it over the row; `least`, what the row begins with is at its least; `last`, the levels and `readOptions` are gone, and `end` is given what they were;
 * `bare`, the search is too. A value that is not the usual one keeps its word at every width: a level, and how the log is read (`LogViewOneRow.readAs`).
 */
export type LogViewRoom =
  | 'wide'
  | 'narrow'
  | 'menus'
  | 'tight'
  | 'glyph'
  | 'least'
  | 'last'
  | 'bare';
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

/** The one row of a view that has no other line of its own (`LogViewProps.oneRow`). */
export type LogViewOneRow = {
  /** What the row begins with: whose log it is. */
  readonly start?: ReactNode | undefined;
  /** What the row ends with: the host's tools. It is given what the view itself has no room for, as items of a menu. `LogViewControls.stepMatch` is for a match whose buttons are gone. */
  readonly end?: ((gone: readonly MenuItem[]) => ReactNode) | undefined;
  /** How much room the row has. The host measures: what stands at its ends is its own. Absent: all of it. */
  readonly room?: LogViewRoom | undefined;
  /** How the log is read, where that is not as usual (another time to start from, a reading of before): said where `readOptions`, which says it, has no room. */
  readonly readAs?: string | undefined;
  /** More sources may come to a log of one: the room of `sources` is kept in the row where there is any to spare, so that nothing moves when they do. */
  readonly keepsSources?: boolean | undefined;
  /** Where the numbers are drawn (how many lines, how fast, whether the list follows): an element of the host's, outside the view. `null`: they are not drawn now. */
  readonly status: Element | null;
  /** `warning`: the whole row is drawn in the ground of a warning (the log is of another place than the page beside it). It moves nothing. */
  readonly tone?: 'warning' | undefined;
};

/** The props of the log view. Closed: no `className`, no `style`; `data-*` passes through to its root. */
export type LogViewProps = {
  /** The session's name ("worker-0 · app"): the accessible name of the log and of its list. Required: a list of lines with no name says nothing. */
  readonly label: string;
  /** Where the lines come from. The view reads it at its own pace, one animation frame at a time, and never holds more than `maxLines`. */
  readonly feed: LogFeed;
  /**
   * The most lines the view keeps; older ones are dropped and counted. Default 100,000 (docs/ui-next/optimisations.md HLT-4). Changing it keeps the lines the view holds: a larger
   * cap keeps them all, a smaller one drops the oldest of them (counted as dropped, as any the cap pushes out). Another `feed` is another view, and starts empty.
   */
  readonly maxLines?: number | undefined;
  /** What the search field holds when the view first appears. */
  readonly defaultQuery?: string | undefined;
  /**
   * The clock of the rows, and of a copy: `local`, the viewer's own (the default, as the mock's), or `utc`, with a Z after it (`10:30:00.123Z`). It is a setting of the view and not part of the feed: changing it draws
   * the rows that are mounted again with the other clock, and keeps every line. A line's own timestamp, with its date and zone, is the tip of its clock. The control that offers the choice is the toolbar's.
   */
  readonly timestamps?: LogTimestamps | undefined;
  /**
   * The hands of the view, for a toolbar beside it (`createLogViewControls`): Follow, Pause, Clear and Copy, and the few facts they read, and the counts of the lines of each source (`sourceCounts`) for the picker and the strip
   * of sources. The view binds itself to them before it is drawn and lets go when it goes
   * (a view that is hidden by React's `Activity` releases its effects, and so lets go too: a hidden toolbar is not drawn again for it). Absent: the view has no hands but its own.
   */
  readonly controls?: LogViewControls | undefined;
  /**
   * The sources whose lines the view does not draw, by the id their lines carry (`LogFeedLine.source`): the host's word, as the sources it streams are its own to choose. The lines stay in the view's buffer, so
   * showing a source again shows what it had; a source the view has not heard of yet is hidden when it is. A change is made in the next animation frame, in one pass over the buffer, and the reader keeps the first
   * line they are looking at. When they hide every line the view holds, the list says so and offers "Choose sources" (see `onSourcesChange`). Absent: every source shows.
   */
  readonly hiddenSources?: ReadonlySet<string> | undefined;
  /**
   * The reader asks to change which sources show: the "Choose sources" of the list that is empty because the sources they hide are every line it holds. The view has no chooser of its own; the host answers by
   * opening its own and passing a new `hiddenSources`. Absent: the list says no line is from the shown sources and offers nothing.
   */
  readonly onSourcesChange?: (() => void) | undefined;
  /**
   * The controls of what the feed is read with (the host's Since and Previous, LOGS-MS 4.5): they sit in the filter row after the level filter, in one group, and before the strip of sources, which takes the room they leave. The
   * view draws them as they are and owns nothing of them: a control that reads the log again changes the `feed`, and another feed is another view, which starts empty and with the level and the search the reader had. Absent:
   * the row has no such group.
   */
  readonly readOptions?: ReactNode | undefined;
  /**
   * The strip of sources (`SourceChips`), which sits last in the filter row and takes the room the row leaves, so that the controls of `readOptions` can sit in the same row before it. The view gives it the tag of each source it
   * has (the hue and the words the Source column says), so that a chip and a row of one source agree. Absent: the row is the find bar and the level filter.
   */
  readonly sources?: ReactElement<SourceChipsProps, typeof SourceChips> | undefined;
  /**
   * What the list says, in the place of its own words ("Waiting for lines…"), when it has no row and the view holds no line either: why nothing streams, which only the host knows ("No source is streaming · 2 failed: Forbidden").
   * It comes after what the view can say better (how far the first screen is, the sources the host hides, the level that hides every line) and offers "Choose sources" with it (see `onSourcesChange`). Absent: the list says
   * what the state of the feed says.
   */
  readonly emptyNotice?: string | undefined;
  /** A button beside `emptyNotice` while the list says it: the way to what the notice is about. */
  readonly noticeAction?: { readonly label: string; readonly onSelect: () => void } | undefined;
  /**
   * A sentence the host adds to the status strip, after the state: how the session ended ("The read ended: 3 sources were not read."), or what a change the reader asked for could not do. It is a polite status, so it is said
   * when it comes, in a region that is always in the strip, empty at rest; the strip stays one line, and a note it cuts has its whole text as its tip. Absent, or only white space: the strip says what it says, and that is, in this order,
   * how many rows a long line shows when a list that wraps has to show fewer than 50 ("Long lines show 43 rows: the log is too tall for more"), in the same region. Without either, the strip says after its numbers what the sources of a session that goes on do when not all of them are read ("Reconnecting…", "Every source has ended", "1 of 3 sources is not read").
   */
  readonly statusNote?: string | undefined;
  /**
   * The list wraps long lines (LOGS-MS D11): a line takes the rows its characters make at the width of the message cell, instead of scrolling sideways. Default false: every line is one row of the density's height, as the mock's list is, and nothing
   * of what follows is made. Wrapped, the rows are not one height: a line's rows are its characters over the columns of the message cell (the text is monospace and breaks anywhere) and are computed; only a line with a character that is not one
   * cell wide (a tab, a wide or a combining character) is measured by the DOM, once, when it first mounts. A line shows at most 50 rows, and a longer one ends with "Show more", a control that expands that one line ("Show less" cuts it again; the
   * expansion is kept while the line is in the buffer). The control is reached through the list and is not a Tab stop of its own: Space on the active line presses it, and so does a click. The content is kept under the height the engines can
   * scroll, 16,000,000 px: when the rows would pass it, a line that is cut shows fewer than 50 rows, and the strip's note says how many ("Long lines show 43 rows: the log is too tall for more") unless the host's `statusNote` is there. A reader at the end
   * stays at the end when the width changes; a reader who scrolled back keeps the line they are looking at, and how far into it, when the width, the density or the sources shown change and when the head goes. Changing it keeps the lines the view holds.
   */
  readonly wrap?: boolean | undefined;
  /**
   * How many lines were written when, as bars over the lines: a feed that can count its lines has them (`LogFeed.countLines`), from the first line with a time on. Default true.
   */
  readonly histogram?: boolean | undefined;
  /**
   * The last lines of a log as a part of another page: as high as its lines, up to this many rows, with no find bar, level filter or status strip. `defaultQuery`, `readOptions`, `sources` and `statusNote` are not used.
   * Absent: the whole view, as high as its place.
   */
  readonly excerpt?: number | undefined;
  /**
   * Everything the view says besides its lines stands in ONE row over them: `start`, the search, the level, `readOptions`, `sources` and `end`. The heads of the columns are read out and not drawn, there is no status strip, and the first line is whole
   * while the list stands at its end. A pause, a list that is scrolled back and a note stand over the end of the last line, with the way back. Absent: the view with its three lines.
   */
  readonly oneRow?: LogViewOneRow | undefined;
} & DataAttributes;

const NO_ITEMS: readonly MenuItem[] = [];

const MAC = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.userAgent);

/** No source is hidden: what a view that is not told is. A constant, so that a view with none hidden passes the same set every render. */
const NO_SOURCES: ReadonlySet<string> = new Set();

/** How often the list may say how far the first screen is, and the strip how many rows a long line shows, in ms: each is a live region, and a source that catches up, or a row the cap loses, must not be a sentence of its own. */
const OPENING_SAID_MS = 1000;

/**
 * The log viewer: a find bar and a level quick filter over a windowed list of lines, and a status strip (design 16 S120). It is fed by a feed (see
 * `LogFeed`): lines are read once per animation frame into a bounded buffer, so a stream of 10,000 lines a second is a frame's worth of work a frame, not a
 * render a line. It follows the end of the log until the reader scrolls up, and says how to get back. It shows where it is (starting, streaming, paused,
 * ended, failed with its cause) and what it dropped. The list is one tab stop; the arrows, Page, Home and End move the active line, and the find field
 * takes Enter and Shift+Enter for the next and previous match. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Logs & history
 */
export function LogView({
  label,
  feed,
  maxLines = DEFAULT_MAX_LINES,
  defaultQuery = '',
  timestamps = 'local',
  controls,
  hiddenSources = NO_SOURCES,
  onSourcesChange,
  readOptions,
  sources,
  emptyNotice,
  statusNote,
  wrap = false,
  excerpt,
  noticeAction,
  oneRow,
  histogram = true,
  ...rest
}: LogViewProps) {
  const whole = excerpt === undefined;
  // The view of a feed is made once for it: the feed gives each line once, so a view made again would have lost every line it had already given. The cap is told to the view that
  // exists in the layout phase of the commit that changes it, which no animation frame comes between: a frame that read in the gap between that commit and its passive effects would
  // find the old cap and evict lines the new one keeps, which cannot be given back. The view is made with the cap this component first had.
  const [firstMaxLines] = useState(maxLines);
  const [firstWrap] = useState(wrap);
  // A feed that replaces the one before is the same log read again, and its view starts from what the view before knew of the sources, so that a source says the same words whether its sibling is on or off and whether the new feed has
  // listed it yet (LOGS-MS D9). The view is made in the render that has the new feed (state adjusted while rendering), from the view that goes.
  const [made, setMade] = useState(() => ({
    feed,
    model: new LogViewModel(feed, { maxLines: firstMaxLines, wrap: firstWrap }),
  }));
  let { model } = made;
  if (made.feed !== feed) {
    model = new LogViewModel(feed, {
      maxLines: firstMaxLines,
      wrap: firstWrap,
      earlier: made.model.sourceMemory(),
    });
    setMade({ feed, model });
  }

  useLayoutEffect(() => {
    model.setMaxLines(maxLines);
  }, [model, maxLines]);
  // Whether the list wraps is the view's own too: told to the view that exists, in the layout phase, so a list that is made wrapped has its rows before the first paint.
  useLayoutEffect(() => {
    model.setWrap(wrap);
  }, [model, wrap]);
  // A view that was hidden heard nothing of its feed. Layout effects run again when it is shown: what may no longer be shown goes, and is drawn gone, before anything is painted.
  const [, redraw] = useReducer((turn: number) => turn + 1, 0);
  useLayoutEffect(() => {
    if (model.checkRevoked()) {
      redraw();
    }
  }, [model]);
  useEffect(() => {
    model.attach();
    return () => {
      model.detach();
    };
  }, [model]);
  // Before the first paint, so a toolbar is drawn with what the view is and not with what a view is before it begins.
  useLayoutEffect(
    () => (controls === undefined ? undefined : bindLogViewControls(controls, model)),
    [controls, model],
  );

  const snapshot = useSyncExternalStore(model.subscribe, model.getSnapshot);
  const strip = useMemo(
    () => ({ tags: snapshot.sourceTags, words: snapshot.sourceWords }),
    [snapshot.sourceTags, snapshot.sourceWords],
  );
  const status = useSyncExternalStore(feed.subscribe, feed.getSnapshot);
  const counts = useLineCounts({ feed, model, hidden: hiddenSources, on: whole && histogram });
  // The list is a polite live region and a screen reader says every change of its words: how far the first screen is changes with each source that catches up, so it is said at most once a second, and the last of them.
  const opening = useThrottled(snapshot.opening, OPENING_SAID_MS);
  // The strip's note of the rows a long line shows is one too: a log that grows while it is too tall lowers the cap a row at a time, and the words that say it come once, and change at most once a second.
  const wrapNote = useThrottled(wrapCapNote(snapshot.wrap?.cap), OPENING_SAID_MS);
  const [options, setOptions] = useState<SearchOptions>({
    query: whole ? defaultQuery : '',
    regex: false,
    caseSensitive: false,
  });
  const single = oneRow !== undefined;
  const listRef = useRef<HTMLDivElement>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const rowRef = useRef<HTMLDivElement>(null);
  const gives = ROOMS.indexOf(oneRow?.room ?? 'wide');
  // The search that has gone behind its glyph and was opened: it has the row until the keyboard leaves it.
  const [seeking, setSeeking] = useState(false);
  const levelGone = gives >= ROOMS.indexOf('last');
  const searchGone = gives >= ROOMS.indexOf('bare');
  const inGlyph = gives >= ROOMS.indexOf('glyph');
  if (seeking && !inGlyph) {
    setSeeking(false);
  }

  useLayoutEffect(() => {
    if (seeking) {
      rowRef.current?.querySelector<HTMLInputElement>('input[type="search"]')?.focus();
    }
  }, [seeking]);

  useLayoutEffect(() => {
    model.setHiddenSources(hiddenSources);
  }, [model, hiddenSources]);

  // A new model (another feed) starts with the search the reader has typed.
  const applySearch = useEffectEvent(() => {
    model.setSearch(options);
  });
  useEffect(() => {
    applySearch();
  }, [model]);

  // A new model (another feed) starts with the level the reader chose, as it starts with the search the reader typed: a feed the host reads again is the same log to the reader. The reader's level is what the level filter and
  // the button of the empty list set, so it is kept as they set it, and told to the model that has none of it before anything is drawn.
  const [level, setLevel] = useState(0);
  const chooseLevel = (rank: number) => {
    setLevel(rank);
    model.setMinRank(rank);
  };

  useLayoutEffect(() => {
    if (level !== 0) {
      model.setMinRank(level);
    }
  }, [model, level]);

  const closeDetails = () => {
    model.closeDetails();
    // What had the focus in the details goes with them, and the list's keys go on from the line.
    listRef.current?.focus({ preventScroll: true });
  };

  const onRootKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // An excerpt has no find bar: the chord is the page's.
    if (!whole) {
      return;
    }

    // From the list and from the details. The find field's own Escape leaves the field.
    if (
      event.key === 'Escape' &&
      snapshot.details !== undefined &&
      event.target instanceof Element &&
      event.target.closest('[data-ov-part="log-details"], [data-ov-part="log-list"]') !== null
    ) {
      event.preventDefault();
      event.stopPropagation();
      closeDetails();
      return;
    }

    // Find in logs: ⌘F on macOS, Ctrl+Shift+F elsewhere (the mock's `host.panel.find`), from anywhere in the view.
    const chord = MAC
      ? event.metaKey && !event.ctrlKey && !event.shiftKey
      : event.ctrlKey && event.shiftKey && !event.metaKey;
    if (chord && !event.altKey && event.key.toLowerCase() === 'f') {
      event.preventDefault();
      const input = rootRef.current?.querySelector('input[type="search"]');
      if (inGlyph) {
        setSeeking(true);
      }

      if (input instanceof HTMLInputElement) {
        input.focus();
        input.select();
      }
    }
  };

  // A stream that was created has started, whatever lines it brought: only a creation that failed (stage `create`) is one that never started. Lines held are proof of a stream that ran too.
  const failed =
    status.state === 'failed' && status.cause !== undefined
      ? failureWords(status.cause, status.cause.stage !== 'create' || snapshot.buffered > 0)
      : undefined;
  // A log that is still starting and has said nothing says so after a while: "Connecting…" for minutes reads as if the answer were on its way.
  const silent = status.state === 'starting' && snapshot.count === 0;
  const [unanswered, setUnanswered] = useState<LogFeed>();
  useEffect(() => {
    if (!silent) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setUnanswered(feed);
    }, NO_ANSWER_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [silent, feed]);
  const empty =
    snapshot.count === 0
      ? emptyText({
          state: status.state,
          filtered: snapshot.minRank > 0,
          buffered: snapshot.buffered,
          opening,
          sourcesHidden: snapshot.sourcesHidden,
          notice: emptyNotice,
          unanswered: unanswered === feed,
        })
      : undefined;
  // The cause is the body of the log only when there is nothing else to say in the body: no line to show and no filter to clear. A filter that hides every
  // line gets its own message and its button, and the cause stays at the foot of the list, as it does when there are lines: the failure is the stream's, and
  // the reader must not have to clear a filter to learn it. The sources the reader hides are a filter too.
  const failureIsBody =
    failed !== undefined && empty !== undefined && !empty.clear && empty.choose !== true;
  const failure =
    failed === undefined ? null : (
      <div className={styles.notice} role="alert">
        <Icon name="status-error" />
        <span className={styles.noticeText}>
          <b>{failed.title}.</b> {failed.message}
        </span>
      </div>
    );

  const lines = (
    <div className={styles.main}>
      <LogList
        model={model}
        snapshot={snapshot}
        label={label}
        listRef={listRef}
        timestamps={timestamps}
        timeColumn={whole || snapshot.timed}
        levelColumn={whole || snapshot.leveled}
        grows={!whole}
        details={whole}
      />
      {empty === undefined ? null : (
        <div className={styles.overlay}>
          {failureIsBody ? (
            <div className={styles.failure} data-ov-body="true">
              {failure}
            </div>
          ) : (
            <div className={styles.empty} role="status">
              {empty.text}
              {empty.clear ? (
                <Button
                  size="compact"
                  onClick={() => {
                    chooseLevel(0);
                    // The button goes with the filter that put it there: the focus it held goes to the list, whose keys work on the lines that come back.
                    listRef.current?.focus();
                  }}
                >
                  Clear filters
                </Button>
              ) : null}
              {noticeAction !== undefined && empty.text === emptyNotice ? (
                <Button size="compact" onClick={noticeAction.onSelect}>
                  {noticeAction.label}
                </Button>
              ) : null}
              {empty.choose === true && onSourcesChange !== undefined ? (
                <Button size="compact" onClick={onSourcesChange}>
                  Choose sources
                </Button>
              ) : null}
            </div>
          )}
        </div>
      )}
      {failed !== undefined && !failureIsBody ? (
        <div className={styles.failure}>{failure}</div>
      ) : null}
    </div>
  );
  const gone: readonly MenuItem[] = levelGone
    ? [
        ...(searchGone
          ? [
              {
                kind: 'action',
                id: 'search',
                label: 'Search logs',
                onSelect: () => {
                  setSeeking(true);
                },
              } as const,
            ]
          : []),
        levelItem(snapshot.minRank, chooseLevel),
      ]
    : NO_ITEMS;
  const set = levelGone
    ? [levelWord(snapshot.minRank), oneRow?.readAs].filter((one) => one !== undefined)
    : [];

  return (
    <div
      {...dataAttributes(rest)}
      ref={rootRef}
      className={styles.root}
      role="group"
      aria-label={`Log, ${label}`}
      data-ov-timestamps={timestamps}
      data-ov-excerpt={whole ? undefined : 'true'}
      data-ov-one-row={single ? 'true' : undefined}
      data-ov-room={oneRow === undefined ? undefined : (oneRow.room ?? 'wide')}
      style={{ '--_most': excerpt }}
      onKeyDown={onRootKeyDown}
    >
      {whole ? (
        <div
          ref={rowRef}
          className={styles.filters}
          data-ov-seeking={inGlyph && seeking ? '' : undefined}
          data-ov-search-glyph={inGlyph ? '' : undefined}
          role="group"
          aria-label="Log filters"
          data-ov-tone={oneRow?.tone}
        >
          {oneRow?.start}
          <FindBar
            options={options}
            onOptionsChange={(next) => {
              setOptions(next);
              model.setSearch(next);
            }}
            search={snapshot.search}
            model={model}
            listRef={listRef}
            inField={single}
            steps={gives < ROOMS.indexOf('menus') || (inGlyph && seeking)}
            onLeave={
              inGlyph
                ? () => {
                    setSeeking(false);
                  }
                : undefined
            }
          />
          {inGlyph && !searchGone ? (
            <IconButton
              icon="search"
              label="Search logs"
              variant="ghost"
              pressed={options.query !== ''}
              data-ov-part="search-glyph"
              onClick={() => {
                setSeeking(true);
              }}
            />
          ) : null}
          {levelGone ? null : gives < ROOMS.indexOf('menus') ? (
            <LevelFilter rank={snapshot.minRank} onChange={chooseLevel} />
          ) : (
            <LevelMenu
              rank={snapshot.minRank}
              onChange={chooseLevel}
              iconOnly={gives >= ROOMS.indexOf('tight') && snapshot.minRank === 0}
            />
          )}
          {set.length === 0 ? null : (
            <span className={styles.set} data-ov-part="log-set" data-ov-tip={set.join('\n')}>
              {set.map((word) => (
                <span key={word}>{word}</span>
              ))}
            </span>
          )}
          {readOptions === undefined || levelGone ? null : (
            <div className={styles.readOptions} data-ov-part="read-options">
              {readOptions}
            </div>
          )}
          {sources === undefined ? (
            oneRow?.keepsSources === true && gives < ROOMS.indexOf('glyph') ? (
              <span className={styles.sourcesRoom} data-ov-part="sources-room" />
            ) : null
          ) : (
            <SourceTagsContext.Provider value={strip}>{sources}</SourceTagsContext.Provider>
          )}
          {oneRow?.end === undefined ? null : <div className={styles.end}>{oneRow.end(gone)}</div>}
        </div>
      ) : null}
      {whole ? (
        <>
          {counts === undefined || counts.steps.length === 0 ? null : (
            <CountStrip
              counts={counts}
              minRank={snapshot.minRank}
              timestamps={timestamps}
              at={snapshot.at}
              oldest={snapshot.oldest}
              onGo={(us) => {
                model.goTo(us);
              }}
            />
          )}
          <div className={styles.body}>
            <div className={styles.split}>
              <div className={styles.content}>
                {lines}
                <StatusStrip
                  model={model}
                  state={status.state}
                  paused={status.paused}
                  hostNote={statusNote}
                  wrapNote={wrapNote}
                  sources={status.sources}
                  following={snapshot.following}
                  seat={oneRow?.status}
                  onResume={() => {
                    feed.resume();
                    // The button goes with the pause: the focus it held goes to the list, as it does for Jump to latest.
                    listRef.current?.focus();
                  }}
                  onJumpToLatest={() => {
                    model.jumpToLatest();
                    listRef.current?.focus();
                  }}
                />
              </div>
              {snapshot.details === undefined ? null : (
                <LineDetails
                  feed={feed}
                  line={snapshot.details}
                  timestamps={timestamps}
                  onClose={closeDetails}
                />
              )}
            </div>
          </div>
        </>
      ) : (
        lines
      )}
    </div>
  );
}
