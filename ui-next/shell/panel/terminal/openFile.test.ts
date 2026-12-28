import { describe, expect, it, vi } from 'vitest';
import type { NoticeInput } from '../../core/notices';
import type { TerminalFeedHandle, TerminalReveal } from './feed';
import { createOpenFile, type OpenFileOrigin } from './openFile';

// THE DEFAULT OF `openFile` (#696 step 5, the owner's decision): a click or Enter on a file link REVEALS the file in the OS file manager and COPIES `path:line:col`, whether the reveal worked or not. Nothing runs the file.
// A refusal says its reason in words in a notice; no path, the user's data, goes in a notice or on the console. The host's reveal call is the session's own feed (`feed.revealFile`, which holds the capability), never the binding.

const SECRET = '/home/u/secret-9f3a1c/work/src/a.go';
const ORIGIN: OpenFileOrigin = { session: 's1', rowDirectory: '/home/u/secret-9f3a1c/work' };

type Rig = {
  readonly open: ReturnType<typeof createOpenFile>;
  readonly reveals: Array<readonly [string, string]>;
  readonly copies: string[];
  readonly notices: NoticeInput[];
};

function rig(
  options: {
    readonly reveal?: (() => Promise<TerminalReveal>) | undefined;
    readonly copied?: boolean | (() => Promise<boolean>);
    readonly noFeed?: boolean;
    readonly noRevealMember?: boolean;
    readonly noNotices?: boolean;
  } = {},
): Rig {
  const reveals: Array<readonly [string, string]> = [];
  const copies: string[] = [];
  const notices: NoticeInput[] = [];
  const feed: Pick<TerminalFeedHandle, 'revealFile'> =
    options.noRevealMember === true
      ? {}
      : {
          revealFile: async (rowDirectory, path) => {
            reveals.push([rowDirectory, path]);
            return options.reveal === undefined ? { revealed: true } : options.reveal();
          },
        };
  const open = createOpenFile({
    feedOf: (session) => (options.noFeed === true || session !== 's1' ? undefined : feed),
    copy: async (text) => {
      copies.push(text);
      return typeof options.copied === 'function' ? options.copied() : (options.copied ?? true);
    },
    ...(options.noNotices === true
      ? {}
      : {
          notices: {
            notify: (notice: NoticeInput) => {
              notices.push(notice);
              return undefined as never;
            },
          },
        }),
  });
  return { open, reveals, copies, notices };
}

describe('what the default does', () => {
  it("reveals the file with the row's directory and copies the path with its line and column, once each, and says nothing when both worked", async () => {
    const r = rig();
    await r.open({ path: SECRET, line: 12, col: 3 }, ORIGIN);
    expect(r.reveals).toEqual([[ORIGIN.rowDirectory, SECRET]]);
    expect(r.copies).toEqual([`${SECRET}:12:3`]);
    expect(r.notices).toEqual([]);
  });

  it('copies the path alone when the text gave no line, and the line alone when it gave no column', async () => {
    const r = rig();
    await r.open({ path: '/a/b' }, ORIGIN);
    await r.open({ path: '/a/c', line: 7 }, ORIGIN);
    expect(r.copies).toEqual(['/a/b', '/a/c:7']);
  });

  it('copies whether the reveal worked or not: a refusal, a throw, and a feed that has no reveal still leave the path on the clipboard', async () => {
    for (const options of [
      {
        reveal: async () => Promise.resolve<TerminalReveal>({ revealed: false, reason: 'outside' }),
      },
      { reveal: async () => Promise.reject(new Error('boom')) },
      { noRevealMember: true },
      { noFeed: true },
    ]) {
      const r = rig(options);
      await r.open({ path: '/a/b', line: 1 }, ORIGIN);
      expect(r.copies, JSON.stringify(Object.keys(options))).toEqual(['/a/b:1']);
    }
  });

  it('does not wait for the reveal to copy: a file manager that is slow to answer does not hold the clipboard back', async () => {
    const release = Promise.withResolvers<TerminalReveal>();
    const r = rig({ reveal: async () => release.promise });
    const done = r.open({ path: '/a/b' }, ORIGIN);
    await Promise.resolve();
    await Promise.resolve();
    expect(r.copies).toEqual(['/a/b']);
    release.resolve({ revealed: true });
    await done;
  });

  it('reveals a directory the same way', async () => {
    const r = rig();
    await r.open({ path: '/work/src' }, ORIGIN);
    expect(r.reveals).toEqual([[ORIGIN.rowDirectory, '/work/src']]);
  });

  it('asks the feed of the session the click was in, and no other', async () => {
    const r = rig();
    await r.open({ path: '/a' }, { session: 's2', rowDirectory: '' });
    expect(r.reveals).toEqual([]);
    expect(r.copies).toEqual(['/a']);
  });
});

