import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import type { Platform } from '../../../core/chords';
import type {
  FileCandidates,
  FileLinkHandler,
  FileLinkHover,
  LinkHover,
  ResolvedFile,
} from '../engine';
import type { TerminalFeedHandle } from '../feed';
import type { TerminalScreen } from '../screen';
import type { TerminalSessions } from '../TerminalSessions';
import { followsWith, followWords, hostOf, positionWords, revealWords } from './links';
import styles from './LinkTip.module.css';

// The links in a terminal's output (T3a): a web address the emulator finds is a link the pointer can hover and click, and the host decides what a click does. VS Code and JetBrains ask for Command (Control elsewhere) with
// the click, so a plain click selects text as it always did, and say so in a tooltip when the pointer is on a link (the words are VS Code's, `links.ts`). The address opens outside the app, through the registry (`openExternal`), which
// is the window's own way to open one; a window that has none gets no link at all: a link that does nothing is not drawn, and its tooltip is never shown.
//
// The tooltip covers output, so it can be put away without moving the pointer (WCAG 1.4.13, Content on Hover or Focus, "dismissible"): Escape hides it, while it is shown and only then (a listener on the window, in the capture phase, added when
// the tooltip appears and removed when it goes), and the key is neither stopped nor cancelled: the terminal and the window get it as they always did. The tooltip stays away for that link until the pointer has left it. The emulator reports
// the pointer leaving a link and then the same link, in one task, when it reads a row again with the pointer where it was (output on the row, a link that wraps onto the next row), so a leave forgets the dismissal only when the link is not
// reported again before the task ends.

export type TerminalLinksScreen = Pick<TerminalScreen, 'setLinks'> &
  Partial<Pick<TerminalScreen, 'setFileLinks' | 'directoryAt' | 'fileCandidatesInView'>>;

export type TerminalLinksOptions = {
  /** The screen of the session. Before there is one (`undefined`) there are no links. */
  readonly screen: TerminalLinksScreen | undefined;
  readonly sessions: Pick<TerminalSessions, 'canOpenExternal' | 'canFollow' | 'openExternal'>;
  readonly platform: Platform;
  /** The file links (#696 step 4): what resolves a candidate and says what runs (the session's feed), and how a path is copied until the editor opens files. Absent: no file links (a terminal of a plugin has no disk of this machine to look at). */
  readonly files?: TerminalFileLinks | undefined;
};

export type TerminalFileLinks = {
  readonly feed: Pick<TerminalFeedHandle, 'resolveLink' | 'busy'>;
  /** What following a file link does: the host's `openFile` (reveal in the file manager and copy the path, by default). */
  readonly openFile: (file: ResolvedFile) => void;
  /** The name of the platform's file manager, for the words of the tooltip and the menu. */
  readonly fileManager: string;
};

export type TerminalLinks = {
  /** The tooltip of the link the pointer is on, and nothing (no element, no node) while it is on none. Draw it anywhere in the body: it is a popover, and the window's. */
  readonly element: ReactNode;
  /** The file links in view, for the keyboard (`Open link` in the context menu): `warm` asks the host about the candidates of the lines in view, `inView` is what it found, as of the last `warm`. Absent: no file links. */
  readonly files?:
    | { readonly inView: () => readonly ResolvedFile[]; readonly warm: () => Promise<void> }
    | undefined;
};

type LinkTipProps = {
  readonly x: number;
  readonly y: number;
  readonly words: string;
  /** The first line after the words, whole: the host a web link goes to (as the browser reads it) or the path of a file link. */
  readonly primary: string;
  /** What follows it, clamped in the picture and whole in the document: the target of a web link or where in a file a link goes. Absent: nothing follows. */
  readonly secondary?: string | undefined;
};

/** What a tooltip is shown for: a link as the emulator reports it, and for a file link what the host resolved (its `uri` is then a key of the link and no address). */
type Shown = LinkHover & { readonly file?: FileLinkHover | undefined };

/** Whether two reports are of one link: the emulator reports a link by its address and where its first cell is, so a pointer that moves along a link, or comes back to it, is on the same one. */
function sameLink(a: LinkHover | undefined, b: LinkHover | undefined): boolean {
  if (a === undefined || b === undefined) {
    return false;
  }

  return a.uri === b.uri && a.x === b.x && a.y === b.y;
}

/** The link whose tooltip Escape put away, and whether the emulator has said since that the pointer left it (and has not said the link again). */
type Dismissed = { readonly link: LinkHover; left: boolean };

/** The most candidates of a line the host is asked about: the matcher gives at most this many, and the page holds the cap itself. */
const MAX_ASKED = 10;

/** What the file links in view need of the body: the candidates of the lines in view, and how the host is asked about them. */
type ViewSource = {
  readonly candidates: () => readonly FileCandidates[];
  readonly resolve: (
    row: number,
    texts: readonly string[],
  ) => Promise<ReadonlyArray<ResolvedFile | undefined>>;
};

type ViewedFiles = {
  readonly api: NonNullable<TerminalLinks['files']>;
  readonly bind: (source: ViewSource | undefined) => void;
};

