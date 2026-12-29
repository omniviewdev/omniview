import { Button, useWidth } from '@omniviewdev/kit';
import { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { createPortal } from 'react-dom';
import { platformOf } from '../../core/chords';
import { HOST, type Session, type SessionId } from '../../core/panel';
import { focusIsFree } from '../bodyFocus';
import { copyToClipboard } from '../logs/clipboard';
import { useOptionalPanel } from '../context';
import { PRESS } from '../linkPress';
import { PanelEmpty } from '../PanelEmpty';
import { BesideButtons, useBesideEntry } from '../Beside';
import { SessionPlace, useOtherPage } from '../SessionPlace';
import { useStatusSeat } from '../status';
import { usePaneRoom, usePaneSeat } from '../panes/room';
import { useMaybeRenaming } from '../renaming';
import { useCommandChord } from '../../chords/useKeymap';
import { readAppearance, SWATCH_ROLES } from './appearance';
import type { EngineLoader, ResolvedFile } from './engine';
import { offersTakeBack, type TerminalFeedHandle, type TerminalFeedSnapshot } from './feed';
import { accessibleViewWords, createReaderSession, useAccessibleView } from './accessible';
import { createFindSession, useTerminalFind } from './find';
import { useCommandGutter } from './gutter/useCommandGutter';
import { fileManagerName } from './links/links';
import { integrationWords } from './integration';
import type { BellMarks } from './bells';
import type { PasteGuard } from './pasteGuard';
import { readLayout, type KeyboardHost } from './layout';
import type { PreferencesSource } from './preferences';
import { loadXtermEngine } from './loadEngine';
import { useTerminalLinks, useTerminalMenu } from './menu';
import { createScreen } from './screen';
import { screenReaderWords, type ScreenReaderSource } from './screenReader';
import { laneOf } from './state';
import { HELD_RENAME, NO_DIRECTORY, NO_PANES, NO_ROOM, TerminalToolbar } from './TerminalToolbar';
import type { TerminalSessions } from './TerminalSessions';
import {
  TERMINAL_GONE,
  TERMINAL_ICON,
  TERMINAL_SOUGHT,
  TERMINAL_UNREAD,
  UNREAD_CAUSE,
} from './tool';
import styles from './TerminalBody.module.css';
import { atMost } from '../../within';

// The body of a terminal session in the panel (docs/ui-next/status/T1.md, "The body"): one row with whose terminal it is, how it stands and the tools, the screen under it, and the words a person who cannot see them is told. The panel keeps
// every body mounted from the first time it is shown until its session closes, so what a body does while it is NOT on screen is decided here and in `screen.ts`: it draws nothing, and it does not stop reading. The
// emulator's state (its screen, its scrollback) stays, and so does the screen's own listener on the feed: a hidden screen goes on reading, parsing and acknowledging what the process writes, in frames of a smaller share,
// so that a build in a session that is not shown is never stalled by the view. What is released while it is hidden is what only a screen on show needs: the lane's listener on the feed, the
// size observer and the measure, and the GPU context.
//
// The feed is the REGISTRY's, and the registry may change which feed a session has: it adopts a terminal that came back after a reload (the body of the saved tab can render before it did), it swaps the feed for a fresh attach feed
// when the person takes a terminal back, and it puts a new terminal's feed in the session of an ended one when the person restarts it (the screen goes on with it: the emulator is the same, so the transcript stays above the new shell). The body reads it from the registry's own word of the change (`subscribeFeeds`) and makes a screen FOR A FEED: a new feed object for the same session is a new screen, the old one
// disposed with its emulator, and the new feed's replay applied on a fresh emulator as at a reload. A call of the registry in a render is not enough: the React Compiler keeps a call by what it is given (the registry and the id),
// and neither changes with the feed.

/** How long Copy confirms itself with a check (the mock's `confirmCopy`, and the Logs toolbar's). */
const CONFIRM_MS = 2_000;

/** The width of a pane, in px, under which its row keeps the tools a hand reaches for and leaves the others to the menu. */
const NARROW = 560;

const COPY_FAILED =
  "Couldn't copy. The clipboard isn't available here. Copy the selection with the keyboard.";

/** The theme's own attributes on the root: a change to any of them is a new look for the screen. */
const LOOK = ['data-ov-theme', 'data-ov-theme-revision', 'data-ov-text-size', 'data-ov-density'];

const nothing = (): (() => void) => () => undefined;

/** Asks for a frame; returns what cancels it. */
const frameOf = (callback: () => void): (() => void) => {
  const id = requestAnimationFrame(callback);
  return () => {
    cancelAnimationFrame(id);
  };
};

/** Observes the size of an element: before paint, once a frame at most (the browser's own rule for a resize observer). Where there is no observer (a test), there is no size to follow. */
const observeSize = (element: HTMLElement, callback: () => void): (() => void) => {
  if (typeof ResizeObserver === 'undefined') {
    return nothing();
  }

  const observer = new ResizeObserver(callback);
  observer.observe(element);
  return () => {
    observer.disconnect();
  };
};

/** Resolves when the font is loaded; a font the page does not have (or a page with no font loading) resolves at once, and a font that is slow does not hold the terminal for more than a second and a half. */
const fontsReady = async (font: string): Promise<void> => {
  const fonts = document.fonts as FontFaceSet | undefined;
  if (fonts === undefined) {
    return;
  }

  try {
    await atMost(fonts.load(font), 1_500);
  } catch {
    // A font that cannot load is the fallback's.
  }
};

/** A number for each feed the body has made a screen for: a screen is for a feed, so a feed that comes after another is a new screen, whatever the session says. */
const feedKeys = new WeakMap<TerminalFeedHandle, number>();
let feedCount = 0;

function keyOfFeed(feed: TerminalFeedHandle, sessions: TerminalSessions): number {
  let key = feedKeys.get(feed);
  if (key === undefined) {
    // A feed a restart made continues the one it replaced, and its screen: the transcript of the ended terminal stays above the new shell. Any other feed is a new screen.
    const earlier = sessions.restartedFrom(feed);
    if (earlier === undefined) {
      feedCount += 1;
      key = feedCount;
    } else {
      key = keyOfFeed(earlier, sessions);
    }

    feedKeys.set(feed, key);
  }

  return key;
}

/**
 * Whether the lane offers to take the session's terminal back now: the registry can, and the tab that took it from this page has gone (`free`). While that tab lives there is no button: the tab that lost the terminal offers it
 * when the taker closes or detaches. The registry answers by the feed's status, so the status is an argument: the compiler keeps a call by what it is given, and a status that changed is a new object.
 */
function canTakeBack(
  sessions: TerminalSessions,
  id: SessionId,
  status: TerminalFeedSnapshot,
): boolean {
  return status.state === 'ended' && offersTakeBack(status.detached) && sessions.canTakeBack(id);
}

/**
 * Whether the lane offers Restart now: the session's terminal is over for good (the producer says so: its feed has a restart) and the registry can make a new one. The status is an argument, as for `canTakeBack`: the compiler keeps a call by what it
 * is given, and a status that changed is a new object.
 */
function canRestart(
  sessions: TerminalSessions,
  id: SessionId,
  status: TerminalFeedSnapshot,
): boolean {
  return (status.state === 'ended' || status.state === 'failed') && sessions.canRestart(id);
}

type TerminalBodyProps = {
  /** Where the session's feed is held. */
  readonly sessions: TerminalSessions;
  readonly session: Session;
  /** The panel is open and this is the session on screen. */
  readonly visible: boolean;
  /** Where the emulator's code comes from: the lazy chunk by default; a test or a probe gives its own. */
  readonly load?: EngineLoader | undefined;
  /** The window's one screen reader choice (`screenReader.ts`): the emulator is made in it and follows it, and the description says which it is. */
  readonly screenReader: ScreenReaderSource;
  /** The person's terminal settings (`preferences.ts`): the emulator is made in them and follows them while it lives. Absent: the theme's own look and the host's defaults. */
  readonly preferences?: PreferencesSource | undefined;
  /** The bell marks of the tabs (`bells.ts`): a bell in this terminal while it is not shown marks its tab, and the mark ends when it is shown. Absent: no mark. */
  readonly bells?: BellMarks | undefined;
  /** The window's paste question (`pasteGuard.ts`): a multi-line paste in this terminal waits in it for the person's answer when the setting says so. Absent: every paste goes at once. */
  readonly pastes?: PasteGuard | undefined;
  /** The session as its tab names it, with the ordinal of a twin (`zsh (2)`: the panel's rule): the emulator's input is named by it. Absent, the title and the scope are. */
  readonly name?: string | undefined;
  /** Opens a new terminal where this session's terminal is (the menu's "New terminal here"): the window's own way to do it, which asks the session's feed where it is. Absent: the menu has no such item. */
  readonly onNewHere?: ((session: SessionId) => void) | undefined;
  /** Splits the terminal: a NEW terminal where this one is, in a pane beside it (the toolbar's Split terminal), given the length the deck says the panes would share. Absent: the toolbar has no Split. */
  readonly onSplit?: ((session: SessionId, extent: number) => void) | undefined;
  /** Whether this terminal can say where it is, which a split needs: the host's fact (the feed's `directory`). */
  readonly canSplit?: boolean | undefined;
};

/**
 * The body of a Terminal session. A session with no feed (restored from the last run: the host keeps no output across a restart, or its terminal is not adopted yet) has nothing to draw: it says that the terminal is looked for, or could not be read, or else that the earlier output is gone
 * and how to get a shell again, in the empty state the panel has for it, and draws the screen when the registry gives it a feed.
 */
export function TerminalBody({
  sessions,
  session,
  visible,
  load,
  screenReader,
  preferences,
  bells,
  pastes,
  name,
  onNewHere,
  onSplit,
  canSplit,
}: TerminalBodyProps) {
  const feed = useSyncExternalStore(sessions.subscribeFeeds, () => sessions.feedOf(session.id));
  // The person pressed a control in the lane (Take it back) and wants the keyboard in the screen the registry makes for it: the request lives here, which that screen does not replace.
  const keyboard = useRef<Element | null>(null);
  if (feed === undefined) {
    // Nothing is said of a saved terminal that the host has not spoken of (`createTerminals`).
    const said =
      session.state === 'starting'
        ? TERMINAL_SOUGHT
        : session.cause === UNREAD_CAUSE
          ? TERMINAL_UNREAD
          : TERMINAL_GONE;
    return <PanelEmpty icon={TERMINAL_ICON} title={said.title} hint={said.hint} />;
  }

  const takeBack = () => {
    keyboard.current = document.activeElement;
    // The registry says whether it gave the session another feed. A press that left the feed as it was leaves no new screen to take the keyboard, and the request must not wait for another feed that comes by itself.
    void sessions.takeBack(session.id).then((swapped) => {
      if (!swapped) {
        keyboard.current = null;
      }
    });
  };

  // The person restarts the session (the lane's Restart, or Enter in its screen) and wants the keyboard in the new shell: the request lives here, which the screen that goes on with the new feed does not replace. A press that starts nothing
  // leaves no request behind.
  const restart = (): boolean => {
    keyboard.current = document.activeElement;
    const done = sessions.restart(session.id);
    if (!done) {
      keyboard.current = null;
    }

    return done;
  };

  const takeKeyboard = () => {
    const owner = keyboard.current;
    keyboard.current = null;
    // Replacing the screen removes its focused control. A different control,
    // even another panel button, is a new choice and keeps the keyboard.
    return (
      owner !== null &&
      (document.activeElement === owner ||
        (!owner.isConnected && document.activeElement === document.body))
    );
  };

  return (
    <TerminalView
      key={keyOfFeed(feed, sessions)}
      sessions={sessions}
      session={session}
      feed={feed}
      visible={visible}
      load={load ?? loadXtermEngine}
      screenReader={screenReader}
      preferences={preferences}
      bells={bells}
      pastes={pastes}
      name={name}
      takeBack={takeBack}
      restart={restart}
      takeKeyboard={takeKeyboard}
      onNewHere={onNewHere}
      onSplit={onSplit}
      canSplit={canSplit === true}
    />
  );
}

type TerminalViewProps = {
  readonly sessions: TerminalSessions;
  readonly session: Session;
  readonly feed: TerminalFeedHandle;
  readonly visible: boolean;
  readonly load: EngineLoader;
  readonly screenReader: ScreenReaderSource;
  readonly preferences: PreferencesSource | undefined;
  readonly bells: BellMarks | undefined;
  readonly pastes: PasteGuard | undefined;
  readonly name: string | undefined;
  /** The person pressed Take it back in the lane: asks the registry to take the terminal back, and keeps the request for the keyboard. */
  readonly takeBack: () => void;
  /** The person asked to restart the session: asks the registry to start a new terminal in it, keeps the request for the keyboard, and says whether the registry did. */
  readonly restart: () => boolean;
  /** Whether the person pressed a control in the lane that asked for the keyboard, once: true the first time it is asked after the press. */
  readonly takeKeyboard: () => boolean;
  /** Opens a new terminal where this one is (the menu's "New terminal here"): the window's own way to do it. Absent: the menu has no such item. */
  readonly onNewHere: ((session: SessionId) => void) | undefined;
  readonly onSplit: ((session: SessionId, extent: number) => void) | undefined;
  readonly canSplit: boolean;
};

function TerminalView({
  sessions,
  session,
  feed,
  visible,
  load,
  screenReader,
  preferences,
  bells,
  pastes,
  name,
  takeBack,
  restart,
  takeKeyboard,
  onNewHere,
  onSplit,
  canSplit,
}: TerminalViewProps) {
  const host = useRef<HTMLDivElement>(null);
  const room = usePaneRoom();
  const seat = usePaneSeat();
  const hintId = useId();
  const platform = platformOf(navigator);
  const label =
    name ?? (session.scope === '' ? session.title : `${session.title} · ${session.scope}`);
  // In a group of panes the input says which pane it is in and how many there are, so that a screen reader announces it when the keyboard arrives (the pane chords).
  const input = `Terminal input, ${seat === null || seat.count < 2 ? '' : `pane ${String(seat.index + 1)} of ${String(seat.count)}, `}${label}`;
  // The find bar's session is made before the screen: the screen's keys (the find chord, F3, Escape) open the bar, step the find and close the bar through it, and `useTerminalFind` below draws the bar once the screen is there.
  const [finding] = useState(createFindSession);
  // The screen's chord for the accessible scrollback view opens it through this, which the view's hook below fills once the screen is there.
  const [readerSession] = useState(createReaderSession);
  const [screen] = useState(() => {
    const made = createScreen({
      feed,
      load,
      // The swatches are in the body, around the screen's element: found from it, so no ref is read while this renders.
      appearance: (element) =>
        readAppearance(
          element.closest('[data-shell-part="terminalBody"]') ?? element,
          preferences?.getSnapshot(),
        ),
      preferences,
      layout: async () => readLayout(navigator as KeyboardHost),
      onBell: () => {
        bells?.ring(session.id);
      },
      askPaste:
        pastes === undefined
          ? undefined
          : (request) => {
              pastes.ask({ ...request, name: label, owner: session.id });
            },
      platform,
      label: input,
      descriptionId: hintId,
      screenReader,
      frame: frameOf,
      observe: observeSize,
      fontsReady,
      copy: copyToClipboard,
      onFind: finding.open,
      onFindStep: finding.step,
      onFindClose: finding.closeIfOpen,
      onAccessibleView: () => {
        readerSession.open();
      },
      // Enter in the screen of a session that is over asks to restart it (the lane's Restart is the same press): what the ended feed still holds is drawn first, because the registry lets that feed go with the swap.
      onRestart: () => {
        if (!sessions.canRestart(session.id)) {
          return false;
        }

        made.flush();
        return restart();
      },
    });
    return made;
  });
  // A restart puts a new feed in the session: the screen goes on with it, and the one it had before is let go of. The first feed is the one the screen was made with.
  const followed = useRef(feed);
  useEffect(() => {
    if (followed.current !== feed) {
      followed.current = feed;
      screen.continueWith(feed);
    }
  }, [screen, feed]);
  const view = useSyncExternalStore(screen.subscribe, screen.getSnapshot);
  const find = useTerminalFind({ screen, visible, ready: view.ready, session: finding });
  const reader = useAccessibleView({ screen, visible, session: readerSession });
  const openReaderNow = reader.open;
  // The lane reads the feed's status only while the body is on screen: this listener is the lane's, and it is released while the body is hidden. The screen keeps its own (it goes on reading and acknowledging while hidden), besides the registry's.
  const status = useSyncExternalStore(visible ? feed.subscribe : nothing, feed.getSnapshot);
  // The description says whether the output is read aloud: the same rule as the lane, so a hidden body holds no listener on the window's choice, and reads it again when it is shown.
  const reading = useSyncExternalStore(
    visible ? screenReader.subscribe : nothing,
    screenReader.getSnapshot,
  );
  const [copies, setCopies] = useState(0);
  const [copied, setCopied] = useState(false);
  const [announcement, setAnnouncement] = useState<
    { readonly id: number; readonly text: string } | undefined
  >(undefined);

  // The element the emulator draws in is this component's; the screen is gone with it (once), and so are the emulator and its listeners.
  useEffect(() => {
    const element = host.current;
    if (element === null) {
      return undefined;
    }

    screen.mount(element);
    return () => {
      screen.dispose();
    };
  }, [screen]);

  // On screen or not: the screen shows itself the first time (it makes the emulator then), and while it is hidden it lets go of what only a screen on show needs (the observer, the measure, the GPU context) and goes on reading the feed.
  useEffect(() => {
    if (visible) {
      screen.show();
    } else {
      screen.hide();
    }
  }, [screen, visible]);

  // The terminal is gone (its session closed): what it asked of the person goes with it, and nothing is pasted into a terminal that is not there.
  useEffect(
    () => () => {
      pastes?.drop(session.id);
    },
    [pastes, session.id],
  );

  // A bell marked this tab while its terminal was not shown: showing it ends the mark, and so does closing it (the body is gone with the session).
  useEffect(() => {
    if (visible) {
      bells?.clear(session.id);
    }
  }, [bells, session.id, visible]);
  useEffect(
    () => () => {
      bells?.clear(session.id);
    },
    [bells, session.id],
  );

  // The shell said its name and the tab was renamed: the emulator's input is named again, so that what a screen reader says for it is what the tab says.
  useEffect(() => {
    screen.rename(input);
  }, [screen, input]);

  // A new theme, a new text size or a new density is a new look: the root says so by its attributes, and the screen reads its swatches again.
  useEffect(() => {
    const observer = new MutationObserver(() => {
      screen.refresh();
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: LOOK });
    return () => {
      observer.disconnect();
    };
  }, [screen]);

  // The user started this session and wants to type in it (S116a), or pressed Take it back in the lane and wants to type in the terminal the registry made a screen for: once its screen is there and its process is, the
  // keyboard goes in, unless the person went somewhere else meanwhile. Both requests are spent when the keyboard is due, wherever it goes.
  // Finished screens still accept pane navigation for scrollback and restart.
  const canEnter =
    status.state === 'running' || status.state === 'ended' || status.state === 'failed';
  // A press can ask for the keyboard of a terminal that is already on screen and running (the same command pressed twice, its tab chosen again): nothing else changes for this body then, so it watches the panel's asks and wakes on one.
  const keyboardAsked = useSyncExternalStore(sessions.subscribeKeyboard, sessions.keyboardAsks);
  useEffect(() => {
    if (!visible || !view.ready || !canEnter) {
      return;
    }

    const started = sessions.takeFocus(session.id);
    const pressed = takeKeyboard();
    if (started || (pressed && focusIsFree())) {
      screen.focus();
    }
  }, [screen, sessions, session.id, visible, view.ready, canEnter, takeKeyboard, keyboardAsked]);
  // A request to show a command (the finished-command notice's Show): once this body is on screen and its screen is there, the view moves to the command, and the keyboard goes in the terminal, which the person asked for by pressing Show,
  // wherever it was. The registry keeps the request until it is taken; a command the screen no longer holds is said, and the request is spent all the same.
  const jump = useSyncExternalStore(sessions.subscribeJumps, () =>
    sessions.pendingJump(session.id),
  );
  useEffect(() => {
    if (jump === undefined || !visible || !view.ready) {
      return;
    }

    const generation = sessions.jumpGeneration(session.id);
    const command = sessions.takeJump(session.id);
    if (command !== undefined) {
      screen.commands.reveal(command, generation);
      screen.focus();
    }
  }, [screen, sessions, session.id, jump, visible, view.ready]);
  // A request for the accessible scrollback view (the palette's command): once this body is on screen and its screen is there, the view opens and takes the keyboard. A request for a body that is not shown waits for it.
  const readingAsked = useSyncExternalStore(sessions.subscribeReadings, () =>
    sessions.pendingReading(session.id),
  );
  useEffect(() => {
    if (readingAsked && visible && view.ready && sessions.takeReading(session.id)) {
      openReaderNow();
    }
  }, [sessions, session.id, readingAsked, visible, view.ready, openReaderNow]);
  // The lane offers the way back for a terminal that this page lost and that nobody holds now.
  const takeable = canTakeBack(sessions, session.id, status);
  // The lane offers Restart for a terminal that is over for good, and Enter in the screen is its key. What the ended feed still holds is drawn first: the registry lets that feed go with the swap, and what was not drawn would be lost.
  const restartable = canRestart(sessions, session.id, status);
  const restartNow = (): boolean => {
    if (!canRestart(sessions, session.id, feed.getSnapshot())) {
      return false;
    }

    screen.flush();
    return restart();
  };

  useEffect(() => {
    if (!copied) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setCopied(false);
    }, CONFIRM_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [copied, copies]);

  const say = (text: string) => {
    setAnnouncement((last) => ({ id: (last?.id ?? 0) + 1, text }));
  };

  const renaming = useMaybeRenaming();
  const rename = () => {
    renaming?.request(session.id);
  };

  const copy = () => {
    void screen.copy().then((done) => {
      if (done) {
        setCopied(true);
        setCopies((count) => count + 1);
        say('Selection copied');
      } else {
        say(COPY_FAILED);
      }
    });
  };

  // The context menu on the window's menu host and the links in the output (T3a): the screen's element carries the menu's trigger, Find is the bar's, and Copy is the toolbar's own copy, so it confirms itself the same way. A link's
  // tooltip is drawn where the pointer is on one, and the screen is given links only when the window can open an address.
  const here =
    onNewHere === undefined
      ? undefined
      : {
          open: () => {
            onNewHere(session.id);
          },
          available: feed.directory !== undefined,
        };
  // The file links (#696 steps 4 and 5): the session's feed resolves a candidate on the host's disk (a terminal of a plugin has no such feed: no file links), and following one is the host's `openFile` (the window's default reveals the file in the
  // file manager and copies the path; an editor registers its own). The terminal never calls the reveal binding itself.
  const fileLinks = useMemo(
    () => ({
      feed,
      fileManager: fileManagerName(navigator.platform),
      openFile: (file: ResolvedFile) => {
        void sessions.openFile(
          { path: file.path, line: file.line, col: file.col },
          { session: session.id, rowDirectory: file.rowDirectory ?? '' },
        );
      },
    }),
    [feed, sessions, session.id],
  );
  const links = useTerminalLinks({ screen, sessions, platform, files: fileLinks });
  // "Open link": the keyboard's way to the links in view (web addresses where the window can open one, files where the feed can resolve them: a link that does nothing is not drawn).
  const viewFiles = links.files;
  const menuLinks = useMemo(() => {
    const web = sessions.canOpenExternal();
    if (!web && viewFiles === undefined) {
      return undefined;
    }

    return {
      open: sessions.openExternal,
      follows: web ? sessions.canFollow : () => false,
      ...(viewFiles === undefined
        ? {}
        : {
            files: { ...viewFiles, open: fileLinks.openFile, fileManager: fileLinks.fileManager },
          }),
    };
  }, [sessions, viewFiles, fileLinks]);
  const splitReason =
    onSplit === undefined
      ? undefined
      : !canSplit
        ? NO_DIRECTORY
        : room === null
          ? NO_PANES
          : room.fits
            ? undefined
            : NO_ROOM;
  const splitNow =
    onSplit === undefined || room === null || splitReason !== undefined
      ? undefined
      : () => {
          onSplit(session.id, room.extent());
        };
  const besideEntry = useBesideEntry(session.id);
  const menu = useTerminalMenu({
    beside:
      besideEntry === undefined
        ? undefined
        : {
            label: besideEntry.label,
            ...(besideEntry.reason === undefined
              ? { run: besideEntry.run }
              : { reason: besideEntry.reason }),
          },
    rename:
      renaming === null
        ? undefined
        : session.held === true
          ? { reason: HELD_RENAME }
          : { run: rename },
    split:
      splitNow !== undefined
        ? { run: splitNow }
        : splitReason === undefined
          ? undefined
          : { reason: splitReason },
    sessionId: session.id,
    screen,
    status,
    openFind: find.open,
    copy,
    here,
    links: menuLinks,
  });
  // The marks of the shell's integration: the tooltip of a command's mark, and what a jump or a selection did said in the live region.
  const gutter = useCommandGutter({ screen, say });

  const own =
    view.error === undefined
      ? laneOf(status)
      : { words: 'The terminal view could not be loaded.', note: `${view.error}.` };
  // A shell that its connection's move ended says that, and not only that it ended.
  const lane =
    session.moved !== undefined && (session.state === 'ended' || session.state === 'failed')
      ? { words: own.words, note: session.moved }
      : own;
  const tier = integrationWords(status);
  const toggle = useCommandChord('host.panel.toggle', { platform, native: true });
  const hint = `Escape and Tab go to the shell. Press F6 to move to the next part of the window${platform === 'mac' && toggle !== undefined ? `, or ${toggle.text} to hide the panel` : ''}. ${screenReaderWords(reading, platform)} ${accessibleViewWords(platform)}${tier === undefined ? '' : ` Shell integration. ${tier.text}`}`;

  const row = useRef<HTMLDivElement>(null);
  const narrow = useWidth(row, NARROW) < NARROW;
  const other = useOtherPage(session.context);
  const panel = useOptionalPanel();
  const { route } = session;
  const connection = session.context?.connection?.name;
  const seatInBar = useStatusSeat(visible && (seat === null || seat.active));
  const said = lane.words === '' ? 'Running' : lane.words;

  return (
    // The keyboard comes in: the file links of the lines in view are asked about now, so that the first Open link of a person who never touches the pointer already lists them (the host answers from its cache of 10 s).
    <div
      className={styles.terminal}
      data-shell-part="terminalBody"
      data-shell-keyboard="own"
      onFocus={() => {
        void viewFiles?.warm();
      }}
    >
      <div
        ref={row}
        className={styles.row}
        data-shell-part="terminalRow"
        data-tone={other === undefined ? undefined : 'warning'}
      >
        <SessionPlace
          session={session}
          other={other}
          home={session.plugin === HOST ? 'This computer' : undefined}
        />
        <div className={styles.lane} role="status" data-shell-part="terminalLane">
          {lane.words === '' ? null : (
            <>
              <span className={styles.laneWords}>{lane.words}</span>
              {lane.note === '' ? null : (
                <>
                  {' '}
                  <span className={styles.laneNote}>{lane.note}</span>
                </>
              )}
            </>
          )}
          {takeable ? (
            <div className={styles.laneActions}>
              <Button size="row" data-shell-part="terminalTakeBack" onClick={takeBack}>
                Take it back
              </Button>
            </div>
          ) : null}
          {restartable ? (
            <div className={styles.laneActions}>
              <Button size="row" data-shell-part="terminalRestart" onClick={restartNow}>
                Restart
              </Button>
            </div>
          ) : null}
        </div>
        {other === undefined ||
        route === undefined ||
        panel === null ||
        connection === undefined ? null : (
          <Button
            size="row"
            data-shell-part="terminalShow"
            onClick={() => {
              panel.linkOf(route).open(PRESS);
            }}
          >
            {`Show ${connection}`}
          </Button>
        )}
        <BesideButtons id={session.id} />
        <TerminalToolbar
          narrow={narrow}
          menu={menu.button}
          selected={view.selected}
          copied={copied}
          finding={find.isOpen}
          platform={platform}
          onFind={find.isOpen ? find.close : find.open}
          onClear={() => {
            screen.clear();
          }}
          onCopy={copy}
          onRename={renaming === null || session.held === true ? undefined : rename}
          renameReason={session.held === true ? HELD_RENAME : undefined}
          onSplit={splitNow}
          splitReason={splitReason}
        />
      </div>
      <div className={styles.main}>
        <div
          ref={host}
          className={styles.screen}
          data-shell-part="terminalScreen"
          tabIndex={-1}
          {...menu.host}
        />
        {find.element}
        {reader.element}
        {links.element}
        {gutter.element}
      </div>
      {seatInBar === null
        ? null
        : createPortal(
            <span className={styles.said}>
              <span>{said}</span>
            </span>,
            seatInBar,
          )}
      <span id={hintId} className={styles.hint}>
        {hint}
      </span>
      <span key={announcement?.id} className={styles.live} aria-live="polite">
        {announcement?.text}
      </span>
      <div className={styles.swatches} aria-hidden="true">
        {SWATCH_ROLES.map((role) => (
          <span key={role} data-swatch={role} />
        ))}
        <span data-swatch="font" />
      </div>
    </div>
  );
}