describe('what a refusal says', () => {
  it.each([
    ['server-mode', 'Copied path', 'Revealing files is not available in the browser.'],
    [
      'file-manager-timeout',
      'Copied path',
      'The file manager is slow to answer; the file may still appear.',
    ],
    ['outside', 'Copied path', 'That file is outside the folders this terminal can show.'],
    ['not-found', 'Copied path', 'That file is no longer there.'],
    [
      'unvouched',
      'Copied path',
      'This terminal cannot vouch for the folder that file was printed in.',
    ],
    ['mismatch', 'Copied path', 'That path could not be checked, so it was not shown.'],
    ['invalid', 'Copied path', 'That path could not be checked, so it was not shown.'],
    ['failed', 'Copied path', 'The file manager did not start.'],
    ['unsupported', 'Copied path', 'Revealing files is not available on this system.'],
    ['timeout', 'Copied path', 'Looking the file up took too long. Try again.'],
    [
      'no-directory',
      'Copied path',
      "This terminal's folder is not known, so the file was not shown.",
    ],
    ['gone', 'Copied path', 'That file is no longer there.'],
    ['denied', 'Copied path', 'Files under /dev, /proc and /sys are never shown.'],
    [
      'remote',
      'Copied path',
      'This terminal runs on another machine: that file is not on this one.',
    ],
    ['special', 'Copied path', 'That is a pipe, a socket or a device, not a file.'],
    ['loop', 'Copied path', 'That path runs through a loop of links.'],
    ['ambiguous', 'Copied path', 'More than one file ends with that path.'],
    ['too-long', 'Copied path', 'That path is too long to check.'],
    ['url', 'Copied path', 'That is a web address, not a file.'],
    ['ended', 'Copied path', 'The terminal has ended.'],
    ['terminal-gone', 'Copied path', 'The terminal is gone.'],
    ['unanswered', 'Copied path', 'The host did not answer.'],
    ['unreadable', 'Copied path', "The host's answer could not be read."],
    ['something-new', 'Copied path', 'The file could not be shown.'],
  ])('says %s in words, with the copy done: %s / %s', async (reason, title, detail) => {
    const r = rig({
      reveal: async () => Promise.resolve<TerminalReveal>({ revealed: false, reason }),
    });
    await r.open({ path: SECRET, line: 1 }, ORIGIN);
    expect(r.notices).toHaveLength(1);
    expect(r.notices[0]).toMatchObject({ title, detail, severity: 'info', initiator: 'user' });
  });

  it('says the copy failed when the clipboard refused, with the reveal as it went', async () => {
    const shown = rig({ copied: false });
    await shown.open({ path: SECRET }, ORIGIN);
    expect(shown.notices).toHaveLength(1);
    expect(shown.notices[0]).toMatchObject({
      title: "Couldn't copy the path",
      detail: 'The file manager was asked to show the file.',
      severity: 'warning',
    });
    const refused = rig({
      copied: false,
      reveal: async () =>
        Promise.resolve<TerminalReveal>({ revealed: false, reason: 'server-mode' }),
    });
    await refused.open({ path: SECRET }, ORIGIN);
    expect(refused.notices[0]).toMatchObject({
      title: "Couldn't copy the path",
      detail: 'Revealing files is not available in the browser.',
      severity: 'warning',
    });
  });

  it('says a reveal that could not be asked is not available, and a copy that threw is a copy that failed', async () => {
    const thrown = rig({ reveal: async () => Promise.reject(new Error('boom')) });
    await thrown.open({ path: SECRET }, ORIGIN);
    expect(thrown.notices[0]).toMatchObject({
      title: 'Copied path',
      detail: 'The file could not be shown.',
    });
    const copy = rig({ copied: async () => Promise.reject(new Error('no clipboard')) });
    await copy.open({ path: SECRET }, ORIGIN);
    expect(copy.notices[0]).toMatchObject({ title: "Couldn't copy the path" });
  });

  it("keeps the words within the notice's limits and puts no path in a notice or on the console: a secret in a file name is in the reveal call and the copy and nowhere else", async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const log = vi.spyOn(console, 'log').mockImplementation(() => undefined);
    for (const reason of [
      'server-mode',
      'file-manager-timeout',
      'outside',
      'not-found',
      'unvouched',
      'mismatch',
      'failed',
      'unsupported',
      'x',
    ]) {
      const r = rig({
        reveal: async () => Promise.resolve<TerminalReveal>({ revealed: false, reason }),
        copied: false,
      });
      await r.open({ path: SECRET, line: 4, col: 2 }, ORIGIN);
      for (const notice of r.notices) {
        expect(notice.title.length).toBeLessThanOrEqual(80);
        expect((notice.detail ?? '').length).toBeLessThanOrEqual(120);
        expect(JSON.stringify(notice)).not.toContain('secret-9f3a1c');
      }
    }

    const thrown = rig({
      reveal: async () => Promise.reject(new Error(`could not reveal ${SECRET}`)),
    });
    await thrown.open({ path: SECRET }, ORIGIN);
    expect(
      JSON.stringify([
        ...warn.mock.calls,
        ...error.mock.calls,
        ...log.mock.calls,
        ...thrown.notices,
      ]),
    ).not.toContain('secret-9f3a1c');
    vi.restoreAllMocks();
  });

  it('is one notice for a reason a minute, so that a burst of clicks is not a burst of notices', async () => {
    const r = rig({
      reveal: async () =>
        Promise.resolve<TerminalReveal>({ revealed: false, reason: 'server-mode' }),
    });
    await r.open({ path: '/a' }, ORIGIN);
    await r.open({ path: '/b' }, ORIGIN);
    expect(r.notices.map((notice) => notice.key)).toEqual([
      'reveal:server-mode',
      'reveal:server-mode',
    ]);
  });

  it('copies and says nothing when the window has no notices', async () => {
    const r = rig({
      noNotices: true,
      reveal: async () =>
        Promise.resolve<TerminalReveal>({ revealed: false, reason: 'server-mode' }),
    });
    await expect(r.open({ path: '/a' }, ORIGIN)).resolves.toBeUndefined();
    expect(r.copies).toEqual(['/a']);
  });
});