/**
 * The file links in view, kept between a `warm` and a menu that is opened: made once for a body, with its own state in closures (the menu reads it when it opens and asks again for the next time). `bind` says what to ask while the body has a
 * screen that can resolve links, and `undefined` forgets both the source and what was found.
 */
function viewedFiles(): ViewedFiles {
  let kept: readonly ResolvedFile[] = [];
  let source: ViewSource | undefined;
  return {
    api: {
      inView: () => kept,
      warm: async () => {
        const asked = source;
        const lines = asked?.candidates() ?? [];
        const found: ResolvedFile[] = [];
        const keys = new Set<string>();
        // One line after another, in the order of the lines (newest first).
        const answers = await Promise.all(
          lines.map(async (line) => asked?.resolve(line.row, line.texts) ?? []),
        );
        for (const line of answers) {
          for (const one of line) {
            if (one !== undefined && !keys.has(keyOf(one))) {
              keys.add(keyOf(one));
              found.push(one);
            }
          }
        }

        if (source === asked) {
          kept = found;
        }
      },
    },
    bind: (next) => {
      source = next;
      kept = [];
    },
  };
}

/** The key of a file link: what two reports of the same link share (the emulator reports a link by this and where its first cell is). */
const keyOf = (link: ResolvedFile): string =>
  `file:${link.path}:${String(link.line ?? '')}:${String(link.col ?? '')}`;

/**
 * The tooltip: in the top layer, at the link's first cell, in the one polite live region that exists only while it is shown, so that what a hover says to the eye is said to a person who cannot see it, once, as it comes. It is mounted
 * when the pointer reaches a link and unmounted when it leaves or Escape puts it away, so there is one for the whole time and nothing in the document otherwise; a move from one link to another moves it.
 */
function LinkTip({ x, y, words, primary, secondary }: LinkTipProps) {
  const element = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    try {
      element.current?.showPopover();
    } catch {
      // It is open already (a development build mounts an effect twice): nothing to do.
    }
  }, []);

  return (
    <div
      ref={element}
      role="tooltip"
      popover="manual"
      aria-live="polite"
      aria-atomic="true"
      className={styles.tip}
      data-ov-area="floating"
      style={{ '--_x': `${String(x)}px`, '--_y': `${String(y)}px` }}
    >
      <span className={styles.words}>{words}</span>
      <span className={styles.host}>{primary}</span>
      {secondary === undefined ? null : <span className={styles.target}>{secondary}</span>}
    </div>
  );
}

