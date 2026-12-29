import type { NoticeInput, NoticesStore } from '../../core/notices';
import type { SessionId } from '../../core/panel';
import type { TerminalFeedHandle, TerminalReveal } from './feed';
import { copiedText } from './links/links';

// `openFile` (#696 step 5): the narrow host action the terminal calls when a person follows a file link, so that an editor that comes later can take it over by registering its own (`TerminalsOptions.openFile`, the way the window
// gives `openExternal`). The terminal never calls the host's reveal binding itself: it calls this, with the file the host resolved and where the click was.
//
// THE DEFAULT (the owner's decision while no editor exists): REVEAL the file in the OS file manager AND COPY `path:line:col`, whether the reveal worked or not. Nothing runs, opens or edits the file. The reveal is the session's own feed
// (`feed.revealFile`, which holds the capability: the page never sees it) with the directory the link was asked with, so that the host checks the path again as a resolution of THAT terminal. The copy does not wait for the reveal: a file
// manager that is slow to answer does not hold the clipboard back. A refusal is said in words in a notice and never with a path: the path is the user's data, and it is in the reveal call and on the clipboard and nowhere else.

/** The file a click is about: its real path and the position the text gave (`openFile(path, line, col)`). */
export type OpenFileTarget = {
  readonly path: string;
  readonly line?: number | undefined;
  readonly col?: number | undefined;
};

/** Where the click was: the session, and the directory the link was resolved against (`''`: where the shell was). An editor ignores it. */
export type OpenFileOrigin = { readonly session: SessionId; readonly rowDirectory: string };

/** What following a file link does. Never throws into the click: the registry catches what it throws. */
export type OpenFile = (file: OpenFileTarget, origin: OpenFileOrigin) => void | Promise<void>;

export type OpenFileDeps = {
  /** The feed of a session, which can show a file in the file manager (`TerminalFeedHandle.revealFile`). */
  readonly feedOf: (session: SessionId) => Pick<TerminalFeedHandle, 'revealFile'> | undefined;
  /** Puts text on the clipboard: true when it did. */
  readonly copy: (text: string) => Promise<boolean>;
  /** The window's notices. Absent: the window says nothing of a refusal. */
  readonly notices?: Pick<NoticesStore, 'notify'> | undefined;
};

/** What each reason of the host's refusal says, in the notice's one sentence of cause (at most 120 characters). The host's reasons are typed; one this page does not know says the general one. */
const REASON_WORDS: Readonly<Record<string, string>> = {
  'server-mode': 'Revealing files is not available in the browser.',
  'file-manager-timeout': 'The file manager is slow to answer; the file may still appear.',
  outside: 'That file is outside the folders this terminal can show.',
  'not-found': 'That file is no longer there.',
  unvouched: 'This terminal cannot vouch for the folder that file was printed in.',
  mismatch: 'That path could not be checked, so it was not shown.',
  invalid: 'That path could not be checked, so it was not shown.',
  failed: 'The file manager did not start.',
  unsupported: 'Revealing files is not available on this system.',
  // The reasons of the resolution the host makes again before it shows a file (`linkresolve`, `LinkReason`).
  timeout: 'Looking the file up took too long. Try again.',
  'no-directory': "This terminal's folder is not known, so the file was not shown.",
  gone: 'That file is no longer there.',
  denied: 'Files under /dev, /proc and /sys are never shown.',
  remote: 'This terminal runs on another machine: that file is not on this one.',
  special: 'That is a pipe, a socket or a device, not a file.',
  loop: 'That path runs through a loop of links.',
  ambiguous: 'More than one file ends with that path.',
  'too-long': 'That path is too long to check.',
  url: 'That is a web address, not a file.',
  // The page's own (`execFeed`): the terminal ended or went, the host did not answer or answered what cannot be read.
  ended: 'The terminal has ended.',
  'terminal-gone': 'The terminal is gone.',
  unanswered: 'The host did not answer.',
  unreadable: "The host's answer could not be read.",
};

const GENERAL = 'The file could not be shown.';

/** The words of a refusal. Never holds the path. */
export function revealWordsOf(reason: string | undefined): string {
  return (
    (reason !== undefined && Object.hasOwn(REASON_WORDS, reason)
      ? REASON_WORDS[reason]
      : undefined) ?? GENERAL
  );
}

/** The notice for what a click did, or nothing when both the reveal and the copy worked: the copy's outcome first (a path that is not on the clipboard is what the person needs to know), then why the reveal did not happen. */
function noticeOf(copied: boolean, reveal: TerminalReveal | undefined): NoticeInput | undefined {
  // No feed that can reveal (a session that has none, or no reveal member): the click only copied, and there was nothing to refuse.
  if (reveal === undefined) {
    return copied
      ? undefined
      : {
          title: "Couldn't copy the path",
          detail: 'The clipboard is not available here.',
          severity: 'warning',
          initiator: 'user',
          key: 'reveal:copy-failed',
        };
  }

  if (!copied) {
    return {
      title: "Couldn't copy the path",
      detail: reveal.revealed
        ? 'The file manager was asked to show the file.'
        : revealWordsOf(reveal.reason),
      severity: 'warning',
      initiator: 'user',
      key: reveal.revealed
        ? 'reveal:copy-failed'
        : `reveal:copy-failed:${reveal.reason ?? 'unknown'}`,
    };
  }

  if (reveal.revealed) {
    return undefined;
  }

  return {
    title: 'Copied path',
    detail: revealWordsOf(reveal.reason),
    severity: 'info',
    initiator: 'user',
    key: `reveal:${reveal.reason ?? 'unknown'}`,
  };
}

export function createOpenFile(deps: OpenFileDeps): OpenFile {
  return async (file, origin) => {
    const feed = deps.feedOf(origin.session);
    // The copy and the reveal start together: neither waits for the other.
    const copying = (async (): Promise<boolean> => {
      try {
        return await deps.copy(copiedText(file));
      } catch {
        return false;
      }
    })();
    const revealing = (async (): Promise<TerminalReveal | undefined> => {
      if (feed?.revealFile === undefined) {
        return undefined;
      }

      try {
        return await feed.revealFile(origin.rowDirectory, file.path);
      } catch {
        // A question that could not be asked: the words are the general ones, and nothing of it (it may hold the path) is kept.
        return { revealed: false };
      }
    })();
    const [copied, reveal] = await Promise.all([copying, revealing]);
    const notice = noticeOf(copied, reveal);
    if (notice !== undefined) {
      deps.notices?.notify(notice);
    }
  };
}