export function useTerminalLinks({
  screen,
  sessions,
  platform,
  files,
}: TerminalLinksOptions): TerminalLinks {
  // Web links are made only where the window can open an address. The answer is the same every time.
  const linkable = sessions.canOpenExternal();
  // File links are made only for a terminal whose feed can ask the host what a candidate names (a terminal of a plugin runs somewhere else: no disk of this machine to look at).
  const filable = files?.feed.resolveLink !== undefined && screen?.setFileLinks !== undefined;
  const [hovered, setHovered] = useState<Shown | undefined>(undefined);
  // The tooltip that Escape put away: it does not come back for that link while the pointer stays on it.
  const dismissed = useRef<Dismissed | undefined>(undefined);
  // A click is read when it comes, from what the body holds then: the screen keeps one handler for as long as it is the same screen and the window can open addresses.
  const latest = useRef({ sessions, platform, files, screen });
  useLayoutEffect(() => {
    latest.current = { sessions, platform, files, screen };
  }, [sessions, platform, files, screen]);
  // What the host found in the lines in view the last time they were asked (`files.warm`).
  const [viewed] = useState(viewedFiles);

  /** Tells what the emulator says of the link the pointer is on (`undefined`: none) to the tooltip, with Escape's dismissal kept: web links and file links are one tooltip at a time. */
  const report = useCallback((next: Shown | undefined) => {
    const away = dismissed.current;
    if (next === undefined) {
      setHovered(undefined);
      if (away !== undefined) {
        // The pointer left the link, unless the emulator says the link again before this task ends: it reports the two together when it reads the row again with the pointer where it was.
        away.left = true;
        queueMicrotask(() => {
          if (dismissed.current === away && away.left) {
            dismissed.current = undefined;
          }
        });
      }
    } else if (away !== undefined && sameLink(away.link, next)) {
      // The link that was put away, still under the pointer: it stays away.
      away.left = false;
    } else {
      dismissed.current = undefined;
      // The same link again keeps the tooltip it has: nothing is drawn again for it.
      setHovered((last) => (sameLink(last, next) ? last : next));
    }
  }, []);

  useEffect(() => {
    if (screen === undefined || !linkable) {
      return undefined;
    }

    screen.setLinks({
      activate: (uri, event) => {
        // The emulator gives a click on a link as it came, with no key asked for: a plain click is a selection. An address the registry does not follow (not a web address, or the host's own server) is not followed whatever was held.
        const { sessions: current, platform: now } = latest.current;
        if (followsWith(event, now) && current.canFollow(uri)) {
          current.openExternal(uri);
        }
      },
      hover: (reported) => {
        // Only an address a click follows has a tooltip, which says that a click follows the link: a hyperlink the program writes (OSC 8) can name any scheme, where a printed address is a web address, and the host's own server is no link. Any other is no link here, as `activate` sees it.
        report(
          reported !== undefined && latest.current.sessions.canFollow(reported.uri)
            ? reported
            : undefined,
        );
      },
    });
    return () => {
      screen.setLinks(undefined);
      dismissed.current = undefined;
      setHovered(undefined);
    };
  }, [screen, linkable, report]);

  /** Asks the host about candidates of one line: nothing while a program holds the foreground (the answer would be about this machine's disk and the row is about another), and at most `MAX_ASKED` of them. */
  const resolve = useCallback(
    async (
      row: number,
      texts: readonly string[],
    ): Promise<ReadonlyArray<ResolvedFile | undefined>> => {
      const { files: current, screen: where } = latest.current;
      const feed = current?.feed;
      if (feed?.resolveLink === undefined || feed.busy === undefined) {
        return [];
      }

      try {
        // The host's own fact: the shell at its prompt. A program (ssh, a container exec), a command or a host that cannot say is no place to look for a path. Jobs below the shell (stopped, in the background) leave the
        // foreground to the shell's prompt: the rule is about the foreground.
        const held = await feed.busy();
        if (held.state !== 'idle' && !(held.state === 'busy' && held.cause === 'children')) {
          return [];
        }
      } catch {
        return [];
      }

      // The directory of the command that printed the row, as the shell proved it. A row of a shell with integration that no proven command owns is asked about nowhere: it would resolve against where the shell is now, and
      // a file of the same name there is a wrong link (`RowDirectory`). A terminal with no integration is asked in where the shell is now (the empty directory), the documented fallback.
      const place = where?.directoryAt?.(row) ?? { kind: 'shell' };
      if (place.kind === 'unknown') {
        return texts.slice(0, MAX_ASKED).map(() => undefined);
      }

      const directory = place.kind === 'known' ? place.path : '';
      const ask = feed.resolveLink.bind(feed);
      return Promise.all(
        texts.slice(0, MAX_ASKED).map(async (text): Promise<ResolvedFile | undefined> => {
          try {
            const answer = await ask(directory, text);
            if (
              (answer.kind === 'file' || answer.kind === 'dir') &&
              answer.path !== undefined &&
              answer.path !== ''
            ) {
              return {
                path: answer.path,
                kind: answer.kind,
                ...(answer.line === undefined ? {} : { line: answer.line }),
                ...(answer.col === undefined ? {} : { col: answer.col }),
                rowDirectory: directory,
              };
            }
          } catch {
            // A question that failed is a question not answered: no link.
          }

          return undefined;
        }),
      );
    },
    [],
  );

  useEffect(() => {
    if (screen?.setFileLinks === undefined || !filable) {
      return undefined;
    }

    const handler: FileLinkHandler = {
      held: (event) => followsWith(event, latest.current.platform),
      resolve,
      hover: (reported) => {
        report(
          reported === undefined
            ? undefined
            : { uri: keyOf(reported), x: reported.x, y: reported.y, file: reported },
        );
      },
      activate: (link, event) => {
        const { platform: now, files: current } = latest.current;
        if (!followsWith(event, now) || current === undefined) {
          return;
        }

        // What following a file link does is the host's `openFile`: the default reveals the file in the file manager and copies the path, and an editor registered later opens it.
        current.openFile(link);
      },
    };
    screen.setFileLinks(handler);
    viewed.bind({ candidates: () => screen.fileCandidatesInView?.() ?? [], resolve });
    return () => {
      screen.setFileLinks?.(undefined);
      viewed.bind(undefined);
      dismissed.current = undefined;
      setHovered(undefined);
    };
  }, [screen, filable, report, resolve, viewed]);

  // Escape puts the tooltip away: a listener on the window, in the capture phase (the first place the key reaches the page), and only while a tooltip is shown. It neither stops the key nor cancels it: the terminal and the window get it as they always did.
  useEffect(() => {
    if (hovered === undefined) {
      return undefined;
    }

    const putAway = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        dismissed.current = { link: hovered, left: false };
        setHovered(undefined);
      }
    };

    window.addEventListener('keydown', putAway, true);
    return () => {
      window.removeEventListener('keydown', putAway, true);
    };
  }, [hovered]);

  let element: ReactNode = null;
  if (hovered?.file !== undefined) {
    element = (
      <LinkTip
        x={hovered.x}
        y={hovered.y}
        words={revealWords(platform, files?.fileManager ?? 'file manager')}
        primary={hovered.file.path}
        secondary={positionWords(hovered.file)}
      />
    );
  } else if (hovered !== undefined) {
    element = (
      <LinkTip
        x={hovered.x}
        y={hovered.y}
        words={followWords(platform)}
        primary={hostOf(hovered.uri)}
        secondary={hovered.uri}
      />
    );
  }

  return { element, ...(filable ? { files: viewed.api } : {}) };
}
